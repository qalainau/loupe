package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/watch"
)

func shot(name, status string, issues ...string) audit.ShotResult {
	return audit.ShotResult{Spec: audit.ShotSpec{Name: name}, Status: status, Issues: issues}
}

func TestCheckSummary(t *testing.T) {
	long := strings.Repeat("あ", 200)
	many := make([]audit.ShotResult, 0, 35)
	for i := 0; i < 35; i++ {
		many = append(many, shot(fmt.Sprintf("s%02d", i), "WARN", "x"))
	}
	looksShot := audit.ShotResult{Spec: audit.ShotSpec{Name: "lk"}, Status: "WARN", Looks: []audit.LooksFinding{{Check: "clipped", Kind: "text", Detail: "cut off"}}}
	errShot := audit.ShotResult{Spec: audit.ShotSpec{Name: "ce"}, Status: "FAIL", ConsoleErrors: []string{"boom"}}
	bare := audit.ShotResult{Spec: audit.ShotSpec{Name: "bare"}, Status: "SKIPPED"}

	base := func(shots []audit.ShotResult, s audit.Summary) *audit.Report {
		return &audit.Report{BaseURL: "http://x", TotalDurationMs: 1800, OutDir: "/o", Shots: shots, Summary: s}
	}
	tests := []struct {
		name     string
		rep      *audit.Report
		contains []string
		absent   []string
		exact    string
	}{
		{name: "pass only", rep: base([]audit.ShotResult{shot("a", "PASS")}, audit.Summary{Total: 1, Pass: 1}),
			exact: "loupe 1.0  http://x  1 shots in 1.8s\nPASS 1  WARN 0  FAIL 0\nreport: /o/report.json\n"},
		{name: "order fail warn skipped with more", rep: base([]audit.ShotResult{shot("w", "WARN", "a\nb", "c"), bare, shot("f", "FAIL", "bad")}, audit.Summary{Total: 3, Warn: 1, Fail: 1, Skipped: 1}),
			exact: "loupe 1.0  http://x  3 shots in 1.8s\nPASS 0  WARN 1  FAIL 1  SKIPPED 1\nFAIL  f  bad\nWARN  w  a b  (+1 more)\nSKIPPED bare\nreport: /o/report.json\n"},
		{name: "truncate", rep: base([]audit.ShotResult{shot("w", "WARN", long)}, audit.Summary{Total: 1, Warn: 1}),
			contains: []string{"WARN  w  " + strings.Repeat("あ", 160) + "…\n"}},
		{name: "fallbacks", rep: base([]audit.ShotResult{looksShot, errShot}, audit.Summary{Total: 2}),
			contains: []string{"FAIL  ce  boom\n", "WARN  lk  clipped text: cut off\n"}},
		{name: "cap 30", rep: base(many, audit.Summary{Total: 35, Warn: 35}),
			contains: []string{"... and 5 more shots with findings (see report.json)\n"}, absent: []string{"s30"}},
		{name: "looks sorted zero hidden", rep: base(nil, audit.Summary{Looks: map[string]audit.LooksTotal{"cjk-space": {Total: 1}, "clipped": {Total: 4, New: 2}, "zz": {}}}),
			contains: []string{"looks: cjk-space 1 (0 new), clipped 4 (2 new)\n", "--update-looks-baseline"}, absent: []string{"zz"}},
		{name: "looks all zero", rep: base(nil, audit.Summary{Looks: map[string]audit.LooksTotal{"clipped": {}}}), absent: []string{"looks:"}},
		{name: "probe counts", rep: base([]audit.ShotResult{
			{Spec: audit.ShotSpec{Name: "p"}, Status: "FAIL", Issues: []string{`probe drag cancel: Esc during a drag did not restore "Call": data-start 9 -> 10`},
				Probe: &audit.ProbeReport{Surfaces: 2, Cells: 12, Items: 6, Checks: []audit.ProbeCheck{{Status: "PASS"}, {Status: "FAIL"}, {Status: "SKIP"}}}},
			{Spec: audit.ShotSpec{Name: "q"}, Status: "PASS", Probe: &audit.ProbeReport{Checks: []audit.ProbeCheck{}}},
		}, audit.Summary{Total: 2, Pass: 1, Fail: 1}),
			contains: []string{"FAIL  p  probe drag cancel: Esc during a drag did not restore \"Call\": data-start 9 -> 10\n", "probe: 2 surfaces, 12 cells, 6 items, 3 checks (1 failed, 1 skipped)\n"}},
		{name: "probe known", rep: base([]audit.ShotResult{
			{Spec: audit.ShotSpec{Name: "p"}, Status: "PASS",
				Probe: &audit.ProbeReport{Surfaces: 1, Cells: 2, Items: 3, Checks: []audit.ProbeCheck{{Status: "FAIL", Known: true}, {Status: "WARN", Known: true}, {Status: "FAIL", Known: true}, {Status: "PASS"}}}},
		}, audit.Summary{Total: 1, Pass: 1}),
			contains: []string{"probe: 1 surfaces, 2 cells, 3 items, 4 checks (0 failed, 3 known, 0 skipped)\n"}, absent: []string{"--update-looks-baseline"}},
		{name: "probe new findings hint", rep: base([]audit.ShotResult{
			{Spec: audit.ShotSpec{Name: "p"}, Status: "FAIL", Probe: &audit.ProbeReport{Surfaces: 1, Checks: []audit.ProbeCheck{{Status: "FAIL"}, {Status: "FAIL", Known: true}}}},
		}, audit.Summary{Total: 1, Fail: 1}),
			contains: []string{"(1 failed, 1 known, 0 skipped)\n", "to accept the new ones as known, rerun with --update-looks-baseline"}},
		{name: "probe found nothing", rep: base([]audit.ShotResult{
			{Spec: audit.ShotSpec{Name: "a"}, Status: "PASS", Probe: &audit.ProbeReport{Checks: []audit.ProbeCheck{}}},
			{Spec: audit.ShotSpec{Name: "b"}, Status: "PASS", Probe: &audit.ProbeReport{Checks: []audit.ProbeCheck{}}},
			shot("c", "PASS"),
		}, audit.Summary{Total: 3, Pass: 3}), contains: []string{"probe: no editable surface found on 2 pages\n"}},
		{name: "probe not run", rep: base([]audit.ShotResult{shot("a", "PASS")}, audit.Summary{Total: 1, Pass: 1}), absent: []string{"probe:"}},
		{name: "incomplete sheet", rep: func() *audit.Report {
			r := base(nil, audit.Summary{})
			r.Incomplete = "timeout\nreached"
			r.ContactSheet = "/o/contact-sheet.png"
			return r
		}(), contains: []string{"FAIL 0\nincomplete: timeout reached\n", "sheet:  /o/contact-sheet.png\nreport:"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := checkSummary(tc.rep, "1.0")
			if tc.exact != "" && got != tc.exact {
				t.Fatalf("got:\n%q\nwant:\n%q", got, tc.exact)
			}
			for _, c := range tc.contains {
				if !strings.Contains(got, c) {
					t.Errorf("missing %q in:\n%s", c, got)
				}
			}
			for _, c := range tc.absent {
				if strings.Contains(got, c) {
					t.Errorf("unexpected %q in:\n%s", c, got)
				}
			}
		})
	}
}

func TestSweepSummary(t *testing.T) {
	s := &watch.SweepReport{
		TotalDurationMs: 2500,
		Summary:         watch.SweepSummary{TotalTargets: 4, Pass: 1, Warn: 1, Fail: 1, Error: 1},
		Targets: []watch.TargetResult{
			{Name: "a", Status: "PASS", Report: &audit.Report{Summary: audit.Summary{Pass: 3}}},
			{Name: "b", Status: "WARN", Report: &audit.Report{Summary: audit.Summary{Pass: 2, Warn: 1}}},
			{Name: "c", Status: "ERROR", Error: "chrome\nfailed"},
			{Name: "d", Status: "FAIL", Report: &audit.Report{Summary: audit.Summary{Pass: 1, Fail: 2}}},
		},
	}
	want := "loupe sweep  4 targets in 2.5s\nPASS 1  WARN 1  FAIL 1  ERROR 1\n" +
		"FAIL  d  pass 1 warn 0 fail 2\nERROR c  chrome failed\nWARN  b  pass 2 warn 1 fail 0\nPASS  a  pass 3 warn 0 fail 0\n"
	if got := sweepSummary(s); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}
