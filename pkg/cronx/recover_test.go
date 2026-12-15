package cronx

import (
	"testing"
	"time"

	"github.com/robfig/cron/v3"
)

func TestRecoverKeepsSchedulerRunning(t *testing.T) {
	ran := make(chan struct{}, 10)
	c := cron.New(cron.WithSeconds(), cron.WithChain(cron.SkipIfStillRunning(cron.DiscardLogger), Recover("test_job")))
	if _, err := c.AddFunc("@every 1s", func() {
		ran <- struct{}{}
		panic("boom")
	}); err != nil {
		t.Fatal(err)
	}
	c.Start()
	defer c.Stop()

	// Without Recover the first panic would kill the test binary. The second run
	// shows SkipIfStillRunning got its slot back, which it does not when Recover
	// is put before it in the chain.
	for i := 0; i < 2; i++ {
		select {
		case <-ran:
		case <-time.After(5 * time.Second):
			t.Fatalf("job ran %d times, want 2", i)
		}
	}
}
