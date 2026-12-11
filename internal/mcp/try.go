package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/manifest"
)

const maxTryLines = 10

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// TryArgs are the arguments of loupe_try.
type TryArgs struct {
	Config string          `json:"config"`
	URL    string          `json:"url"`
	Route  string          `json:"route"`
	Steps  json.RawMessage `json:"steps"`
	Name   string          `json:"name"`
}

func (a TryArgs) scenarioName() string {
	name := unsafeName.ReplaceAllString(strings.TrimSpace(a.Name), "-")
	name = strings.Trim(name, "-")
	if name == "" {
		name = "try"
	}
	return name
}

func checkRoute(route string) error {
	if strings.TrimSpace(route) == "" {
		return fmt.Errorf("route is required (for example /shop/products/create)")
	}
	if !strings.HasPrefix(route, "/") && !strings.HasPrefix(route, "http://") && !strings.HasPrefix(route, "https://") {
		return fmt.Errorf("route %q must start with / (a path of the app)", route)
	}
	return nil
}

// validateScenario parses the steps and returns the problems as one line each.
func validateScenario(route string, raw json.RawMessage) ([]manifest.Step, error) {
	if err := checkRoute(route); err != nil {
		return nil, err
	}
	steps, problems := parseSteps(raw)
	if len(problems) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(problems, "\n"))
	}
	return steps, nil
}

// TryText runs one scenario without saving it and describes the result in a few lines.
func TryText(ctx context.Context, a TryArgs) (string, error) {
	steps, err := validateScenario(a.Route, a.Steps)
	if err != nil {
		return "", err
	}
	t, err := loadTarget(a.Config, a.URL)
	if err != nil {
		return "", err
	}
	return runScenario(ctx, t, a.Route, a.scenarioName(), steps)
}

// runScenario runs the steps on route in a quiet one-shot check (no variants, no looks, no automatic input checks).
func runScenario(ctx context.Context, t *target, route, name string, steps []manifest.Step) (string, error) {
	dir, err := os.MkdirTemp("", "loupe-try-")
	if err != nil {
		return "", err
	}
	opts := t.opts
	off := false
	opts.RouteSpecs = []manifest.Route{{Name: name, Path: route, Steps: steps}}
	opts.Routes = nil
	opts.AutoInputs, opts.Probe, opts.ProbeCommit = false, false, false
	opts.Dark, opts.Mobile, opts.RTL = false, false, false
	opts.Viewports, opts.Looks, opts.LooksOverride = nil, nil, &off
	opts.Personas, opts.Peers, opts.Persona, opts.Skip = nil, nil, "", nil
	opts.Affected, opts.All, opts.Resource = false, false, ""
	opts.Concurrency, opts.OutDir = 1, dir
	opts.StrictTargets = true
	rep, err := audit.Run(ctx, opts)
	if err != nil {
		return "", err
	}
	return describeTry(rep, name), nil
}

func describeTry(rep *audit.Report, name string) string {
	if len(rep.Shots) == 0 {
		if len(rep.SkippedRoutes) > 0 {
			return "SKIPPED: " + rep.SkippedRoutes[0].Reason
		}
		return "FAIL: the run produced no shot" + incomplete(rep)
	}
	shot := rep.Shots[0]
	var b strings.Builder
	shotPath := shot.ImagePath
	failed := false
	for i, st := range shot.Steps {
		if st.OK || st.Action == "cleanup" && st.Error == "" {
			continue
		}
		failed = true
		reason := st.Error
		verb := "FAIL"
		if st.Skipped != "" {
			verb, reason = "SKIPPED", st.Skipped
		}
		fmt.Fprintf(&b, "%s at step %d (%s%s): %s\n", verb, i+1, st.Action, targetSuffix(st.Target), oneLine(reason))
		if st.SnapPath != "" {
			shotPath = st.SnapPath
		}
		break
	}
	if !failed {
		fmt.Fprintf(&b, "PASS (%d steps)\n", countSteps(shot))
	}
	if shotPath != "" {
		b.WriteString("screenshot: " + shotPath + "\n")
	}
	lines := 0
	emit := func(kind string, list []string) {
		for _, v := range list {
			if lines == maxTryLines {
				return
			}
			fmt.Fprintf(&b, "%s: %s\n", kind, truncate(oneLine(v), 200))
			lines++
		}
	}
	emit("exception", shot.PageExceptions)
	emit("console", shot.ConsoleErrors)
	emit("http", shot.HTTPFailures)
	if !failed && shot.Status == "FAIL" {
		emit("page", shot.Issues)
	}
	b.WriteString(incomplete(rep))
	return strings.TrimRight(b.String(), "\n")
}

func countSteps(shot audit.ShotResult) int {
	n := 0
	for _, st := range shot.Steps {
		if st.Action != "cleanup" {
			n++
		}
	}
	return n
}

func targetSuffix(target string) string {
	if target == "" {
		return ""
	}
	return " " + target
}

func incomplete(rep *audit.Report) string {
	if rep.Incomplete != "" {
		return "incomplete: " + oneLine(rep.Incomplete) + "\n"
	}
	return ""
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
