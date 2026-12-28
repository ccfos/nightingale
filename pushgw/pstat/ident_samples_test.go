package pstat

import (
	"strings"
	"sync"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
)

func newTestIdentCounter() *IdentSampleCounter {
	return NewIdentSampleCounter(prometheus.CounterOpts{Name: "samples", Help: "h"}, "host_ident")
}

func push(c *IdentSampleCounter, ident string, n int) {
	for i := 0; i < n; i++ {
		c.Inc(ident)
	}
}

func TestIdentSampleCounter_ExposesOnlyIdentsOverThreshold(t *testing.T) {
	c := newTestIdentCounter()
	push(c, "busy", 11)
	push(c, "edge", 10)
	require.Zero(t, testutil.CollectAndCount(c), "nothing is exposed before the first minute ends")

	c.roll(10)
	push(c, "busy", 1)
	require.NoError(t, testutil.CollectAndCompare(c, strings.NewReader(`
# HELP samples h
# TYPE samples counter
samples{host_ident="busy"} 12
`)))

	// The threshold applies to each minute, not to the total. Once over it, the full count is exposed.
	push(c, "edge", 10)
	c.roll(10)
	require.Equal(t, 1, testutil.CollectAndCount(c))
	push(c, "edge", 11)
	c.roll(10)
	require.NoError(t, testutil.CollectAndCompare(c, strings.NewReader(`
# HELP samples h
# TYPE samples counter
samples{host_ident="busy"} 12
samples{host_ident="edge"} 31
`)))
}

func TestIdentSampleCounter_HidesQuietIdentsAndDropsIdleOnes(t *testing.T) {
	c := newTestIdentCounter()
	push(c, "quiet", 11)
	push(c, "gone", 11)
	c.roll(10)

	for i := 1; i < identKeepMinutes; i++ {
		push(c, "quiet", 1)
		c.roll(10)
		require.Equal(t, 2, testutil.CollectAndCount(c), "minute %d", i)
	}

	push(c, "quiet", 1)
	c.roll(10)
	require.Zero(t, testutil.CollectAndCount(c))
	require.Contains(t, c.idents, "quiet", "still pushing, so its count is kept")
	require.NotContains(t, c.idents, "gone")
}

func TestIdentSampleCounter_InvalidUTF8DoesNotBreakScrape(t *testing.T) {
	c := newTestIdentCounter()
	push(c, "ok", 2)
	push(c, "bad\xff", 2)
	c.roll(1)

	reg := prometheus.NewPedanticRegistry()
	reg.MustRegister(c)
	families, err := reg.Gather()
	require.NoError(t, err)
	require.Len(t, families, 1)
	require.Len(t, families[0].Metric, 1)
}

func TestIdentSampleCounter_ConcurrentPushRollAndScrape(t *testing.T) {
	c := newTestIdentCounter()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			push(c, "a", 1000)
			push(c, "b", 1000)
		}()
	}
	for i := 0; i < 5; i++ {
		c.roll(0)
		testutil.CollectAndCount(c)
	}
	wg.Wait()

	require.Equal(t, uint64(8000), c.idents["a"].total.Load())
	require.Equal(t, uint64(8000), c.idents["b"].total.Load())
}
