package watch

import (
	"context"
	"sync"
	"time"

	"github.com/qalainau/loupe/internal/audit"
)

// Target is one server/site to check in a multi-target sweep.
type Target struct {
	Name    string
	Options audit.Options
}

// TargetResult holds the outcome for a single target in a sweep.
type TargetResult struct {
	Event string `json:"event,omitempty"`
	Name       string        `json:"name"`
	URL        string        `json:"url"`
	Status     string        `json:"status"` // PASS, WARN, FAIL, ERROR
	DurationMs int64         `json:"duration_ms"`
	Error      string        `json:"error,omitempty"`
	Report     *audit.Report `json:"report,omitempty"`
}

// SweepSummary aggregates status counts across all targets.
type SweepSummary struct {
	TotalTargets int `json:"total_targets"`
	Pass         int `json:"pass"`
	Warn         int `json:"warn"`
	Fail         int `json:"fail"`
	Error        int `json:"error"`
}

// SweepReport is the JSON output of a multi-target check or watch cycle.
type SweepReport struct {
	StartedAt       string         `json:"started_at"`
	TotalDurationMs int64          `json:"total_duration_ms"`
	Summary         SweepSummary   `json:"summary"`
	Targets         []TargetResult `json:"targets"`
}

// RunnerFunc executes a single audit run (overridable in tests).
type RunnerFunc func(ctx context.Context, opts audit.Options) (*audit.Report, error)

// RunSweep executes checks across all targets concurrently (bounded by concurrency).
func RunSweep(ctx context.Context, targets []Target, concurrency int, runFn RunnerFunc) *SweepReport {
	if concurrency <= 0 {
		concurrency = 4
	}
	if runFn == nil {
		runFn = audit.Run
	}

	started := time.Now()
	results := make([]TargetResult, len(targets))
	sem := make(chan struct{}, concurrency)

	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func(idx int, tgt Target) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx] = TargetResult{
					Name:   tgt.Name,
					URL:    tgt.Options.BaseURL,
					Status: "ERROR",
					Error:  ctx.Err().Error(),
				}
				return
			}

			tStart := time.Now()
			rep, err := runFn(ctx, tgt.Options)
			res := TargetResult{
				Name:       tgt.Name,
				URL:        tgt.Options.BaseURL,
				DurationMs: time.Since(tStart).Milliseconds(),
			}
			if err != nil {
				res.Status = "ERROR"
				res.Error = err.Error()
			} else {
				res.Report = rep
				switch {
				case rep.Summary.Fail > 0 || rep.Incomplete != "":
					res.Status = "FAIL"
				case rep.Summary.Warn > 0:
					res.Status = "WARN"
				default:
					res.Status = "PASS"
				}
			}
			results[idx] = res
		}(i, t)
	}
	wg.Wait()

	sum := SweepSummary{TotalTargets: len(results)}
	for _, r := range results {
		switch r.Status {
		case "PASS":
			sum.Pass++
		case "WARN":
			sum.Warn++
		case "FAIL":
			sum.Fail++
		default:
			sum.Error++
		}
	}

	return &SweepReport{
		StartedAt:       started.Format(time.RFC3339),
		TotalDurationMs: time.Since(started).Milliseconds(),
		Summary:         sum,
		Targets:         results,
	}
}
