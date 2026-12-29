package router

import (
	"sort"
	"strings"

	"github.com/ccfos/nightingale/v6/memsto"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pushgw/pstat"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/prometheus/prompb"
)

// targetLabels holds the labels a target adds to its series.
type targetLabels struct {
	tags []prompb.Label // sorted by name, so that a series always gets its labels in the same order

	hasBusiGroup   bool
	busiGroupValue string
}

func (rt *Router) buildTargetLabels(target *models.Target, bgCache *memsto.BusiGroupCacheType) targetLabels {
	var tl targetLabels

	if len(target.TagsMap) > 0 {
		tl.tags = make([]prompb.Label, 0, len(target.TagsMap))
		for key, value := range target.TagsMap {
			tl.tags = append(tl.tags, prompb.Label{Name: key, Value: value})
		}
		sort.Slice(tl.tags, func(i, j int) bool { return tl.tags[i].Name < tl.tags[j].Name })
	}

	if target.GroupId > 0 && len(rt.Pushgw.BusiGroupLabelKey) > 0 {
		if bg := bgCache.GetByBusiGroupId(target.GroupId); bg != nil && bg.LabelEnable != 0 {
			tl.hasBusiGroup = true
			tl.busiGroupValue = bg.LabelValue
		}
	}

	return tl
}

// labelIndex returns the last label with the name: Datadog tags may repeat a name, and the
// last one wins when relabeling merges them.
func labelIndex(labels []prompb.Label, name string) int {
	for i := len(labels) - 1; i >= 0; i-- {
		if labels[i].Name == name {
			return i
		}
	}
	return -1
}

func (rt *Router) applyTargetLabels(pt *prompb.TimeSeries, tl *targetLabels) {
	busiKey := rt.Pushgw.BusiGroupLabelKey

	// Whether a label exists is decided by what the series was reported with.
	n := len(pt.Labels)
	seriesHasBusiGroup := labelIndex(pt.Labels, busiKey) >= 0

	for _, tag := range tl.tags {
		if index := labelIndex(pt.Labels[:n], tag.Name); index >= 0 {
			// A series that already carries the busigroup label, e.g. busigroup=cloud, is not rewritten.
			if !seriesHasBusiGroup && rt.Pushgw.LabelRewrite {
				pt.Labels[index].Value = tag.Value
			}
			continue
		}

		if tl.hasBusiGroup && tag.Name == busiKey {
			// The busigroup label is appended below. Appending both would duplicate the name.
			continue
		}

		pt.Labels = append(pt.Labels, tag)
	}

	if tl.hasBusiGroup && !seriesHasBusiGroup {
		pt.Labels = append(pt.Labels, prompb.Label{Name: busiKey, Value: tl.busiGroupValue})
	}
}

// ingestBatch collects the series of one request, so that target lookups, ident counters
// and the writer queues are touched once per ident or request instead of once per series.
type ingestBatch struct {
	rt       *Router
	clientIP string
	series   []prompb.TimeSeries
	idents   map[string]*batchIdent

	// Series of one ident usually come in a row.
	lastIdent string
	last      *batchIdent
}

type batchIdent struct {
	samples   uint64
	hasTarget bool
	labels    targetLabels
}

func (rt *Router) newIngestBatch(c *gin.Context, size int) *ingestBatch {
	return &ingestBatch{
		rt:       rt,
		clientIP: c.ClientIP(),
		series:   make([]prompb.TimeSeries, 0, size),
		idents:   make(map[string]*batchIdent),
	}
}

// enrich counts the series for ident and appends the labels of its target.
func (b *ingestBatch) enrich(pt *prompb.TimeSeries, ident string) {
	if b.last == nil || b.lastIdent != ident {
		entry := b.idents[ident]
		if entry == nil {
			entry = &batchIdent{}
			if target, has := b.rt.TargetCache.Get(ident); has && target != nil {
				entry.hasTarget = true
				entry.labels = b.rt.buildTargetLabels(target, b.rt.BusiGroupCache)
			}
			b.idents[ident] = entry
		}
		b.lastIdent, b.last = ident, entry
	}

	b.last.samples++
	if b.last.hasTarget {
		b.rt.applyTargetLabels(pt, &b.last.labels)
	}
}

// add runs the hooks and filters on the series and keeps it if it survives.
func (b *ingestBatch) add(pt *prompb.TimeSeries) {
	pt = b.rt.BeforePush(b.clientIP, pt)
	if pt == nil {
		return
	}

	if b.rt.DropSample(pt) {
		pstat.CounterDropSampleTotal.Inc()
		return
	}

	b.series = append(b.series, *pt)
}

// push hands the batch over to the writers. The idents are only counted if it is accepted,
// because clients repeat rejected requests.
func (b *ingestBatch) push() error {
	if err := b.rt.Writers.PushBatch(b.series); err != nil {
		return err
	}

	for ident, entry := range b.idents {
		// CounterVec retains new label values, so avoid keeping the whole request buffer.
		counter, err := pstat.CounterSampleReceivedByIdent.GetMetricWithLabelValues(strings.Clone(ident))
		if err == nil {
			counter.Add(float64(entry.samples))
		}
	}
	return nil
}

// registerIdent adds ident to ids, which outlive the request. The ident is copied because
// it may be a part of the request buffer, which would be kept in memory as a whole.
func registerIdent(ids map[string]struct{}, ident string) {
	if _, has := ids[ident]; !has {
		ids[strings.Clone(ident)] = struct{}{}
	}
}
