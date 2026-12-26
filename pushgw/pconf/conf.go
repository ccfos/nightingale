package pconf

import (
	"log"
	"net"
	"net/http"
	"regexp"
	"runtime"
	"time"

	"github.com/ccfos/nightingale/v6/pkg/tlsx"

	"github.com/prometheus/common/model"
)

type Pushgw struct {
	UpdateTargetRetryCount         int
	UpdateTargetRetryIntervalMills int64
	UpdateTargetTimeoutMills       int64
	UpdateTargetBatchSize          int
	UpdateTargetByUrlConcurrency   int

	GetHeartbeatFromMetric bool // 是否从时序数据中提取机器心跳时间，默认 false
	BusiGroupLabelKey      string
	IdentMetrics           []string
	IdentStatsThreshold    int // only idents pushing more samples per minute than this are exposed in n9e_pushgw_sample_received_by_ident
	IdentDropThreshold     int // 每分钟单个 ident 的样本数超过该阈值，则丢弃
	WriteConcurrency       int

	// ProxyInflightMax 控制 /proxy/v1/write 的并发上限。超过阈值直接返回 429，
	// 把背压交给客户端 WAL（remote_write 协议原生支持）。<=0 使用默认值。
	ProxyInflightMax int

	// ProxyMaxBodyBytes 限制 /proxy/v1/write 单个请求 body 的最大字节数，超过返回 413。
	// 和 ProxyInflightMax 配套：并发 × 单请求大小 = pushgw 内存占用上限。<=0 使用默认值。
	ProxyMaxBodyBytes int64

	// ProxyConcurrentForward 控制 /proxy/v1/write 转发给多个 writer 时是否并行。
	// 默认 false 串行；置 true 且 writer 数大于 1 时并行转发，把单请求耗时从 sum(latency)
	// 降到 max(latency)，同时缩短 in-flight slot 持有时间、缓解慢 writer 拖累健康 writer。
	ProxyConcurrentForward bool

	LabelRewrite     bool
	ForceUseServerTS bool
	DebugSample      map[string]string
	DropSample       []map[string]string
	WriterOpt        WriterGlobalOpt
	Writers          []WriterOptions
	KafkaWriters     []KafkaWriterOptions
}

const (
	EngineLegacy = "legacy"
	EngineBlock  = "block"
)

type WriterGlobalOpt struct {
	// Engine selects how samples are queued and sent, "legacy" (default) or "block".
	// legacy queues single series; block encodes them on arrival and queues compressed blocks per writer.
	Engine string

	QueueMaxSize            int
	QueuePopSize            int     // max series per write request
	QueueNumber             int     // 每个 writer 固定数量的队列
	QueueWaterMark          float64 // 队列将满，开始丢弃数据的水位，比如 0.8
	AllQueueMaxSize         int64   // 自动计算得到，无需配置
	AllQueueMaxSizeInterval int
	RetryCount              int
	RetryInterval           int64
	OverLimitStatusCode     int

	// The options below are only used by the block engine, which ignores QueueMaxSize and QueueWaterMark.

	MaxBlockBytes   int   // max size of a write request before compression
	FlushIntervalMs int64 // how long to wait for a block to fill up
	MaxQueueBytes   int64 // max compressed bytes queued per writer
}

type WriterOptions struct {
	Url           string
	BasicAuthUser string
	BasicAuthPass string
	Concurrency   int  // number of concurrent requests of the block engine
	AsyncWrite    bool // 如果有多个转发 writer，对应不重要的 writer，可以设置为 true，异步转发提供转发效率

	Timeout               int64
	DialTimeout           int64
	TLSHandshakeTimeout   int64
	ExpectContinueTimeout int64
	IdleConnTimeout       int64
	KeepAlive             int64

	MaxConnsPerHost     int
	MaxIdleConns        int
	MaxIdleConnsPerHost int

	Headers []string

	WriteRelabels []*RelabelConfig

	tlsx.ClientConfig

	// writer 是在配置文件中写死的，不支持动态更新，所以启动的时候就初始化好
	// 后面大概率也不需要动态更新，pushgw 甚至想单独拆出来作为一个独立的进程提供服务
	HTTPTransport *http.Transport
}

type SASLConfig struct {
	Enable       bool
	User         string
	Password     string
	Mechanism    string
	Version      int16
	Handshake    bool
	AuthIdentity string
}

type KafkaWriterOptions struct {
	Typ     string
	Brokers []string
	Topic   string
	Version string
	Timeout int64

	Concurrency int // number of concurrent sends of the block engine

	SASL *SASLConfig

	WriteRelabels []*RelabelConfig
}

type RelabelConfig struct {
	SourceLabels  model.LabelNames `json:"source_labels"`
	Separator     string           `json:"separator"`
	Regex         string           `json:"regex"`
	RegexCompiled *regexp.Regexp
	If            string `json:"if"`
	IfRegex       *regexp.Regexp
	Modulus       uint64 `json:"modulus"`
	TargetLabel   string `json:"target_label"`
	Replacement   string `json:"replacement"`
	Action        string `json:"action"`
}

// preCheckBlockEngine fills in the defaults of the block engine. It runs before the
// common defaults, some of which differ.
func (p *Pushgw) preCheckBlockEngine() {
	if p.WriterOpt.QueuePopSize <= 0 {
		p.WriterOpt.QueuePopSize = 10000
	}

	if p.WriterOpt.MaxBlockBytes <= 0 {
		p.WriterOpt.MaxBlockBytes = 4 * 1024 * 1024
	}

	if p.WriterOpt.FlushIntervalMs <= 0 {
		p.WriterOpt.FlushIntervalMs = 1000
	}

	if p.WriterOpt.MaxQueueBytes <= 0 {
		// larger machines serve more agents and have more memory
		p.WriterOpt.MaxQueueBytes = min(max(int64(runtime.NumCPU())*32, 128), 2048) * 1024 * 1024
	}

	concurrency := min(max(4*runtime.NumCPU(), 16), 64)
	for i := range p.Writers {
		if p.Writers[i].Concurrency <= 0 {
			p.Writers[i].Concurrency = concurrency
		}
		if p.Writers[i].MaxIdleConnsPerHost <= 0 {
			p.Writers[i].MaxIdleConnsPerHost = p.Writers[i].Concurrency
		}
	}
	for i := range p.KafkaWriters {
		if p.KafkaWriters[i].Concurrency <= 0 {
			p.KafkaWriters[i].Concurrency = concurrency
		}
	}
}

func (p *Pushgw) PreCheck() {
	switch p.WriterOpt.Engine {
	case "", EngineLegacy:
	case EngineBlock:
		p.preCheckBlockEngine()
	default:
		log.Fatalf("unknown Pushgw.WriterOpt.Engine: %q, must be %q or %q", p.WriterOpt.Engine, EngineLegacy, EngineBlock)
	}

	if p.UpdateTargetRetryCount <= 0 {
		p.UpdateTargetRetryCount = 3
	}

	if p.UpdateTargetRetryIntervalMills <= 0 {
		p.UpdateTargetRetryIntervalMills = 500
	}

	if p.UpdateTargetTimeoutMills <= 0 {
		p.UpdateTargetTimeoutMills = 3000
	}

	if p.UpdateTargetBatchSize <= 0 {
		p.UpdateTargetBatchSize = 20
	}

	if p.UpdateTargetByUrlConcurrency <= 0 {
		p.UpdateTargetByUrlConcurrency = 10
	}

	if p.BusiGroupLabelKey == "" {
		p.BusiGroupLabelKey = "busigroup"
	}

	if p.WriterOpt.QueueMaxSize <= 0 {
		p.WriterOpt.QueueMaxSize = 1000_000
	}

	if p.WriterOpt.QueuePopSize <= 0 {
		p.WriterOpt.QueuePopSize = 1000
	}

	if p.WriterOpt.QueueNumber <= 0 {
		if runtime.NumCPU() > 1 {
			p.WriterOpt.QueueNumber = runtime.NumCPU()
		} else {
			p.WriterOpt.QueueNumber = 128
		}
	}

	if p.WriterOpt.QueueWaterMark <= 0 {
		p.WriterOpt.QueueWaterMark = 0.1
	}

	p.WriterOpt.AllQueueMaxSize = int64(float64(p.WriterOpt.QueueNumber*p.WriterOpt.QueueMaxSize) * p.WriterOpt.QueueWaterMark)

	if p.WriterOpt.AllQueueMaxSizeInterval <= 0 {
		p.WriterOpt.AllQueueMaxSizeInterval = 200
	}

	if p.WriterOpt.RetryCount <= 0 {
		p.WriterOpt.RetryCount = 1000
	}

	if p.WriterOpt.RetryInterval <= 0 {
		p.WriterOpt.RetryInterval = 1
	}

	if p.WriterOpt.OverLimitStatusCode <= 0 {
		p.WriterOpt.OverLimitStatusCode = 499
	}

	if p.WriteConcurrency <= 0 {
		p.WriteConcurrency = 5000
	}

	if p.IdentStatsThreshold <= 0 {
		p.IdentStatsThreshold = 1500
	}

	if p.IdentDropThreshold <= 0 {
		p.IdentDropThreshold = 5000000
	}

	if p.ProxyInflightMax <= 0 {
		p.ProxyInflightMax = 1000
	}

	if p.ProxyMaxBodyBytes <= 0 {
		p.ProxyMaxBodyBytes = 32 * 1024 * 1024
	}

	for index := range p.Writers {
		// 超时不能为 0：0 会被透传成 transport 的"无超时"，端点 hang 死时
		// 写出 goroutine 永久卡住，非关键 backend 的并发配额也永不释放。
		// 默认值与 etc/config.toml 示例一致
		if p.Writers[index].Timeout <= 0 {
			p.Writers[index].Timeout = 10000
		}

		if p.Writers[index].DialTimeout <= 0 {
			p.Writers[index].DialTimeout = 3000
		}

		if p.Writers[index].TLSHandshakeTimeout <= 0 {
			p.Writers[index].TLSHandshakeTimeout = 30000
		}

		// Go keeps only 2 idle connections per host by default, which makes the
		// concurrent senders reconnect all the time.
		if p.Writers[index].MaxIdleConnsPerHost <= 0 {
			p.Writers[index].MaxIdleConnsPerHost = p.WriterOpt.QueueNumber
		}

		for _, relabel := range p.Writers[index].WriteRelabels {
			if relabel.Regex == "" {
				relabel.Regex = "(.*)"
			}

			regex, err := regexp.Compile("^(?:" + relabel.Regex + ")$")
			if err != nil {
				log.Fatalln("failed to compile regexp:", relabel.Regex, "error:", err)
			}

			relabel.RegexCompiled = regex

			if relabel.Separator == "" {
				relabel.Separator = ";"
			}

			if relabel.Action == "" {
				relabel.Action = "replace"
			}

			if relabel.Replacement == "" {
				relabel.Replacement = "$1"
			}
		}

		tlsConf, err := p.Writers[index].ClientConfig.TLSConfig()
		if err != nil {
			panic(err)
		}

		// 初始化 http transport
		p.Writers[index].HTTPTransport = &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   time.Duration(p.Writers[index].DialTimeout) * time.Millisecond,
				KeepAlive: time.Duration(p.Writers[index].KeepAlive) * time.Millisecond,
			}).DialContext,
			ResponseHeaderTimeout: time.Duration(p.Writers[index].Timeout) * time.Millisecond,
			TLSHandshakeTimeout:   time.Duration(p.Writers[index].TLSHandshakeTimeout) * time.Millisecond,
			ExpectContinueTimeout: time.Duration(p.Writers[index].ExpectContinueTimeout) * time.Millisecond,
			MaxConnsPerHost:       p.Writers[index].MaxConnsPerHost,
			MaxIdleConns:          p.Writers[index].MaxIdleConns,
			MaxIdleConnsPerHost:   p.Writers[index].MaxIdleConnsPerHost,
			IdleConnTimeout:       time.Duration(p.Writers[index].IdleConnTimeout) * time.Millisecond,
		}

		if tlsConf != nil {
			p.Writers[index].HTTPTransport.TLSClientConfig = tlsConf
		}

	}
}
