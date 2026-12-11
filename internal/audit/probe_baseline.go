package audit

import (
	"fmt"
	"regexp"
	"strings"
)

// The edit probe's FAIL and WARN lines are counted in the looks baseline file, under keys of their own:
//
//	probe|<path>|<check>|<kind of target: cell, item, surface or page>|<the fixed part of the message>
//
// The fixed part is the message with what is quoted and every digit taken out, because the value of a cell, the name of an
// item and the numbers change from run to run. A finding the baseline covers is "known" and does not fail the shot.

var (
	probeQuoted = regexp.MustCompile(`"[^"]*"`)
	probeDigits = regexp.MustCompile(`\d+`)
)

// probeKind is the kind of thing a check's target names.
func probeKind(target string) string {
	switch {
	case strings.HasPrefix(target, "cell"):
		return "cell"
	case strings.HasPrefix(target, "item"):
		return "item"
	case strings.HasPrefix(target, "surface"):
		return "surface"
	}
	return "page"
}

// probeTemplate is the fixed part of a finding's message.
func probeTemplate(check, detail string) string {
	if check == "script exception" {
		// What the exception says is the page's own text; the check and the phase it happened in are the finding.
		detail, _, _ = strings.Cut(detail, ":")
	}
	d := probeQuoted.ReplaceAllString(detail, `""`)
	d = probeDigits.ReplaceAllString(d, "")
	d = strings.Join(strings.Fields(d), " ")
	return strings.ReplaceAll(d, "|", "/")
}

func probeKey(page string, c ProbeCheck) string {
	return fmt.Sprintf("probe|%s|%s|%s|%s", page, c.Check, probeKind(c.Target), probeTemplate(c.Check, c.Detail))
}

// probeBaselinePath is the baseline file the probe shares with looks.
func probeBaselinePath(opts Options) string {
	switch {
	case opts.looks != nil:
		return opts.looks.baselinePath
	case opts.Looks != nil && opts.Looks.Baseline != "":
		return opts.Looks.Baseline
	}
	return looksDefaultBaseline
}

func isProbeKey(key string) (page string, ok bool) {
	parts := strings.SplitN(key, "|", 5)
	if len(parts) < 5 || parts[0] != "probe" {
		return "", false
	}
	return parts[1], true
}

// finalizeProbe gives every FAIL and WARN of the probe its key, marks the ones the baseline covers as known, turns the rest
// into the shot's issues and status, and (with --update-looks-baseline) rewrites the probe's part of the baseline. It
// returns run-level notes.
func finalizeProbe(opts Options, shots []ShotResult) ([]string, error) {
	pages := map[string]bool{}
	counts := map[string]int{}
	for i := range shots {
		s := &shots[i]
		if s.Probe == nil {
			continue
		}
		page := looksPage(s.Spec.URL)
		pages[page] = true
		for j := range s.Probe.Checks {
			c := &s.Probe.Checks[j]
			if c.Status != "FAIL" && c.Status != "WARN" {
				continue
			}
			c.Key = probeKey(page, *c)
			counts[c.Key]++
		}
	}
	if len(pages) == 0 {
		return nil, nil
	}
	path := probeBaselinePath(opts)
	baseline, err := loadLooksBaseline(path)
	if err != nil {
		return nil, err
	}
	var notes []string
	remaining := map[string]int{}
	over := false
	lower := 0
	for key, n := range baseline {
		if page, ok := isProbeKey(key); ok && pages[page] {
			remaining[key] = n
			if counts[key] < n {
				lower++
			}
		}
	}
	for key, n := range counts {
		if n > remaining[key] {
			over = true
		}
	}
	switch {
	case opts.UpdateLooksBaseline:
		out := map[string]int{}
		for key, n := range baseline {
			if page, ok := isProbeKey(key); ok && pages[page] {
				continue
			}
			out[key] = n
		}
		for key, n := range counts {
			out[key] = n
		}
		if err := writeLooksBaseline(path, out); err != nil {
			return nil, err
		}
		remaining = counts
		notes = append(notes, fmt.Sprintf("probe: baseline written to %s (%d keys from this run)", path, len(counts)))
	case lower > 0 && !over && !opts.KeepLooksBaseline:
		lowered := map[string]int{}
		for key, n := range baseline {
			lowered[key] = n
		}
		for key := range remaining {
			if counts[key] == 0 {
				delete(lowered, key)
			} else if counts[key] < baseline[key] {
				lowered[key] = counts[key]
			}
		}
		if err := writeLooksBaseline(path, lowered); err != nil {
			return nil, err
		}
		notes = append(notes, fmt.Sprintf("probe: lowered %d baseline entries in %s to what this run found", lower, path))
	case lower > 0:
		notes = append(notes, fmt.Sprintf("probe: %d baseline entries are higher than what was found (run --update-looks-baseline to lower them)", lower))
	}
	for i := range shots {
		s := &shots[i]
		if s.Probe == nil {
			continue
		}
		for j := range s.Probe.Checks {
			c := &s.Probe.Checks[j]
			if c.Key == "" {
				continue
			}
			if remaining[c.Key] > 0 {
				remaining[c.Key]--
				c.Known = true
				continue
			}
			s.Issues = append(s.Issues, fmt.Sprintf("probe %s: %s", c.Check, c.Detail))
			if c.Status == "FAIL" || s.Status == "PASS" {
				s.Status = c.Status
			}
		}
	}
	return notes, nil
}
