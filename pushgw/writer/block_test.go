package writer

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/IBM/sarama"
	"github.com/ccfos/nightingale/v6/pushgw/pconf"
	"github.com/ccfos/nightingale/v6/pushgw/pstat"
	"github.com/golang/protobuf/proto"
	"github.com/golang/snappy"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/prometheus/prometheus/prompb"
	"github.com/stretchr/testify/require"
)

func cleanupWriteMetrics(t *testing.T) string {
	t.Helper()
	key := t.Name()
	t.Cleanup(func() {
		pstat.CounterWriteTotal.DeleteLabelValues(key)
		pstat.CounterWriteErrorTotal.DeleteLabelValues(key)
		pstat.ForwardDuration.DeleteLabelValues(key)
		pstat.CounterDroppedBlocks.DeletePartialMatch(prometheus.Labels{"url": key})
	})
	return key
}

func blockOptions() pconf.WriterGlobalOpt {
	return pconf.WriterGlobalOpt{
		Engine: pconf.EngineBlock, QueuePopSize: 10, QueueNumber: 1, MaxBlockBytes: 1 << 20,
		FlushIntervalMs: 1000, MaxQueueBytes: 1 << 20, RetryCount: 10, RetryInterval: 1,
	}
}

func numberedSeries(from, to int) []prompb.TimeSeries {
	var series []prompb.TimeSeries
	for i := from; i < to; i++ {
		series = append(series, prompb.TimeSeries{
			Labels:  []prompb.Label{{Name: "__name__", Value: fmt.Sprintf("m%d", i)}},
			Samples: []prompb.Sample{{Value: float64(i), Timestamp: 1}},
		})
	}
	return series
}

func blockNames(t *testing.T, b *block) []string {
	t.Helper()
	raw, err := snappy.Decode(nil, b.data)
	require.NoError(t, err)
	var req prompb.WriteRequest
	require.NoError(t, proto.Unmarshal(raw, &req))
	require.Len(t, req.Timeseries, b.series)
	var names []string
	for _, ts := range req.Timeseries {
		names = append(names, ts.Labels[0].Value)
	}
	return names
}

func TestAppendSeriesProto_MatchesGeneratedCode(t *testing.T) {
	series := []prompb.TimeSeries{
		{Labels: []prompb.Label{{Name: "a", Value: "1"}, {Name: "empty"}, {}}, Samples: []prompb.Sample{{Value: 1, Timestamp: 1700000000000}, {}, {Value: math.Copysign(0, -1), Timestamp: -1}, {Value: math.NaN(), Timestamp: 127}, {Timestamp: 128}}},
		{Labels: []prompb.Label{{Name: "long", Value: string(make([]byte, 20000))}}},
		{},
		{Labels: []prompb.Label{{Name: "a"}}, Exemplars: []prompb.Exemplar{{Value: 1}}, Histograms: []prompb.Histogram{{Sum: 2}}},
	}
	var got []byte
	var err error
	for i := range series {
		got, err = appendSeriesProto(got, &series[i])
		require.NoError(t, err)
	}
	want, err := (&prompb.WriteRequest{Timeseries: series}).Marshal()
	require.NoError(t, err)
	require.Equal(t, want, got)
}

func TestEncodeGroup_CutsBlocks(t *testing.T) {
	newGroup := func(maxSeries, maxBytes int) *encodeGroup {
		q := newBackendQueue(cleanupWriteMetrics(t), true, blockOptions(), nil)
		return &encodeGroup{maxSeries: maxSeries, maxBytes: maxBytes, shards: []*blockShard{{}}, queues: []*backendQueue{q}}
	}
	sizes := func(g *encodeGroup) (sizes []int) {
		for _, b := range g.queues[0].blocks {
			blockNames(t, b)
			sizes = append(sizes, b.series)
		}
		return sizes
	}

	t.Run("joins requests up to the series limit", func(t *testing.T) {
		g := newGroup(10, 1<<20)
		g.push(numberedSeries(0, 4), 0)
		g.push(numberedSeries(4, 8), 0)
		require.Empty(t, sizes(g))
		g.push(numberedSeries(8, 12), 0) // does not fit any more
		require.Equal(t, []int{8}, sizes(g))
		g.push(numberedSeries(12, 18), 0) // fills the block exactly
		require.Equal(t, []int{8, 10}, sizes(g))
	})
	t.Run("splits a large request", func(t *testing.T) {
		g := newGroup(10, 1<<20)
		g.push(numberedSeries(0, 25), 0)
		require.Equal(t, []int{10, 10}, sizes(g))
		g.seal(g.shards[0].takeOlderThan(0))
		require.Equal(t, []int{10, 10, 5}, sizes(g))
	})
	t.Run("respects the size limit", func(t *testing.T) {
		g := newGroup(1000, 100)
		g.push(numberedSeries(0, 100), 0)
		require.NotEmpty(t, sizes(g))
		for _, b := range g.queues[0].blocks {
			raw, err := snappy.Decode(nil, b.data)
			require.NoError(t, err)
			require.Less(t, len(raw), 100+50)
		}
	})
	t.Run("does not keep spare memory", func(t *testing.T) {
		g := newGroup(10, 1<<20)
		g.push(numberedSeries(0, 10), 0)
		b := g.queues[0].blocks[0]
		require.LessOrEqual(t, cap(b.data), len(b.data)+64)
		require.Equal(t, int64(len(b.data)), g.queues[0].bytes.Load())
	})
}

func TestBlockEngine_FlushesPartialBlocks(t *testing.T) {
	bodies := make(chan int, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { bodies <- 1 }))
	t.Cleanup(server.Close)
	pushgw := pconf.Pushgw{WriterOpt: blockOptions(), Writers: []pconf.WriterOptions{{Url: server.URL}}}
	pushgw.WriterOpt.FlushIntervalMs = 100
	pushgw.PreCheck()
	ws := NewWriters(pushgw)

	start := time.Now()
	require.NoError(t, ws.PushSample("0", numberedSeries(0, 1)[0]))
	select {
	case <-bodies:
		require.GreaterOrEqual(t, time.Since(start), 90*time.Millisecond)
	case <-time.After(5 * time.Second):
		t.Fatal("the block was not flushed")
	}
}

func TestBlockEngine_SharesEncodingOnlyBetweenPlainWriters(t *testing.T) {
	pushgw := pconf.Pushgw{WriterOpt: blockOptions(), Writers: []pconf.WriterOptions{
		{Url: "http://127.0.0.1:1/a"}, {Url: "http://127.0.0.1:1/b", AsyncWrite: true},
		{Url: "http://127.0.0.1:1/c", WriteRelabels: []*pconf.RelabelConfig{{Action: Keep}}},
	}}
	pushgw.PreCheck()
	e := NewWriters(pushgw).engine

	require.Len(t, e.queues, 3)
	require.Len(t, e.groups, 2)
	for _, g := range e.groups {
		if len(g.relabels) == 0 {
			require.Len(t, g.queues, 2)
			require.NotEqual(t, g.queues[0].critical, g.queues[1].critical)
		} else {
			require.Len(t, g.queues, 1)
		}
	}
}

func TestBackendQueue_NonCriticalDropsWhenFull(t *testing.T) {
	key := cleanupWriteMetrics(t)
	opt := blockOptions()
	opt.MaxQueueBytes = 10
	q := newBackendQueue(key, false, opt, nil)

	q.push(&block{data: make([]byte, 8), series: 2})
	q.push(&block{data: make([]byte, 8), series: 3})

	require.Len(t, q.blocks, 1)
	require.Equal(t, int64(8), q.bytes.Load())
	require.Equal(t, 3.0, testutil.ToFloat64(pstat.CounterWriteErrorTotal.WithLabelValues(key)))
	require.Equal(t, 1.0, testutil.ToFloat64(pstat.CounterDroppedBlocks.WithLabelValues(key, "queue_full")))
	require.NoError(t, (&blockEngine{queues: []*backendQueue{q}}).overLimit(), "only critical backends reject requests")
}

func TestBackendQueue_Retries(t *testing.T) {
	unavailable := errors.New("unavailable")
	cases := []struct {
		name     string
		critical bool
		results  func(attempt int) (int, error)
		attempts int
		dropped  string
	}{
		{"delivered", true, func(int) (int, error) { return 0, nil }, 1, ""},
		{"rejected is not repeated", true, func(int) (int, error) { return http.StatusBadRequest, nil }, 1, "rejected"},
		{"throttled is repeated", true, func(n int) (int, error) {
			if n < 3 {
				return http.StatusTooManyRequests, nil
			}
			return 0, nil
		}, 3, ""},
		// 30+60+...+3840ms is 7.65s, one more wait of 5s would exceed RetryCount*RetryInterval = 10s.
		{"critical gives up after the total time", true, func(int) (int, error) { return 0, unavailable }, 9, "retry_exhausted"},
		{"non-critical gives up early", false, func(int) (int, error) { return 0, unavailable }, nonCriticalRetryCount, "retry_exhausted"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				key := cleanupWriteMetrics(t)
				attempts := 0
				q := newBackendQueue(key, tt.critical, blockOptions(), func(*block) (int, error) {
					attempts++
					return tt.results(attempts)
				})
				start := time.Now()
				q.deliver(&block{series: 5})

				require.Equal(t, tt.attempts, attempts)
				require.LessOrEqual(t, time.Since(start), 10*time.Second)
				require.Equal(t, 5.0, testutil.ToFloat64(pstat.CounterWriteTotal.WithLabelValues(key)))
				for _, reason := range []string{"rejected", "retry_exhausted"} {
					want := 0.0
					if reason == tt.dropped {
						want = 1
					}
					require.Equal(t, want, testutil.ToFloat64(pstat.CounterDroppedBlocks.WithLabelValues(key, reason)), reason)
				}
			})
		})
	}
}

func TestWriterSendBlock_ReportsRejection(t *testing.T) {
	var status atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(int(status.Load())) }))
	t.Cleanup(server.Close)
	pushgw := pconf.Pushgw{Writers: []pconf.WriterOptions{{Url: server.URL}}}
	pushgw.PreCheck()
	w := NewWriters(pushgw).backends[server.URL].(WriterType)
	b := &block{data: snappy.Encode(nil, nil)}

	for _, tt := range []struct {
		status, want int
		failed       bool
	}{{204, 0, false}, {400, 400, false}, {429, 429, false}, {503, 0, true}} {
		status.Store(int64(tt.status))
		got, err := w.sendBlock(b)
		require.Equal(t, tt.want, got)
		require.Equal(t, tt.failed, err != nil)
	}
	status.Store(429)
	require.NoError(t, w.Post(b.data), "the legacy engine does not repeat any 4xx")
}

type lockedKafkaProducer struct {
	mu       sync.Mutex
	messages []*sarama.ProducerMessage
}

func (p *lockedKafkaProducer) Send(message *sarama.ProducerMessage) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.messages = append(p.messages, message)
	return nil
}

func (*lockedKafkaProducer) Close() error { return nil }

func TestBlockEngine_KafkaMessagesMatchLegacy(t *testing.T) {
	key := cleanupWriteMetrics(t)
	input := func() []prompb.TimeSeries {
		series := numberedSeries(0, 3)
		series[1].Samples = []prompb.Sample{{Value: math.NaN(), Timestamp: 1}, {Value: 2, Timestamp: 2}}
		series[2].Samples = []prompb.Sample{{Value: math.NaN(), Timestamp: 1}}
		return series
	}
	legacy, blocks := &lockedKafkaProducer{}, &lockedKafkaProducer{}
	KafkaWriterType{Client: legacy, RetryCount: 1}.Write(key, input())
	want, err := legacy.messages[0].Value.Encode()
	require.NoError(t, err)

	opt := blockOptions()
	opt.QueuePopSize = 3
	e := newBlockEngine(pconf.Pushgw{WriterOpt: opt}, map[string]Writer{
		key: KafkaWriterType{Client: blocks, Opts: pconf.KafkaWriterOptions{Concurrency: 1}},
	})
	series := input()
	require.NoError(t, e.push(series))

	require.Eventually(t, func() bool { blocks.mu.Lock(); defer blocks.mu.Unlock(); return len(blocks.messages) == 1 }, 5*time.Second, 5*time.Millisecond)
	got, err := blocks.messages[0].Value.Encode()
	require.NoError(t, err)
	require.Equal(t, string(want), string(got))
	require.True(t, json.Valid(got))
	require.True(t, math.IsNaN(series[1].Samples[0].Value), "other backends still get the NaN samples")
}

func TestBlockEngine_ConcurrentPushesDeliverEverySeriesOnce(t *testing.T) {
	key := cleanupWriteMetrics(t)
	var mu sync.Mutex
	seen := map[string]int{}
	opt := blockOptions()
	opt.QueueNumber, opt.FlushIntervalMs = 4, 20
	g := &encodeGroup{maxSeries: 10, maxBytes: 1 << 20}
	for i := 0; i < 4; i++ {
		g.shards = append(g.shards, &blockShard{})
	}
	q := newBackendQueue(key, true, opt, func(b *block) (int, error) {
		names := blockNames(t, b)
		mu.Lock()
		defer mu.Unlock()
		for _, name := range names {
			seen[name]++
		}
		return 0, nil
	})
	q.maxBytes = math.MaxInt64
	q.start(4)
	g.queues = []*backendQueue{q}
	e := &blockEngine{groups: []*encodeGroup{g}, queues: []*backendQueue{q}}
	go e.flushLoop(20 * time.Millisecond)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				from := (i*100 + j) * 7
				_ = e.push(numberedSeries(from, from+7))
			}
		}()
	}
	wg.Wait()

	require.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(seen) == 5600 }, 10*time.Second, 10*time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	for name, count := range seen {
		require.Equal(t, 1, count, name)
	}
	require.Eventually(t, func() bool { return q.bytes.Load() == 0 }, time.Second, time.Millisecond)
}
