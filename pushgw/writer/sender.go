package writer

import (
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ccfos/nightingale/v6/pushgw/pconf"
	"github.com/ccfos/nightingale/v6/pushgw/pstat"

	"github.com/IBM/sarama"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/toolkits/pkg/logger"
)

const (
	minRetryBackoff = 30 * time.Millisecond
	maxRetryBackoff = 5 * time.Second
)

// backendQueue holds the blocks of one backend until its senders delivered them.
type backendQueue struct {
	key      string
	critical bool // a full queue rejects new requests instead of dropping blocks
	maxBytes int64
	bytes    atomic.Int64 // queued blocks and those being sent

	retryCount    int
	retryInterval time.Duration

	// send returns the status code if the backend refused the block, or an error
	// if it is worth to try again.
	send func(*block) (int, error)

	mu       sync.Mutex
	notEmpty *sync.Cond
	blocks   []*block

	queueBytes  prometheus.Gauge
	queueSeries prometheus.Gauge
	inflight    prometheus.Gauge
}

func newBackendQueue(key string, critical bool, opt pconf.WriterGlobalOpt, send func(*block) (int, error)) *backendQueue {
	q := &backendQueue{
		key:           key,
		critical:      critical,
		maxBytes:      opt.MaxQueueBytes,
		retryCount:    opt.RetryCount,
		retryInterval: time.Duration(opt.RetryInterval) * time.Second,
		send:          send,
		queueBytes:    pstat.GaugeQueueBytes.WithLabelValues(key),
		queueSeries:   pstat.GaugeSampleQueueSize.WithLabelValues(key),
		inflight:      pstat.GaugeSenderInflight.WithLabelValues(key),
	}
	if !critical {
		q.retryCount = min(q.retryCount, nonCriticalRetryCount)
	}
	q.notEmpty = sync.NewCond(&q.mu)
	return q
}

func (q *backendQueue) start(senders int) {
	for i := 0; i < senders; i++ {
		go func() {
			for {
				b := q.pop()
				q.inflight.Inc()
				q.deliver(b)
				q.inflight.Dec()
				q.release(b)
			}
		}()
	}
}

func (q *backendQueue) push(b *block) {
	size := int64(len(b.data))
	if !q.critical && q.bytes.Load()+size > q.maxBytes {
		logger.Warningf("queue of backend %s is full, dropping %d series", q.key, b.series)
		pstat.CounterWriteErrorTotal.WithLabelValues(q.key).Add(float64(b.series))
		q.dropped("queue_full")
		return
	}

	q.bytes.Add(size)
	q.queueBytes.Add(float64(size))
	q.queueSeries.Add(float64(b.series))

	q.mu.Lock()
	q.blocks = append(q.blocks, b)
	q.mu.Unlock()
	q.notEmpty.Signal()
}

func (q *backendQueue) pop() *block {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.blocks) == 0 {
		q.notEmpty.Wait()
	}
	b := q.blocks[0]
	q.blocks[0] = nil
	q.blocks = q.blocks[1:]
	return b
}

func (q *backendQueue) release(b *block) {
	q.bytes.Add(-int64(len(b.data)))
	q.queueBytes.Sub(float64(len(b.data)))
	q.queueSeries.Sub(float64(b.series))
}

func (q *backendQueue) dropped(reason string) {
	pstat.CounterDroppedBlocks.WithLabelValues(q.key, reason).Inc()
}

// deliver sends the block and retries while there is hope. Blocks of critical backends are
// retried with a growing backoff for RetryCount * RetryInterval in total.
func (q *backendQueue) deliver(b *block) {
	start := time.Now()
	defer func() {
		pstat.ForwardDuration.WithLabelValues(q.key).Observe(time.Since(start).Seconds())
	}()
	pstat.CounterWriteTotal.WithLabelValues(q.key).Add(float64(b.series))

	giveUp := time.Duration(q.retryCount) * q.retryInterval
	backoff := minRetryBackoff

	for attempt := 1; ; attempt++ {
		status, err := q.send(b)
		if err == nil && status == 0 {
			return
		}

		pstat.CounterWriteErrorTotal.WithLabelValues(q.key).Add(float64(b.series))
		logger.Warningf("send %d series to %s failed, attempt: %d, status code: %d, error: %v", b.series, q.key, attempt, status, err)

		if err == nil && status != http.StatusTooManyRequests {
			q.dropped("rejected")
			return
		}

		wait := q.retryInterval
		if q.critical {
			wait = backoff
			backoff = min(backoff*2, maxRetryBackoff)
			if time.Since(start)+wait > giveUp {
				q.dropped("retry_exhausted")
				return
			}
		} else if attempt >= q.retryCount {
			q.dropped("retry_exhausted")
			return
		}
		time.Sleep(wait)
	}
}

func (w WriterType) sendBlock(b *block) (int, error) {
	return w.post(b.data)
}

func (w KafkaWriterType) sendBlock(key string, b *block) error {
	return w.Client.Send(&sarama.ProducerMessage{Topic: w.Opts.Topic,
		Key: sarama.StringEncoder(key), Value: sarama.ByteEncoder(b.data)})
}
