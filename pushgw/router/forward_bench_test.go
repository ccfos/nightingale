package router

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ccfos/nightingale/v6/memsto"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pushgw/pconf"
	"github.com/ccfos/nightingale/v6/pushgw/pstat"
	"github.com/gin-gonic/gin"
	"github.com/golang/snappy"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/prometheus/prometheus/prompb"
)

const benchSeriesPerRequest = 2000

func benchBodies(b *testing.B) [][]byte {
	bodies := make([][]byte, 50)
	for i := range bodies {
		req := &prompb.WriteRequest{}
		for j := 0; j < benchSeriesPerRequest; j++ {
			labels := []prompb.Label{
				{Name: "__name__", Value: fmt.Sprintf("disk_io_time_%d", j%200)},
				{Name: "ident", Value: fmt.Sprintf("host-%05d.prod.example.com", i)},
				{Name: "service", Value: []string{"a", "b", "b", "b", "c"}[j%5]},
			}
			for k := 0; k < 9; k++ {
				labels = append(labels, prompb.Label{Name: fmt.Sprintf("label_%d", k), Value: fmt.Sprintf("value-%d-%d", k, j)})
			}
			req.Timeseries = append(req.Timeseries, prompb.TimeSeries{Labels: labels, Samples: []prompb.Sample{{Value: float64(j) * 1.1, Timestamp: 1700000000000}}})
		}
		bodies[i] = snappy.Encode(nil, marshalRequest(b, req))
	}
	return bodies
}

// BenchmarkForward measures how fast series get from a remote write request into the TSDB,
// which takes 0, 10 or 50ms per write. Clients repeat rejected requests, as agents do.
//
//	go test ./pushgw/router -run '^$' -bench Forward -benchtime 1000x 2>/dev/null
func BenchmarkForward(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	bodies := benchBodies(b)

	for _, writers := range []string{"one-writer", "four-relabeled"} {
		for _, latency := range []time.Duration{0, 10 * time.Millisecond, 50 * time.Millisecond} {
			for _, engine := range []string{pconf.EngineLegacy, pconf.EngineBlock} {
				b.Run(fmt.Sprintf("%s/latency=%s/%s", writers, latency, engine), func(b *testing.B) {
					benchForward(b, bodies, writers, latency, engine)
				})
			}
		}
	}
}

func benchForward(b *testing.B, bodies [][]byte, writers string, latency time.Duration, engine string) {
	var active, lastDone atomic.Int64
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		active.Add(1)
		defer active.Add(-1)
		io.Copy(io.Discard, r.Body)
		time.Sleep(latency)
		lastDone.Store(time.Now().UnixNano())
	}))
	defer backend.Close()

	pushgw := pconf.Pushgw{LabelRewrite: true, ForceUseServerTS: true}
	pushgw.WriterOpt.Engine = engine
	pushgw.WriterOpt.FlushIntervalMs = 100 // do not measure the wait for the last block
	// Every series passes the rules of exactly one writer.
	rules := [][]*pconf.RelabelConfig{nil}
	if writers == "four-relabeled" {
		rules = [][]*pconf.RelabelConfig{
			{relabelConfig("keep", "service", "a", "")},
			{relabelConfig("keep", "service", "b", "")},
			{relabelConfig("keep", "label_0", "none", ""), relabelConfig("drop", "service", "a|b", "")},
			{relabelConfig("drop", "service", "a|b", ""), relabelConfig("drop", "label_0", "none", "")},
		}
	}
	for i, relabels := range rules {
		pushgw.Writers = append(pushgw.Writers, pconf.WriterOptions{Url: backend.URL + "/" + strconv.Itoa(i), WriteRelabels: relabels})
	}

	rt := forwardRouter(pushgw)
	targets := make(map[string]*models.Target)
	for i := range bodies {
		ident := fmt.Sprintf("host-%05d.prod.example.com", i)
		targets[ident] = &models.Target{Ident: ident, GroupId: 1, TagsMap: map[string]string{"team": "infra", "owner": "sre", "idc": "dc-1"}}
	}
	rt.TargetCache = &memsto.TargetCacheType{}
	rt.TargetCache.Set(targets, int64(len(targets)), 1)
	router := gin.New()
	router.POST("/write", rt.remoteWrite)

	written := func() (sum float64) {
		for _, w := range pushgw.Writers {
			sum += testutil.ToFloat64(pstat.CounterWriteTotal.WithLabelValues(w.Url))
		}
		return sum
	}

	var next atomic.Int64
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	b.SetParallelism(4)
	start := time.Now()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			body := bodies[int(next.Add(1))%len(bodies)]
			for {
				recorder := httptest.NewRecorder()
				router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/write", bytes.NewReader(body)))
				if recorder.Code == http.StatusOK {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
	})
	total := float64(b.N) * benchSeriesPerRequest
	// Writes are counted before they are sent, so also wait until the backend is quiet.
	for written() < total || active.Load() > 0 || time.Since(time.Unix(0, lastDone.Load())) < 100*time.Millisecond {
		time.Sleep(time.Millisecond)
	}
	elapsed := time.Unix(0, lastDone.Load()).Sub(start)
	runtime.ReadMemStats(&after)

	b.ReportMetric(total/elapsed.Seconds()/1e6, "Mseries/s")
	b.ReportMetric(float64(after.Mallocs-before.Mallocs)/total, "allocs/series")
	b.ReportMetric(float64(after.TotalAlloc-before.TotalAlloc)/total, "B/series")
	b.ReportMetric(0, "ns/op")
}
