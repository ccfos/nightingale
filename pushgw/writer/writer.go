package writer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IBM/sarama"
	"github.com/ccfos/nightingale/v6/pkg/fasttime"
	"github.com/ccfos/nightingale/v6/pushgw/kafka"
	"github.com/ccfos/nightingale/v6/pushgw/pconf"
	"github.com/ccfos/nightingale/v6/pushgw/pstat"

	"github.com/golang/protobuf/proto"
	"github.com/golang/snappy"
	"github.com/prometheus/client_golang/api"
	"github.com/prometheus/prometheus/prompb"
	"github.com/toolkits/pkg/logger"
)

type WriterType struct {
	Opts             pconf.WriterOptions
	ForceUseServerTS bool
	Client           api.Client
	RetryCount       int
	RetryInterval    int64 // 单位秒
}

// forceSampleTS 在开启 forceUseServerTS 时将每条 TS 的首个 sample 时间戳重写为当前服务端时间。
func forceSampleTS(items []prompb.TimeSeries) {
	ts := int64(fasttime.UnixTimestamp()) * 1000
	for i := 0; i < len(items); i++ {
		if len(items[i].Samples) == 0 {
			continue
		}
		items[i].Samples[0].Timestamp = ts
	}
}

// marshalAndSnappyEncode 用池化缓冲完成 proto.Marshal + snappy.Encode。
// 返回的 encoded 与释放函数需配对使用：调用方在 HTTP Post 完成（含重试）后调用 release()。
// 原实现每次 Write 都产生两块新堆分配：proto.Marshal 内部 make([]byte,size) 与
// snappy.Encode(nil,...) 的 make([]byte,MaxEncodedLen)，在 pprof 中合计占 ~10% CPU。
func marshalAndSnappyEncode(items []prompb.TimeSeries) (encoded []byte, release func(), err error) {
	req := prompb.WriteRequest{Timeseries: items}
	size := req.Size()

	marshalBufP := marshalBufPool.Get().(*[]byte)
	marshalBuf := *marshalBufP
	if cap(marshalBuf) < size {
		marshalBuf = make([]byte, size)
	} else {
		marshalBuf = marshalBuf[:size]
	}
	*marshalBufP = marshalBuf

	if _, err = req.MarshalToSizedBuffer(marshalBuf); err != nil {
		if cap(*marshalBufP) <= maxPooledBufCap {
			marshalBufPool.Put(marshalBufP)
		}
		return nil, nil, err
	}

	// snappy.MaxEncodedLen 在 src 超过 0xFFFFFFFF (4GB) 时返回 -1，
	// 直接走下面的 slice 表达式会 panic，这里先挡一道返回普通 error，避免 pushgw 整进程崩溃。
	maxEnc := snappy.MaxEncodedLen(len(marshalBuf))
	if maxEnc < 0 {
		if cap(*marshalBufP) <= maxPooledBufCap {
			marshalBufPool.Put(marshalBufP)
		}
		return nil, nil, fmt.Errorf("snappy: message too large to encode: %d bytes", len(marshalBuf))
	}

	snappyBufP := snappyEncBufPool.Get().(*[]byte)
	snappyBuf := *snappyBufP
	if cap(snappyBuf) < maxEnc {
		snappyBuf = make([]byte, maxEnc)
	} else {
		snappyBuf = snappyBuf[:maxEnc]
	}
	encoded = snappy.Encode(snappyBuf, marshalBuf)
	*snappyBufP = encoded

	release = func() {
		if cap(*marshalBufP) <= maxPooledBufCap {
			marshalBufPool.Put(marshalBufP)
		}
		if cap(*snappyBufP) <= maxPooledBufCap {
			snappyEncBufPool.Put(snappyBufP)
		}
	}
	return encoded, release, nil
}

func beforeWrite(key string, items []prompb.TimeSeries, forceUseServerTS bool, encodeType string) ([]byte, error) {
	pstat.CounterWriteTotal.WithLabelValues(key).Add(float64(len(items)))

	if forceUseServerTS {
		forceSampleTS(items)
	}

	if encodeType == "proto" {
		req := &prompb.WriteRequest{
			Timeseries: items,
		}

		return proto.Marshal(req)
	}
	// 如果是 json 格式，将 NaN 值的数据丢弃掉
	return json.Marshal(filterNaNSamples(items))
}

var (
	marshalBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 256*1024)
			return &b
		},
	}
	snappyEncBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 512*1024)
			return &b
		},
	}
)

const maxPooledBufCap = 8 * 1024 * 1024

// nonCriticalRetryCount 是非关键 backend（AsyncWrite 的 HTTP writer、Kafka writer）写失败的
// 总尝试次数上限。非关键数据本就允许丢，若复用全局 RetryCount（默认 1000，约 17 分钟），
// 失败的 goroutine 会长时间占住并发配额，几次不成应直接放弃
const nonCriticalRetryCount = 3

func filterNaNSamples(items []prompb.TimeSeries) []prompb.TimeSeries {
	// 早期检查：如果没有NaN值，直接返回原始数据
	hasNaN := false
	for i := range items {
		for j := range items[i].Samples {
			if math.IsNaN(items[i].Samples[j].Value) {
				hasNaN = true
				break
			}
		}
		if hasNaN {
			break
		}
	}

	if !hasNaN {
		return items
	}

	// 有NaN值时进行过滤，原地修改以减少内存分配
	for i := range items {
		samples := items[i].Samples
		validCount := 0

		// 原地过滤 samples，避免额外的内存分配
		for j := range samples {
			if !math.IsNaN(samples[j].Value) {
				if validCount != j {
					samples[validCount] = samples[j]
				}
				validCount++
			}
		}

		// 保留所有时间序列，即使没有有效样本（此时Samples为空）
		items[i].Samples = samples[:validCount]
	}

	return items
}

func (w WriterType) Write(key string, items []prompb.TimeSeries, headers ...map[string]string) {
	if len(items) == 0 {
		return
	}

	items = Relabel(items, w.Opts.WriteRelabels)
	if len(items) == 0 {
		return
	}

	start := time.Now()
	defer func() {
		pstat.ForwardDuration.WithLabelValues(key).Observe(time.Since(start).Seconds())
	}()

	pstat.CounterWriteTotal.WithLabelValues(key).Add(float64(len(items)))
	if w.ForceUseServerTS {
		forceSampleTS(items)
	}

	encoded, release, err := marshalAndSnappyEncode(items)
	if err != nil {
		logger.Warningf("marshal prom data to proto got error: %v, data: %+v", err, items)
		return
	}
	defer release()

	for i := 0; i < w.RetryCount; i++ {
		err := w.Post(encoded, headers...)
		if err == nil {
			break
		}

		pstat.CounterWriteErrorTotal.WithLabelValues(key).Add(float64(len(items)))
		logger.Warningf("post to %s got error: %v in %d times", w.Opts.Url, err, i)

		if i == 0 {
			logger.Warning("example timeseries:", items[0].String())
		}

		time.Sleep(time.Duration(w.RetryInterval) * time.Second)
	}
}

func (w WriterType) Post(req []byte, headers ...map[string]string) error {
	_, err := w.post(req, headers...)
	return err
}

// post tries the addresses of the writer in turn. A 4xx response is not an error, because
// sending the same data again would not help; its status code is returned instead.
func (w WriterType) post(req []byte, headers ...map[string]string) (int, error) {
	urls := strings.Split(w.Opts.Url, ",")
	var rejected int
	var err error
	var newRequestErr error
	var httpReq *http.Request
	for _, url := range urls {
		httpReq, newRequestErr = http.NewRequest("POST", url, bytes.NewReader(req))
		if newRequestErr != nil {
			logger.Warningf("create remote write:%s request got error: %s", url, newRequestErr.Error())
			continue
		}

		httpReq.Header.Add("Content-Encoding", "snappy")
		httpReq.Header.Set("Content-Type", "application/x-protobuf")
		httpReq.Header.Set("User-Agent", "n9e")
		httpReq.Header.Set("X-Prometheus-Remote-Write-Version", "0.1.0")

		if len(headers) > 0 {
			for k, v := range headers[0] {
				httpReq.Header.Set(k, v)
			}
		}

		if w.Opts.BasicAuthUser != "" {
			httpReq.SetBasicAuth(w.Opts.BasicAuthUser, w.Opts.BasicAuthPass)
		}

		headerCount := len(w.Opts.Headers)
		if headerCount > 0 && headerCount%2 == 0 {
			for i := 0; i < len(w.Opts.Headers); i += 2 {
				httpReq.Header.Add(w.Opts.Headers[i], w.Opts.Headers[i+1])
				if w.Opts.Headers[i] == "Host" {
					httpReq.Host = w.Opts.Headers[i+1]
				}
			}
		}

		resp, body, e := w.Client.Do(context.Background(), httpReq)
		if e != nil {
			logger.Warningf("push data with remote write:%s request got error: %v, response body: %s", url, e, string(body))
			err = e
			continue
		}

		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			rejected = resp.StatusCode
			// 解码并解析 req 以便打印指标信息
			decoded, decodeErr := snappy.Decode(nil, req)
			metricsInfo := "failed to decode request"
			if decodeErr == nil {
				var writeReq prompb.WriteRequest
				if unmarshalErr := proto.Unmarshal(decoded, &writeReq); unmarshalErr == nil {
					metricsInfo = fmt.Sprintf("timeseries count: %d", len(writeReq.Timeseries))
					logger.Warningf("push data with remote write:%s request got status code: %v, response body: %s, %s", url, resp.StatusCode, string(body), metricsInfo)
					// 只打印前几条样本，避免日志泛滥
					sampleCount := 5
					if sampleCount > len(writeReq.Timeseries) {
						sampleCount = len(writeReq.Timeseries)
					}
					for i := 0; i < sampleCount; i++ {
						logger.Warningf("push data with remote write:%s timeseries: [%d] %s", url, i, writeReq.Timeseries[i].String())
					}
				} else {
					metricsInfo = fmt.Sprintf("failed to unmarshal: %v", unmarshalErr)
					logger.Warningf("push data with remote write:%s request got status code: %v, response body: %s, metrics: %s", url, resp.StatusCode, string(body), metricsInfo)
				}
			} else {
				metricsInfo = fmt.Sprintf("failed to decode: %v", decodeErr)
				logger.Warningf("push data with remote write:%s request got status code: %v, response body: %s, metrics: %s", url, resp.StatusCode, string(body), metricsInfo)
			}
			continue
		}

		if resp.StatusCode >= 500 {
			err = fmt.Errorf("push data with remote write:%s request got status code: %v, response body: %s", url, resp.StatusCode, string(body))
			logger.Warning(err)
			continue
		}

		return 0, nil
	}

	return rejected, err
}

type WritersType struct {
	pushgw      pconf.Pushgw
	backends    map[string]Writer
	queues      map[string]*IdentQueue
	AllQueueLen atomic.Value
	// 每个非关键 backend 一个独立的并发计数器（上限都是 pushConcurrencyLimit），
	// 避免某个故障 writer 占满全局并发额度后，连累其他健康 writer 的数据被丢弃。
	// backends 在启动时初始化完毕后不再变更，因此运行期对该 map 只有读操作，无需加锁。
	pushConcurrency map[string]*atomic.Int64
	// 单个 backend 的在途写出 goroutine 上限，按核数推算而非读配置：正常在途量随消费者数
	// （QueueNumber，默认 NumCPU）缩放；故障时每个在途 goroutine 持有 ~1MB 缓冲直到重试
	// 结束，该值同时是故障 backend 的内存堆积上限，配太大（如上万）会有 OOM 风险
	pushConcurrencyLimit int64
	nextQueue            atomic.Uint64
	engine               *blockEngine // nil unless WriterOpt.Engine is "block"
	sync.RWMutex
}

type IdentQueue struct {
	list    *SafeListLimited
	closeCh chan struct{}
	ts      atomic.Int64
}

func (ws *WritersType) ReportQueueStats(queueid string, identQueue *IdentQueue) (interface{}, bool) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-identQueue.closeCh:
			return nil, false
		case <-ticker.C:
			ws.RLock()
			if ws.queues[queueid] == identQueue {
				count := identQueue.list.Len()
				pstat.GaugeSampleQueueSize.WithLabelValues(queueid).Set(float64(count))
			}
			ws.RUnlock()
		}
	}
}

func (ws *WritersType) SetAllQueueLen() {
	for {
		curMetricLen := 0
		ws.RLock()
		for _, q := range ws.queues {
			curMetricLen += q.list.Len()
		}
		ws.RUnlock()
		ws.AllQueueLen.Store(int64(curMetricLen))
		time.Sleep(time.Duration(ws.pushgw.WriterOpt.AllQueueMaxSizeInterval) * time.Millisecond)
	}
}

func NewWriters(pushgwConfig pconf.Pushgw) *WritersType {
	writers := &WritersType{
		backends:             make(map[string]Writer),
		queues:               make(map[string]*IdentQueue),
		pushgw:               pushgwConfig,
		AllQueueLen:          atomic.Value{},
		pushConcurrency:      make(map[string]*atomic.Int64),
		pushConcurrencyLimit: int64(max(16, runtime.NumCPU())),
	}

	writers.Init()

	if pushgwConfig.WriterOpt.Engine == pconf.EngineBlock {
		writers.engine = newBlockEngine(pushgwConfig, writers.backends)
		return writers
	}

	go writers.SetAllQueueLen()
	go writers.CleanExpQueue()
	return writers
}

func (ws *WritersType) Put(name string, writer Writer) {
	ws.backends[name] = writer
	ws.pushConcurrency[name] = &atomic.Int64{}
}

func (ws *WritersType) isCriticalBackend(key string) bool {
	backend, exists := ws.backends[key]
	if !exists {
		return false
	}

	// 使用类型断言判断
	switch backend.(type) {
	case WriterType:
		if backend.(WriterType).Opts.AsyncWrite {
			return false
		}

		// HTTP Writer 作为关键后端
		return true
	case KafkaWriterType:
		// Kafka Writer 作为非关键后端
		return false
	default:
		// 未知类型，保守起见作为关键后端
		logger.Warningf("Unknown backend type: %T, treating as critical", backend)
		return true
	}
}

func (ws *WritersType) CleanExpQueue() {
	for {
		ws.cleanExpiredQueues(time.Now().Unix())
		time.Sleep(time.Second * 600)
	}
}

func (ws *WritersType) cleanExpiredQueues(now int64) {
	ws.Lock()
	for ident := range ws.queues {
		identQueue := ws.queues[ident]
		if identQueue == nil {
			delete(ws.queues, ident)
			logger.Warningf("Write channel(%s) not found", ident)
			continue
		}

		if now-identQueue.ts.Load() > 3600 {
			close(identQueue.closeCh)
			pstat.GaugeSampleQueueSize.DeleteLabelValues(ident)
			delete(ws.queues, ident)
		}
	}
	ws.Unlock()
}

func (ws *WritersType) PushSample(queueid string, v interface{}) error {
	if ws.engine != nil {
		ts, ok := v.(prompb.TimeSeries)
		if !ok {
			return fmt.Errorf("unexpected sample type: %T", v)
		}
		return ws.engine.push([]prompb.TimeSeries{ts})
	}

	ws.pushToQueue(queueid, []interface{}{v})
	return nil
}

// PushBatch queues the series of one request. The caller must not use them afterwards.
func (ws *WritersType) PushBatch(series []prompb.TimeSeries) error {
	if ws.engine != nil {
		return ws.engine.push(series)
	}

	if len(series) == 0 {
		return nil
	}

	items := make([]interface{}, len(series))
	for i := range series {
		items[i] = series[i]
	}

	queueid := ws.nextQueue.Add(1) % uint64(ws.pushgw.WriterOpt.QueueNumber)
	ws.pushToQueue(strconv.FormatUint(queueid, 10), items)
	return nil
}

// OverLimit returns an error if new samples have to be rejected because too many are queued.
// It logs and counts the rejection. The error is meant to be sent to the client.
func (ws *WritersType) OverLimit() error {
	if ws.engine != nil {
		return ws.engine.overLimit()
	}

	curLen := ws.AllQueueLen.Load().(int64)
	if curLen > ws.pushgw.WriterOpt.AllQueueMaxSize {
		pstat.CounterPushQueueOverLimitTotal.Inc()
		err := fmt.Errorf("write queue full, metric count over limit: %d", curLen)
		logger.Warning(err)
		return err
	}
	return nil
}

func (ws *WritersType) pushToQueue(queueid string, items []interface{}) {
	ws.RLock()
	queue := ws.queues[queueid]
	var succ bool
	if queue != nil {
		succ = queue.push(items)
		ws.RUnlock()
	} else {
		ws.RUnlock()
		ws.Lock()
		queue = ws.queues[queueid]
		if queue == nil {
			queue = &IdentQueue{
				list:    NewSafeListLimited(ws.pushgw.WriterOpt.QueueMaxSize),
				closeCh: make(chan struct{}),
			}
			ws.queues[queueid] = queue
			go ws.ReportQueueStats(queueid, queue)
			go ws.StartConsumer(queue)
		}
		succ = queue.push(items)
		ws.Unlock()
	}
	if !succ {
		logger.Warningf("Write channel(%s) full, current channel size: %d, dropped: %d, first item: %+v", queueid, queue.list.Len(), len(items), items[0])
		pstat.CounterPushQueueErrorTotal.WithLabelValues(queueid).Add(float64(len(items)))
	}
}

func (queue *IdentQueue) push(items []interface{}) bool {
	queue.ts.Store(time.Now().Unix())
	return queue.list.PushFrontBatch(items)
}

type Writer interface {
	Write(string, []prompb.TimeSeries, ...map[string]string)
}

func (ws *WritersType) StartConsumer(identQueue *IdentQueue) {
	for {
		select {
		case <-identQueue.closeCh:
			logger.Infof("write queue:%v closed", identQueue)
			return
		default:
			series := identQueue.list.PopBack(ws.pushgw.WriterOpt.QueuePopSize)
			if len(series) == 0 {
				time.Sleep(time.Millisecond * 400)
				continue
			}
			for key := range ws.backends {

				if ws.isCriticalBackend(key) {
					ws.backends[key].Write(key, series)
				} else {
					// 像 kafka 这种 writer 使用异步写入，防止因为写入太慢影响主流程
					ws.writeToNonCriticalBackend(key, series)
				}
			}
		}
	}
}

func (ws *WritersType) writeToNonCriticalBackend(key string, series []prompb.TimeSeries) {
	// 原子性地检查并增加该 backend 自己的并发数，配额按 backend 隔离，
	// 某个 backend 故障耗尽自己的配额时，只丢自己的数据，不影响其他 backend
	counter := ws.pushConcurrency[key]
	currentConcurrency := counter.Add(1)

	if currentConcurrency > ws.pushConcurrencyLimit {
		// 超过限制，立即减少计数并丢弃
		counter.Add(-1)
		logger.Warningf("push concurrency limit exceeded, current: %d, limit: %d, dropping %d series for backend: %s",
			currentConcurrency-1, ws.pushConcurrencyLimit, len(series), key)
		pstat.CounterWriteErrorTotal.WithLabelValues(key).Add(float64(len(series)))
		return
	}

	// 深拷贝数据，确保并发安全
	seriesCopy := ws.deepCopySeries(series)

	// 启动goroutine处理
	go func(backendKey string, data []prompb.TimeSeries) {
		defer func() {
			counter.Add(-1)
			if r := recover(); r != nil {
				logger.Errorf("panic in non-critical backend %s: %v", backendKey, r)
			}
		}()

		ws.backends[backendKey].Write(backendKey, data)
	}(key, seriesCopy)
}

// 完整的深拷贝方法
func (ws *WritersType) deepCopySeries(series []prompb.TimeSeries) []prompb.TimeSeries {
	seriesCopy := make([]prompb.TimeSeries, len(series))

	for i := range series {
		seriesCopy[i] = series[i]

		if len(series[i].Samples) > 0 {
			samples := make([]prompb.Sample, len(series[i].Samples))
			copy(samples, series[i].Samples)
			seriesCopy[i].Samples = samples
		}
	}

	return seriesCopy
}

func (ws *WritersType) Init() error {
	ws.AllQueueLen.Store(int64(0))

	if err := ws.initWriters(); err != nil {
		return err
	}

	return ws.initKafkaWriters()
}

func (ws *WritersType) initWriters() error {
	opts := ws.pushgw.Writers

	for i := range opts {
		cli, err := api.NewClient(api.Config{
			Address:      opts[i].Url,
			RoundTripper: opts[i].HTTPTransport,
		})

		if err != nil {
			return err
		}

		retryCount := ws.pushgw.WriterOpt.RetryCount
		if opts[i].AsyncWrite {
			retryCount = min(retryCount, nonCriticalRetryCount)
		}

		writer := WriterType{
			Opts:             opts[i],
			Client:           cli,
			ForceUseServerTS: ws.pushgw.ForceUseServerTS,
			RetryCount:       retryCount,
			RetryInterval:    ws.pushgw.WriterOpt.RetryInterval,
		}

		ws.Put(opts[i].Url, writer)
	}

	return nil
}

func initKafkaSASL(cfg *sarama.Config, opt pconf.KafkaWriterOptions) {
	if opt.SASL != nil && opt.SASL.Enable {
		cfg.Net.SASL.Enable = true
		cfg.Net.SASL.User = opt.SASL.User
		cfg.Net.SASL.Password = opt.SASL.Password
		cfg.Net.SASL.Mechanism = sarama.SASLMechanism(opt.SASL.Mechanism)
		cfg.Net.SASL.Version = opt.SASL.Version
		cfg.Net.SASL.Handshake = opt.SASL.Handshake
		cfg.Net.SASL.AuthIdentity = opt.SASL.AuthIdentity
	}
}

func (ws *WritersType) initKafkaWriters() error {
	opts := ws.pushgw.KafkaWriters

	for i := 0; i < len(opts); i++ {
		cfg := sarama.NewConfig()
		initKafkaSASL(cfg, opts[i])
		if opts[i].Timeout != 0 {
			cfg.Producer.Timeout = time.Duration(opts[i].Timeout) * time.Second
		}
		if opts[i].Version != "" {
			kafkaVersion, err := sarama.ParseKafkaVersion(opts[i].Version)
			if err != nil {
				logger.Warningf("parse kafka version got error: %v", err)
			} else {
				cfg.Version = kafkaVersion
			}
		}

		if opts[i].Typ == "" {
			opts[i].Typ = kafka.AsyncProducer
		}

		producer, err := kafka.New(opts[i].Typ, opts[i].Brokers, cfg)
		if err != nil {
			logger.Warningf("new kafka producer got error: %v", err)
			return err
		}

		writer := KafkaWriterType{
			Opts:             opts[i],
			ForceUseServerTS: ws.pushgw.ForceUseServerTS,
			Client:           producer,
			// Kafka writer 一律走非关键异步路径，重试次数同步收紧
			RetryCount:    min(ws.pushgw.WriterOpt.RetryCount, nonCriticalRetryCount),
			RetryInterval: ws.pushgw.WriterOpt.RetryInterval,
		}
		ws.Put(fmt.Sprintf("%v_%s", opts[i].Brokers, opts[i].Topic), writer)
	}

	return nil
}
