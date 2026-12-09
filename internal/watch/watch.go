package watch

import (
	"context"
	"fmt"
	"time"
)

// Options configures a periodic `loupe watch` loop.
type Options struct {
	Targets     []Target
	Interval    time.Duration
	Concurrency int
	Notify      NotifyConfig
	MaxCycles   int // 0 = run until context cancelled
	RunFn       RunnerFunc
	OnCycle     func(cycle int, sweep *SweepReport)
	OnAlertErr  func(err error)
}

// Run executes an immediate sweep followed by periodic sweeps until ctx is done or MaxCycles is reached.
func Run(ctx context.Context, opts Options) error {
	if len(opts.Targets) == 0 {
		return fmt.Errorf("no targets configured for watch")
	}
	if opts.Interval <= 0 {
		opts.Interval = 5 * time.Minute
	}

	var webhookState, desktopState incidents
	cycle := 0
	execOne := func() {
		cycle++
		sweep := RunSweep(ctx, opts.Targets, opts.Concurrency, opts.RunFn)
		if opts.OnCycle != nil {
			opts.OnCycle(cycle, sweep)
		}
		if ctx.Err() != nil {
			return
		}
		if opts.Notify.Webhook != "" {
			alert, next := webhookState.changes(sweep, opts.Notify.NotifyOn)
			if len(alert.Targets) > 0 {
				if err := SendWebhook(ctx, opts.Notify.Webhook, alert); err == nil {
					webhookState = next
				} else if opts.OnAlertErr != nil {
					opts.OnAlertErr(err)
				}
			}
		}
		if opts.Notify.NotifyOS {
			alert, next := desktopState.changes(sweep, opts.Notify.NotifyOn)
			if len(alert.Targets) > 0 {
				SendOSNotification("Loupe Watch", FormatAlertText(alert))
			}
			desktopState = next
		}
	}

	execOne()
	if opts.MaxCycles > 0 && cycle >= opts.MaxCycles {
		return nil
	}

	ticker := time.NewTicker(opts.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			execOne()
			if opts.MaxCycles > 0 && cycle >= opts.MaxCycles {
				return nil
			}
		}
	}
}
