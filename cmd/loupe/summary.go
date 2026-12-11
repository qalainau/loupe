package main

import (
	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/summary"
	"github.com/qalainau/loupe/internal/watch"
)

// checkSummary renders the default stdout of `loupe check` (see internal/summary).
func checkSummary(rep *audit.Report, version string) string { return summary.Check(rep, version) }

// sweepSummary renders the default stdout of a multi-target `loupe check`.
func sweepSummary(s *watch.SweepReport) string { return summary.Sweep(s) }
