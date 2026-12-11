// Package summary renders the short plain-text results of `loupe check` (shared by the CLI and the MCP server).
package summary

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/watch"
)

const (
	maxShotLines = 30
	maxReason    = 160
)

// Check renders the default stdout of `loupe check`: plain text, no colour.
func Check(rep *audit.Report, version string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "loupe %s  %s  %d shots in %s\n", version, rep.BaseURL, rep.Summary.Total, formatDuration(rep.TotalDurationMs))
	fmt.Fprintf(&b, "PASS %d  WARN %d  FAIL %d", rep.Summary.Pass, rep.Summary.Warn, rep.Summary.Fail)
	if rep.Summary.Skipped > 0 {
		fmt.Fprintf(&b, "  SKIPPED %d", rep.Summary.Skipped)
	}
	b.WriteString("\n")
	if rep.Incomplete != "" {
		fmt.Fprintf(&b, "incomplete: %s\n", oneLine(rep.Incomplete))
	}

	var lines []string
	for _, status := range []string{"FAIL", "WARN", "SKIPPED"} {
		for i := range rep.Shots {
			if rep.Shots[i].Status == status {
				lines = append(lines, shotLine(&rep.Shots[i]))
			}
		}
	}
	for i, l := range lines {
		if i == maxShotLines {
			fmt.Fprintf(&b, "... and %d more shots with findings (see report.json)\n", len(lines)-maxShotLines)
			break
		}
		b.WriteString(l + "\n")
	}

	if len(rep.Summary.Looks) > 0 {
		names := make([]string, 0, len(rep.Summary.Looks))
		for name, t := range rep.Summary.Looks {
			if t.Total > 0 {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		if len(names) > 0 {
			parts := make([]string, 0, len(names))
			fresh := 0
			for _, name := range names {
				t := rep.Summary.Looks[name]
				fresh += t.New
				parts = append(parts, fmt.Sprintf("%s %d (%d new)", name, t.Total, t.New))
			}
			b.WriteString("looks: " + strings.Join(parts, ", ") + "\n")
			if fresh > 0 {
				// An existing app always has findings on its first run; the baseline turns them into a to-do list.
				b.WriteString("       to accept the new ones as known, rerun with --update-looks-baseline; later runs then fail only on findings above it\n")
			}
		}
	}
	if line := probeSummary(rep); line != "" {
		b.WriteString(line + "\n")
	}
	if d := rep.VisualDiff; d != nil {
		maxPct := 0.0
		for _, r := range d.Results {
			if r.DiffPercent > maxPct {
				maxPct = r.DiffPercent
			}
		}
		fmt.Fprintf(&b, "diff:   %d changed of %d shots (max %.2f%%), %d added, %d missing\n", d.Changed, d.Changed+d.Unchanged, maxPct, len(d.Added), len(d.Missing))
	}
	if rep.ContactSheet != "" {
		b.WriteString("sheet:  " + rep.ContactSheet + "\n")
	}
	b.WriteString("report: " + filepath.Join(rep.OutDir, "report.json") + "\n")
	return b.String()
}

// probeSummary is the one line about the edit probe ("" when it did not run on any page).
func probeSummary(rep *audit.Report) string {
	pages, surfaces, cells, items, checks, failed, skipped := 0, 0, 0, 0, 0, 0, 0
	for i := range rep.Shots {
		p := rep.Shots[i].Probe
		if p == nil {
			continue
		}
		pages++
		surfaces += p.Surfaces
		cells += p.Cells
		items += p.Items
		checks += len(p.Checks)
		for _, c := range p.Checks {
			switch c.Status {
			case "FAIL":
				failed++
			case "SKIP":
				skipped++
			}
		}
	}
	switch {
	case pages == 0:
		return ""
	case surfaces == 0 && failed == 0:
		return fmt.Sprintf("probe: no editable surface found on %d pages", pages)
	}
	return fmt.Sprintf("probe: %d surfaces, %d cells, %d items, %d checks (%d failed, %d skipped)", surfaces, cells, items, checks, failed, skipped)
}

func shotLine(s *audit.ShotResult) string {
	var reasons []string
	switch {
	case len(s.Issues) > 0:
		reasons = s.Issues
	case len(s.Looks) > 0:
		for _, f := range s.Looks {
			reasons = append(reasons, lookText(f))
		}
	default:
		for _, list := range [][]string{s.ConsoleErrors, s.PageExceptions, s.HTTPFailures} {
			reasons = append(reasons, list...)
		}
	}
	line := fmt.Sprintf("%-5s %s", s.Status, s.Spec.Name)
	if len(reasons) == 0 {
		return line
	}
	line += "  " + truncateRunes(oneLine(reasons[0]), maxReason)
	if len(reasons) > 1 {
		line += fmt.Sprintf("  (+%d more)", len(reasons)-1)
	}
	return line
}

func lookText(f audit.LooksFinding) string {
	text := f.Check
	if f.Kind != "" {
		text += " " + f.Kind
	}
	if f.Detail != "" {
		text += ": " + f.Detail
	} else if f.Sample != "" {
		text += ": " + f.Sample
	}
	return text
}

// Sweep renders the default stdout of a multi-target `loupe check`.
func Sweep(s *watch.SweepReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "loupe sweep  %d targets in %s\n", s.Summary.TotalTargets, formatDuration(s.TotalDurationMs))
	fmt.Fprintf(&b, "PASS %d  WARN %d  FAIL %d  ERROR %d\n", s.Summary.Pass, s.Summary.Warn, s.Summary.Fail, s.Summary.Error)
	for _, status := range []string{"FAIL", "ERROR", "WARN", "PASS"} {
		for _, t := range s.Targets {
			if t.Status != status {
				continue
			}
			line := fmt.Sprintf("%-5s %s", t.Status, t.Name)
			if t.Report != nil {
				line += fmt.Sprintf("  pass %d warn %d fail %d", t.Report.Summary.Pass, t.Report.Summary.Warn, t.Report.Summary.Fail)
			}
			if t.Error != "" {
				line += "  " + truncateRunes(oneLine(t.Error), maxReason)
			}
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}

func formatDuration(ms int64) string {
	return fmt.Sprintf("%.1fs", float64(ms)/1000)
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// Detail lists, for every FAIL and WARN shot, its issues, looks findings, probe findings and runtime errors,
// at most perShot lines each (plain text; "" when there is nothing to list).
func Detail(rep *audit.Report, perShot int) string {
	if perShot <= 0 {
		perShot = 10
	}
	var b strings.Builder
	for i := range rep.Shots {
		s := &rep.Shots[i]
		if s.Status != "FAIL" && s.Status != "WARN" {
			continue
		}
		var lines []string
		for _, v := range s.Issues {
			lines = append(lines, "issue: "+v)
		}
		for _, f := range s.Looks {
			lines = append(lines, "looks: "+lookText(f))
		}
		if s.Probe != nil {
			for _, c := range s.Probe.Checks {
				if c.Status == "FAIL" || c.Status == "WARN" {
					lines = append(lines, fmt.Sprintf("probe %s: %s %s", c.Target, c.Check, c.Detail))
				}
			}
		}
		for _, v := range s.ConsoleErrors {
			lines = append(lines, "console: "+v)
		}
		for _, v := range s.PageExceptions {
			lines = append(lines, "exception: "+v)
		}
		for _, v := range s.HTTPFailures {
			lines = append(lines, "http: "+v)
		}
		fmt.Fprintf(&b, "%s %s\n", s.Status, s.Spec.Name)
		for j, l := range lines {
			if j == perShot {
				fmt.Fprintf(&b, "  ... %d more\n", len(lines)-perShot)
				break
			}
			b.WriteString("  " + truncateRunes(oneLine(l), maxReason) + "\n")
		}
	}
	return b.String()
}

// Scenarios counts the scenarios of the run (the shots of loupe.yaml routes that have steps) and, with maxLines > 0,
// lists them one per line ("PASS name", a failing one with its first failed step). line is "" when there are none.
func Scenarios(rep *audit.Report, maxLines int) (line, lines string) {
	var list []*audit.ShotResult
	for i := range rep.Shots {
		if len(rep.Shots[i].Spec.Steps) > 0 {
			list = append(list, &rep.Shots[i])
		}
	}
	if len(list) == 0 {
		return "", ""
	}
	counts := map[string]int{}
	for _, s := range list {
		counts[s.Status]++
	}
	parts := []string{fmt.Sprintf("%d passed", counts["PASS"])}
	if counts["WARN"] > 0 {
		parts = append(parts, fmt.Sprintf("%d warn", counts["WARN"]))
	}
	if counts["FAIL"] > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", counts["FAIL"]))
	}
	if n := counts["SKIPPED"]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d skipped", n))
	}
	line = fmt.Sprintf("scenarios: %d ran (%s)", len(list), strings.Join(parts, ", "))
	if maxLines <= 0 {
		return line, ""
	}
	var b strings.Builder
	for i, s := range list {
		if i == maxLines {
			fmt.Fprintf(&b, "... and %d more\n", len(list)-maxLines)
			break
		}
		l := fmt.Sprintf("%-5s %s", s.Status, s.Spec.Name)
		for j, st := range s.Steps {
			if !st.OK && st.Action != "cleanup" {
				reason := st.Error
				if st.Skipped != "" {
					reason = st.Skipped
				}
				l += fmt.Sprintf("  step %d (%s): %s", j+1, st.Action, truncateRunes(oneLine(reason), maxReason))
				break
			}
		}
		if !strings.Contains(l, "  step ") && s.Status != "PASS" && len(s.Issues) > 0 {
			l += "  " + truncateRunes(oneLine(s.Issues[0]), maxReason)
		}
		b.WriteString(l + "\n")
	}
	return line, b.String()
}
