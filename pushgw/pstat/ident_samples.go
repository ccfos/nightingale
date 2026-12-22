package pstat

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// identKeepMinutes is how long an ident stays exposed after its last minute over the threshold,
// and how long an ident that stopped pushing stays in memory.
const identKeepMinutes = 10

// IdentSampleCounter counts the samples of every ident, but only exposes the idents that push more
// than a threshold per minute: one series per ident is too many in large deployments.
// The exposed value is the full count since the ident was first seen, so rate() works as usual.
type IdentSampleCounter struct {
	desc *prometheus.Desc

	mu     sync.RWMutex
	idents map[string]*identSamples
}

type identSamples struct {
	total      atomic.Uint64
	exposeLeft atomic.Int32 // minutes left to expose, 0 means hidden

	// only used by roll
	lastTotal   uint64
	idleMinutes int
}

func NewIdentSampleCounter(opts prometheus.CounterOpts, identLabel string) *IdentSampleCounter {
	return &IdentSampleCounter{
		desc:   prometheus.NewDesc(prometheus.BuildFQName(opts.Namespace, opts.Subsystem, opts.Name), opts.Help, []string{identLabel}, opts.ConstLabels),
		idents: make(map[string]*identSamples),
	}
}

func (c *IdentSampleCounter) Inc(ident string) {
	c.Add(ident, 1)
}

// Add counts n samples of ident. The ident is copied when it is first seen, so the caller
// may pass a string that points into a request buffer.
func (c *IdentSampleCounter) Add(ident string, n uint64) {
	c.mu.RLock()
	s, has := c.idents[ident]
	if has {
		s.total.Add(n)
	}
	c.mu.RUnlock()
	if has {
		return
	}

	c.mu.Lock()
	s, has = c.idents[ident]
	if !has {
		s = &identSamples{}
		c.idents[strings.Clone(ident)] = s
	}
	s.total.Add(n)
	c.mu.Unlock()
}

// Run applies the threshold every minute. It never returns.
func (c *IdentSampleCounter) Run(threshold int) {
	for range time.Tick(time.Minute) {
		c.roll(uint64(threshold))
	}
}

func (c *IdentSampleCounter) roll(threshold uint64) {
	var idle []string

	// The read lock is enough to scan, so that samples can still be counted meanwhile.
	c.mu.RLock()
	for ident, s := range c.idents {
		total := s.total.Load()
		count := total - s.lastTotal
		s.lastTotal = total

		if count > threshold {
			s.exposeLeft.Store(identKeepMinutes)
		} else if left := s.exposeLeft.Load(); left > 0 {
			s.exposeLeft.Store(left - 1)
		}

		if count > 0 {
			s.idleMinutes = 0
		} else if s.idleMinutes++; s.idleMinutes >= identKeepMinutes {
			idle = append(idle, ident)
		}
	}
	c.mu.RUnlock()

	if len(idle) == 0 {
		return
	}

	c.mu.Lock()
	for _, ident := range idle {
		// keep the idents that pushed again since the scan
		if s := c.idents[ident]; s.total.Load() == s.lastTotal {
			delete(c.idents, ident)
		}
	}
	c.mu.Unlock()
}

func (c *IdentSampleCounter) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.desc
}

func (c *IdentSampleCounter) Collect(ch chan<- prometheus.Metric) {
	// Sending to ch may block, so it must not happen under the lock.
	var metrics []prometheus.Metric
	c.mu.RLock()
	for ident, s := range c.idents {
		if s.exposeLeft.Load() == 0 {
			continue
		}
		m, err := prometheus.NewConstMetric(c.desc, prometheus.CounterValue, float64(s.total.Load()), ident)
		if err != nil {
			// The ident is not valid UTF-8. Reporting the error would fail the whole scrape.
			continue
		}
		metrics = append(metrics, m)
	}
	c.mu.RUnlock()

	for _, m := range metrics {
		ch <- m
	}
}
