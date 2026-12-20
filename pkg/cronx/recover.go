// Package cronx holds helpers shared by the robfig/cron schedulers.
package cronx

import (
	"runtime/debug"

	"github.com/robfig/cron/v3"
	"github.com/toolkits/pkg/logger"
)

// Recover returns a cron.JobWrapper that logs a panic in a job, with name and
// the stack, instead of letting it crash the process.
//
// robfig/cron v3 runs every tick in a goroutine of its own and does not recover
// by default, so a recover in the code that built or started the scheduler
// never sees a panic raised by a job.
//
// Put Recover last in cron.WithChain, inside cron.SkipIfStillRunning: in v3.0.1
// SkipIfStillRunning only hands its slot back when the job returns, so a panic
// recovered outside it leaves every later run skipped.
func Recover(name string) cron.JobWrapper {
	return func(j cron.Job) cron.Job {
		return cron.FuncJob(func() {
			defer func() {
				if r := recover(); r != nil {
					logger.Errorf("%s panic: %v\n%s", name, r, debug.Stack())
				}
			}()
			j.Run()
		})
	}
}
