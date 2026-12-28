package writer

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ccfos/nightingale/v6/pushgw/pconf"
	"github.com/ccfos/nightingale/v6/pushgw/pstat"

	"github.com/golang/snappy"
	"github.com/prometheus/prometheus/prompb"
	"github.com/toolkits/pkg/logger"
)

const (
	// Few shards are enough because their lock is only held to copy encoded bytes.
	// With more of them, blocks are flushed by the timer long before they are full.
	maxBlockShards = 8

	// Kafka rejects messages over 1MB by default, and series are sent as uncompressed JSON.
	kafkaMaxBlockSeries = 1000
	kafkaMaxBlockBytes  = 900 * 1000
)

// blockEngine encodes the series of a request right away and joins them into large blocks:
//
//	request -> encodeGroup (relabel, encode) -> shard (join) -> block (compress) -> backendQueue -> senders
//
// Backends that receive the same bytes share an encodeGroup. Every backend has its own
// queue and senders, so a slow one does not hold up the others.
type blockEngine struct {
	groups           []*encodeGroup
	queues           []*backendQueue
	forceUseServerTS bool
	nextShard        atomic.Uint64
}

// block is encoded and compressed data that is ready to be sent. It is shared by the
// backends of a group and must not be modified.
type block struct {
	data   []byte
	series int
}

type encodeGroup struct {
	relabels  []*pconf.RelabelConfig
	json      bool // Kafka gets a JSON array, the others a snappy compressed WriteRequest
	maxSeries int
	maxBytes  int // before compression
	shards    []*blockShard
	queues    []*backendQueue
}

// blockShard joins the series of several requests until there are enough for a block.
type blockShard struct {
	sync.Mutex
	pending pendingBlock
	since   time.Time
}

type pendingBlock struct {
	buf    *[]byte
	series int
}

var blockBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 256*1024)
		return &b
	},
}

func putBlockBuf(buf *[]byte) {
	if cap(*buf) <= maxPooledBufCap {
		*buf = (*buf)[:0]
		blockBufPool.Put(buf)
	}
}

func newBlockEngine(pushgw pconf.Pushgw, backends map[string]Writer) *blockEngine {
	opt := pushgw.WriterOpt
	e := &blockEngine{forceUseServerTS: pushgw.ForceUseServerTS}

	newGroup := func(relabels []*pconf.RelabelConfig) *encodeGroup {
		g := &encodeGroup{relabels: relabels, maxSeries: opt.QueuePopSize, maxBytes: opt.MaxBlockBytes}
		for i := 0; i < min(opt.QueueNumber, maxBlockShards); i++ {
			g.shards = append(g.shards, &blockShard{})
		}
		e.groups = append(e.groups, g)
		return g
	}

	var plain *encodeGroup // shared by the backends without relabeling
	for key, backend := range backends {
		var g *encodeGroup
		var q *backendQueue

		switch w := backend.(type) {
		case WriterType:
			q = newBackendQueue(key, !w.Opts.AsyncWrite, opt, w.sendBlock)
			if len(w.Opts.WriteRelabels) > 0 {
				g = newGroup(w.Opts.WriteRelabels)
			} else {
				if plain == nil {
					plain = newGroup(nil)
				}
				g = plain
			}
			q.start(w.Opts.Concurrency)
		case KafkaWriterType:
			q = newBackendQueue(key, false, opt, func(b *block) (int, error) { return 0, w.sendBlock(key, b) })
			g = newGroup(w.Opts.WriteRelabels)
			g.json = true
			g.maxSeries = min(g.maxSeries, kafkaMaxBlockSeries)
			g.maxBytes = min(g.maxBytes, kafkaMaxBlockBytes)
			q.start(w.Opts.Concurrency)
		default:
			logger.Errorf("pushgw block engine does not support backend %s of type %T", key, backend)
			continue
		}

		g.queues = append(g.queues, q)
		e.queues = append(e.queues, q)
	}

	go e.flushLoop(time.Duration(opt.FlushIntervalMs) * time.Millisecond)
	return e
}

var errQueueFull = errors.New("write queue full")

// overLimit returns an error if the queue of a critical backend is full. The error does not
// name the backend, because it is sent to the client and the URL may contain credentials.
func (e *blockEngine) overLimit() error {
	for _, q := range e.queues {
		if size := q.bytes.Load(); q.critical && size >= q.maxBytes {
			pstat.CounterPushQueueOverLimitTotal.Inc()
			logger.Warningf("write queue full, backend: %s, queued bytes over limit: %d", q.key, size)
			return errQueueFull
		}
	}
	return nil
}

func (e *blockEngine) push(series []prompb.TimeSeries) error {
	if len(series) == 0 {
		return nil
	}

	// This is the only check of critical queues. They may go over the limit by the requests
	// that are being handled at the moment, but accepted samples are never dropped.
	if err := e.overLimit(); err != nil {
		return err
	}

	if e.forceUseServerTS {
		forceSampleTS(series)
	}

	shard := e.nextShard.Add(1)
	for _, g := range e.groups {
		g.push(series, shard)
	}
	return nil
}

func (e *blockEngine) flushLoop(interval time.Duration) {
	ticker := time.NewTicker(max(interval/4, 10*time.Millisecond))
	defer ticker.Stop()
	for range ticker.C {
		for _, g := range e.groups {
			for _, s := range g.shards {
				g.seal(s.takeOlderThan(interval))
			}
		}
	}
}

func (g *encodeGroup) push(series []prompb.TimeSeries, shard uint64) {
	buf := blockBufPool.Get().(*[]byte)
	defer func() { putBlockBuf(buf) }()

	encode := appendSeriesProto
	if g.json {
		encode = appendSeriesJSON
	}

	count := 0
	var ts prompb.TimeSeries // escapes through encode, so declare it once
	for i := range series {
		ts = series[i]
		ts.Labels = Process(ts.Labels, g.relabels...)
		if len(ts.Labels) == 0 {
			continue
		}

		var err error
		if *buf, err = encode(*buf, &ts); err != nil {
			logger.Warningf("encode series got error: %v, series: %s", err, ts.String())
			continue
		}
		count++

		if count >= g.maxSeries || len(*buf) >= g.maxBytes {
			g.seal(pendingBlock{buf: buf, series: count})
			buf = blockBufPool.Get().(*[]byte)
			count = 0
		}
	}

	if count == 0 {
		return
	}

	before, after := g.shards[shard%uint64(len(g.shards))].add(*buf, count, g.maxSeries, g.maxBytes)
	g.seal(before)
	g.seal(after)
}

// add appends encoded series to the pending block. It returns the blocks that are complete:
// the one that has no room for the new data, and the one that is full after adding it.
func (s *blockShard) add(data []byte, series, maxSeries, maxBytes int) (before, after pendingBlock) {
	s.Lock()
	defer s.Unlock()

	if s.pending.series > 0 && (s.pending.series+series > maxSeries || len(*s.pending.buf)+len(data) > maxBytes) {
		before = s.take()
	}

	if s.pending.series == 0 {
		s.pending.buf = blockBufPool.Get().(*[]byte)
		s.since = time.Now()
	}
	*s.pending.buf = append(*s.pending.buf, data...)
	s.pending.series += series

	if s.pending.series >= maxSeries || len(*s.pending.buf) >= maxBytes {
		after = s.take()
	}
	return before, after
}

func (s *blockShard) take() pendingBlock {
	p := s.pending
	s.pending = pendingBlock{}
	return p
}

func (s *blockShard) takeOlderThan(age time.Duration) pendingBlock {
	s.Lock()
	defer s.Unlock()
	if s.pending.series == 0 || time.Since(s.since) < age {
		return pendingBlock{}
	}
	return s.take()
}

// seal turns the pending block into its final form and queues it for the backends of the group.
func (g *encodeGroup) seal(p pendingBlock) {
	if p.series == 0 {
		return
	}
	defer putBlockBuf(p.buf)

	b := &block{series: p.series}
	if g.json {
		b.data = make([]byte, 0, len(*p.buf)+1)
		b.data = append(b.data, *p.buf...)
		b.data[0] = '[' // replaces the comma before the first element
		b.data = append(b.data, ']')
	} else {
		if snappy.MaxEncodedLen(len(*p.buf)) < 0 {
			logger.Errorf("block of %d series is too large to compress: %d bytes", p.series, len(*p.buf))
			return
		}
		// Compress into a shared buffer first: snappy needs room for the worst case, and the
		// block would keep all of it in memory while it is queued.
		scratch := snappyEncBufPool.Get().(*[]byte)
		encoded := snappy.Encode((*scratch)[:cap(*scratch)], *p.buf)
		b.data = append(make([]byte, 0, len(encoded)), encoded...)
		if cap(encoded) > cap(*scratch) {
			*scratch = encoded
		}
		if cap(*scratch) <= maxPooledBufCap {
			snappyEncBufPool.Put(scratch)
		}
	}

	pstat.BlockSamples.Observe(float64(b.series))
	for _, q := range g.queues {
		q.push(b)
	}
}
