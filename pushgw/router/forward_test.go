package router

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ccfos/nightingale/v6/memsto"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pushgw/idents"
	"github.com/ccfos/nightingale/v6/pushgw/pconf"
	"github.com/ccfos/nightingale/v6/pushgw/pstat"
	"github.com/ccfos/nightingale/v6/pushgw/writer"
	"github.com/gin-gonic/gin"
	"github.com/gogo/protobuf/proto"
	"github.com/golang/snappy"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/prompb"
	"github.com/stretchr/testify/require"
)

// tsdb is a remote write backend that remembers the series it got.
type tsdb struct {
	*httptest.Server
	mu     sync.Mutex
	series []string
}

func ingest(t *testing.T, handler gin.HandlerFunc, path string, body []byte, encoding string) *httptest.ResponseRecorder {
	t.Helper()
	engine := gin.New()
	engine.POST("/ingest", handler)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", encoding)
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, req)
	return recorder
}

func newTSDB(t *testing.T) *tsdb {
	backend := &tsdb{}
	backend.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		raw, err := snappy.Decode(nil, body)
		if err != nil {
			t.Errorf("decompress: %v", err)
		}
		var req prompb.WriteRequest
		if err := proto.Unmarshal(raw, &req); err != nil {
			t.Errorf("unmarshal: %v", err)
		}
		backend.mu.Lock()
		defer backend.mu.Unlock()
		for i := range req.Timeseries {
			ts := req.Timeseries[i]
			sort.Slice(ts.Labels, func(a, b int) bool { return ts.Labels[a].Name < ts.Labels[b].Name })
			for j := range ts.Samples {
				if now := time.Now().UnixMilli(); ts.Samples[j].Timestamp > now-60_000 && ts.Samples[j].Timestamp < now+60_000 {
					ts.Samples[j].Timestamp = 1 // written by the server, see ForceUseServerTS
				}
			}
			backend.series = append(backend.series, ts.String())
		}
	}))
	t.Cleanup(backend.Close)
	return backend
}

func (backend *tsdb) sorted() []string {
	backend.mu.Lock()
	defer backend.mu.Unlock()
	out := append([]string{}, backend.series...)
	sort.Strings(out)
	return out
}

func forwardRouter(pushgw pconf.Pushgw) *Router {
	pushgw.PreCheck()
	targets := &memsto.TargetCacheType{}
	targets.Set(map[string]*models.Target{
		"host-1": {Ident: "host-1", GroupId: 1, TagsMap: map[string]string{"team": "infra", "region": "from-target"}},
		"host-2": {Ident: "host-2", GroupId: 2, TagsMap: map[string]string{"team": "db"}},
	}, 2, 1)
	groups := &memsto.BusiGroupCacheType{}
	groups.Set(map[int64]*models.BusiGroup{1: {Id: 1, LabelEnable: 1, LabelValue: "g1"}, 2: {Id: 2}}, 2, 1)

	rt := &Router{
		Pushgw: pushgw, TargetCache: targets, BusiGroupCache: groups, IdentSet: &idents.Set{},
		Writers:  writer.NewWriters(pushgw),
		HandleTS: func(pt *prompb.TimeSeries) *prompb.TimeSeries { return pt },
	}
	rt.initDropSampleFilters()
	return rt
}

func relabelConfig(action, source, regex, target string) *pconf.RelabelConfig {
	cfg := &pconf.RelabelConfig{Action: action, Regex: regex, TargetLabel: target}
	if source != "" {
		cfg.SourceLabels = model.LabelNames{model.LabelName(source)}
	}
	return cfg
}

func comparisonRequest() *prompb.WriteRequest {
	req := &prompb.WriteRequest{}
	add := func(labels map[string]string, change func(*prompb.TimeSeries)) {
		ts := prompb.TimeSeries{Samples: []prompb.Sample{{Value: float64(len(req.Timeseries)), Timestamp: 1700000000000}}}
		for name, value := range labels {
			ts.Labels = append(ts.Labels, prompb.Label{Name: name, Value: value})
		}
		if change != nil {
			change(&ts)
		}
		req.Timeseries = append(req.Timeseries, ts)
	}
	for i := 0; i < 30; i++ {
		add(map[string]string{"__name__": fmt.Sprintf("cpu_%d", i), "ident": fmt.Sprintf("host-%d", i%3+1), "region": "reported", "type": fmt.Sprintf("t%d", i%4)}, nil)
	}
	add(map[string]string{"__name__": "has_busigroup", "ident": "host-1", "busigroup": "own", "team": "own"}, nil)
	add(map[string]string{"__name__": "categraf", "agent_hostname": "host-2"}, nil)
	add(map[string]string{"__name__": "telegraf", "host": "host-1"}, nil)
	add(map[string]string{"__name__": "no_ident"}, nil)
	add(map[string]string{"__name__": "dropped"}, nil)
	add(map[string]string{"__name__": "duplicate"}, func(ts *prompb.TimeSeries) {
		ts.Labels = append(ts.Labels, prompb.Label{Name: "x", Value: "1"}, prompb.Label{Name: "x", Value: "2"})
	})
	return req
}

func TestForwarding_BlockEngineSendsTheSameSeriesAsLegacy(t *testing.T) {
	plain := func(change func(*prompb.WriteRequest)) []byte {
		req := comparisonRequest()
		if change != nil {
			change(req)
		}
		data, err := proto.Marshal(req)
		require.NoError(t, err)
		return snappy.Encode(nil, data)
	}
	remoteWrite := func(rt *Router) gin.HandlerFunc { return rt.remoteWrite }
	jsonBody := func(format string) []byte { return []byte(fmt.Sprintf(format, 1700000000, 1700000000)) }

	cases := []struct {
		name     string
		handler  func(*Router) gin.HandlerFunc
		query    string
		body     []byte
		pushgw   pconf.Pushgw
		relabels []*pconf.RelabelConfig
	}{
		{name: "remote write", handler: remoteWrite, body: plain(nil)},
		{name: "label rewrite", handler: remoteWrite, body: plain(nil), pushgw: pconf.Pushgw{LabelRewrite: true}},
		{name: "host as ident", handler: remoteWrite, query: "?ignore_host=false", body: plain(nil)},
		{name: "server timestamps", handler: remoteWrite, body: plain(nil), pushgw: pconf.Pushgw{ForceUseServerTS: true}},
		{name: "exemplars and histograms", handler: remoteWrite, body: plain(func(req *prompb.WriteRequest) {
			req.Timeseries[0].Exemplars = []prompb.Exemplar{{Labels: []prompb.Label{{Name: "trace_id", Value: "1"}}, Value: 1}}
			req.Timeseries[1].Histograms = []prompb.Histogram{{Sum: 3, Timestamp: 4}}
		})},
		{name: "keep", handler: remoteWrite, body: plain(nil), relabels: []*pconf.RelabelConfig{relabelConfig("keep", "type", "t1|t2", "")}},
		{name: "drop", handler: remoteWrite, body: plain(nil), relabels: []*pconf.RelabelConfig{relabelConfig("drop", "type", "t1|t2", "")}},
		{name: "replace after drop", handler: remoteWrite, body: plain(nil), relabels: []*pconf.RelabelConfig{
			relabelConfig("drop", "type", "t1", ""), relabelConfig("replace", "ident", "host-(.*)", "node")}},
		{name: "labeldrop", handler: remoteWrite, body: plain(nil), relabels: []*pconf.RelabelConfig{relabelConfig("labeldrop", "", "region|team", "")}},
		{name: "labelkeep drops series without labels", handler: remoteWrite, body: plain(nil), relabels: []*pconf.RelabelConfig{relabelConfig("labelkeep", "", "ident", "")}},
		{name: "labelmap", handler: remoteWrite, body: plain(nil), relabels: []*pconf.RelabelConfig{relabelConfig("labelmap", "", "te(.*)", "")}},
		{name: "opentsdb", handler: func(rt *Router) gin.HandlerFunc { return rt.openTSDBPut },
			body: jsonBody(`[{"metric":"a","timestamp":%d,"value":1,"tags":{"ident":"host-1"}},{"metric":"b","timestamp":%d,"value":2,"tags":{"x":"y"}}]`)},
		{name: "openfalcon", handler: func(rt *Router) gin.HandlerFunc { return rt.falconPush },
			body: jsonBody(`[{"metric":"a","endpoint":"host-1","timestamp":%d,"value":1,"tags":"x=y"},{"metric":"b","endpoint":"host-2","timestamp":%d,"value":2}]`)},
		{name: "datadog", handler: func(rt *Router) gin.HandlerFunc { return rt.datadogSeries },
			body: jsonBody(`{"series":[{"metric":"a","host":"host-1","points":[[%d,1]],"tags":["x:y"]},{"metric":"b","host":"host-2","points":[[%d,2]]}]}`)},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := map[string][][]string{}
			for _, engine := range []string{pconf.EngineLegacy, pconf.EngineBlock} {
				plainBackend, relabeled := newTSDB(t), newTSDB(t)
				pushgw := tt.pushgw
				pushgw.WriterOpt.Engine = engine
				pushgw.WriterOpt.FlushIntervalMs = 50
				pushgw.DropSample = []map[string]string{{"__name__": "dropped"}, {"__name__": "cpu_3", "type": "t3"}}
				pushgw.Writers = []pconf.WriterOptions{{Url: plainBackend.URL}, {Url: relabeled.URL, WriteRelabels: tt.relabels}}
				rt := forwardRouter(pushgw)

				resp := ingest(t, tt.handler(rt), "/ingest"+tt.query, tt.body, "")
				require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())

				// Everything of a request is sent together, so wait until the backends stop receiving.
				time.Sleep(1200 * time.Millisecond)
				require.NotEmpty(t, plainBackend.sorted())
				got[engine] = [][]string{plainBackend.sorted(), relabeled.sorted()}
			}
			require.Equal(t, got[pconf.EngineLegacy], got[pconf.EngineBlock])
		})
	}
}

func TestRemoteWrite_BlockEngineRejectsRequestsWhileACriticalBackendIsDown(t *testing.T) {
	var healthy atomic.Bool
	var received atomic.Int64
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !healthy.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		received.Add(1)
	}))
	t.Cleanup(broken.Close)
	other := newTSDB(t)

	rt := forwardRouter(pconf.Pushgw{
		WriterOpt: pconf.WriterGlobalOpt{Engine: pconf.EngineBlock, QueuePopSize: 1, MaxQueueBytes: 2000},
		Writers:   []pconf.WriterOptions{{Url: broken.URL, Concurrency: 2}, {Url: other.URL}},
	})
	req := &prompb.WriteRequest{Timeseries: []prompb.TimeSeries{{Labels: []prompb.Label{{Name: "__name__", Value: "up"}}, Samples: []prompb.Sample{{Value: 1, Timestamp: 1}}}}}
	body := snappy.Encode(nil, marshalRequest(t, req))

	accepted := 0
	for ; accepted < 1000; accepted++ {
		if resp := ingest(t, rt.remoteWrite, "/ingest", body, ""); resp.Code != http.StatusOK {
			require.Equal(t, 499, resp.Code)
			require.Equal(t, "write queue full", resp.Body.String(), "clients do not see the address of the backend")
			break
		}
	}
	require.Greater(t, accepted, 10)

	for name, tt := range map[string]struct {
		handler gin.HandlerFunc
		body    string
	}{
		"remote write": {rt.remoteWrite, string(body)},
		"opentsdb":     {rt.openTSDBPut, fmt.Sprintf(`[{"metric":"a","timestamp":%d,"value":1,"tags":{"x":"y"}}]`, time.Now().Unix())},
		"openfalcon":   {rt.falconPush, fmt.Sprintf(`[{"metric":"a","endpoint":"e","timestamp":%d,"value":1}]`, time.Now().Unix())},
		"datadog":      {rt.datadogSeries, fmt.Sprintf(`{"series":[{"metric":"a","host":"h","points":[[%d,1]]}]}`, time.Now().Unix())},
	} {
		before := testutil.ToFloat64(pstat.CounterPushQueueOverLimitTotal)
		require.Equal(t, 499, ingest(t, tt.handler, "/ingest", []byte(tt.body), "").Code, name)
		require.Equal(t, before+1, testutil.ToFloat64(pstat.CounterPushQueueOverLimitTotal), name)
	}
	require.Less(t, accepted, 1000, "the queue is bounded")
	require.Less(t, testutil.ToFloat64(pstat.GaugeQueueBytes.WithLabelValues(broken.URL)), 2100.0)
	require.Eventually(t, func() bool { return len(other.sorted()) == accepted }, 5*time.Second, 10*time.Millisecond,
		"the healthy backend gets everything that was accepted")

	healthy.Store(true)
	require.Eventually(t, func() bool { return received.Load() == int64(accepted) }, 20*time.Second, 20*time.Millisecond,
		"the backlog is delivered after recovery")
	require.Eventually(t, func() bool { return rt.Writers.OverLimit() == nil }, time.Second, 10*time.Millisecond)
	require.Equal(t, http.StatusOK, ingest(t, rt.remoteWrite, "/ingest", body, "").Code)
}
