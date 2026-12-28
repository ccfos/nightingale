package router

import (
	"github.com/ccfos/nightingale/v6/memsto"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pushgw/pstat"

	"github.com/prometheus/prometheus/prompb"
	"github.com/toolkits/pkg/logger"
)

func (rt *Router) AppendLabels(pt *prompb.TimeSeries, target *models.Target, bgCache *memsto.BusiGroupCacheType) {
	if target == nil {
		return
	}

	tl := rt.buildTargetLabels(target, bgCache)
	rt.applyTargetLabels(pt, &tl)
}

// func getTs(pt *prompb.TimeSeries) int64 {
// 	if len(pt.Samples) == 0 {
// 		return 0
// 	}

// 	return pt.Samples[0].Timestamp
// }

func (rt *Router) debugSample(remoteAddr string, v *prompb.TimeSeries) {
	if v == nil {
		return
	}

	filter := rt.Pushgw.DebugSample
	if len(filter) == 0 {
		return
	}

	if !matchSample(filter, v.Labels) {
		return
	}

	logger.Debugf("--> debug sample from: %s, sample: %s", remoteAddr, v.String())
}

func (rt *Router) DropSample(v *prompb.TimeSeries) bool {
	// 快速路径：检查仅 __name__ 的过滤器 O(1)
	if len(rt.dropByNameOnly) > 0 {
		for i := 0; i < len(v.Labels); i++ {
			if v.Labels[i].Name == "__name__" {
				if _, ok := rt.dropByNameOnly[v.Labels[i].Value]; ok {
					return true
				}
				break // __name__ 只会出现一次，找到后直接跳出
			}
		}
	}

	// 慢速路径：处理复杂的多条件过滤器
	for _, filter := range rt.dropComplex {
		if matchSample(filter, v.Labels) {
			return true
		}
	}

	return false
}

func matchSample(filter map[string]string, labels []prompb.Label) bool {
	for name, value := range filter {
		index := labelIndex(labels, name)
		if index < 0 || labels[index].Value != value {
			return false
		}
	}
	return true
}

func (rt *Router) ForwardToQueue(clientIP string, queueid string, v *prompb.TimeSeries) error {
	v = rt.BeforePush(clientIP, v)
	if v == nil {
		return nil
	}

	if rt.DropSample(v) {
		pstat.CounterDropSampleTotal.Inc()
		return nil
	}

	return rt.Writers.PushSample(queueid, *v)
}

func (rt *Router) BeforePush(clientIP string, v *prompb.TimeSeries) *prompb.TimeSeries {
	rt.debugSample(clientIP, v)
	return rt.HandleTS(v)
}
