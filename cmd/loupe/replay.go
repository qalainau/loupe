package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/config"
	"github.com/qalainau/loupe/internal/manifest"
	"gopkg.in/yaml.v3"
)

func replayConfig(path string) (audit.Options, string, error) {
	opts := audit.Options{ReuseBrowser: true, Concurrency: 1, AutoInputs: true, SkipIngest: true}
	path, err := config.Validate(path)
	if err != nil {
		return opts, path, err
	}
	cfg, _, err := config.Load(path)
	if err != nil {
		return opts, path, err
	}
	cfg.ApplyToOptions(&opts, nil)
	if len(cfg.Targets) > 0 || len(opts.RouteSpecs) == 0 || opts.BaseURL == "" {
		return opts, path, errors.New("provide a single-site config with url and named interaction routes")
	}
	seen := map[string]bool{}
	for _, r := range opts.RouteSpecs {
		if r.Name == "" || seen[r.Name] {
			return opts, path, errors.New("replay requires unique route names")
		}
		seen[r.Name] = true
	}
	return opts, path, nil
}

type mutationResult struct {
	AppliedSteps []int  `json:"applied_steps,omitempty"`
	FailedStep   int    `json:"failed_step,omitempty"`
	Fault        string `json:"fault"`
	Scenario     string `json:"scenario"`
	Status       string `json:"status"`
	Evidence     string `json:"evidence,omitempty"`
}

func mutationOutcome(base, shot audit.ShotResult) (string, string) {
	if base.Status == "FAIL" || len(base.Steps) < len(base.Spec.Steps) {
		return "inconclusive", "baseline failed or incomplete"
	}
	for _, s := range base.Steps {
		if !s.OK {
			return "inconclusive", "baseline contains an unverified step"
		}
	}
	applied := false
	for _, s := range shot.Steps {
		applied = applied || s.FaultApplied
		if !s.OK {
			if applied && s.Skipped == "" && (strings.HasPrefix(s.Action, "assert_") || strings.HasPrefix(s.Action, "wait_")) {
				return "detected", s.Action + " " + s.Error
			}
			return "inconclusive", s.Action + " " + s.Error + s.Skipped
		}
	}
	if shot.Status == "FAIL" || len(shot.Steps) != len(base.Steps) {
		return "inconclusive", "capture failed or incomplete"
	}
	if !applied {
		return "not_applied", ""
	}
	return "survived", ""
}
func runMutate(args []string) error {
	fs := flag.NewFlagSet("mutate", flag.ContinueOnError)
	path := fs.String("config", "", "configuration file")
	out := fs.String("out", ".loupe/mutations", "baseline, fault runs and mutations.json")
	selected := fs.String("faults", "clear-on-click,context-click,drop-noop", "comma-separated fault names")
	writes := fs.Bool("allow-writes", false, "allow writes when replaying against a disposable test instance")
	if err := fs.Parse(args); err != nil {
		return err
	}
	opts, _, err := replayConfig(*path)
	if err != nil {
		return err
	}
	faults := strings.Split(*selected, ",")
	for _, v := range faults {
		if !slices.Contains([]string{"clear-on-click", "context-click", "drop-noop"}, v) {
			return fmt.Errorf("unknown fault %q", v)
		}
	}
	opts.ReadOnly = opts.ReadOnly || !*writes
	opts.OutDir = filepath.Join(*out, "baseline")
	base, err := audit.Run(context.Background(), opts)
	if err != nil {
		return err
	}
	baselines := map[string]audit.ShotResult{}
	for _, s := range base.Shots {
		if len(s.Spec.Steps) > 0 {
			baselines[s.Spec.Name] = s
		}
	}
	if len(baselines) == 0 {
		return errors.New("no executable interaction scenarios in the baseline")
	}
	var rows []mutationResult
	for _, fault := range faults {
		opts.Fault = fault
		opts.OutDir = filepath.Join(*out, fault)
		rep, err := audit.Run(context.Background(), opts)
		if err != nil {
			return err
		}
		shots := map[string]audit.ShotResult{}
		for _, s := range rep.Shots {
			shots[s.Spec.Name] = s
		}
		for _, b := range base.Shots {
			if len(b.Spec.Steps) == 0 {
				continue
			}
			status, why := mutationOutcome(b, shots[b.Spec.Name])
			row := mutationResult{Fault: fault, Scenario: b.Spec.Name, Status: status, Evidence: why}
			for i, st := range shots[b.Spec.Name].Steps {
				if st.FaultApplied {
					row.AppliedSteps = append(row.AppliedSteps, i+1)
				}
				if !st.OK && st.Error != "" && row.FailedStep == 0 {
					row.FailedStep = i + 1
				}
			}
			rows = append(rows, row)
		}
	}
	raw, err := json.MarshalIndent(struct {
		BaselineRunID string                 `json:"baseline_run_id"`
		Cases         []mutationResult       `json:"cases"`
		Skipped       []manifest.Unsupported `json:"skipped_routes,omitempty"`
	}{base.RunID, rows, base.SkippedRoutes}, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(*out, "mutations.json"), raw, 0600); err != nil {
		return err
	}
	fmt.Println(string(raw))
	return nil
}

type failure struct {
	shot  string
	index int
	step  audit.StepResult
}

func firstFailure(rep *audit.Report, shotName string) (failure, bool) {
	for _, s := range rep.Shots {
		if shotName != "" && s.Spec.Name != shotName {
			continue
		}
		for i, step := range s.Steps {
			if step.Error != "" && i < len(s.Spec.Steps) && step.Action != "cleanup" {
				return failure{s.Spec.Name, i, step}, true
			}
		}
	}
	return failure{}, false
}
func runMinimize(args []string) error {
	fs := flag.NewFlagSet("minimize", flag.ContinueOnError)
	path := fs.String("config", "", "configuration file")
	name := fs.String("route", "", "name of failing route")
	out := fs.String("out", "minimal.yaml", "new replay YAML file")
	control := fs.String("control-url", "", "known-good instance on which every accepted reproduction must pass")
	limit := fs.Int("max-runs", 80, "total replay budget, including baseline and final verification")
	writes := fs.Bool("allow-writes", false, "allow minimizing routes marked side_effects on a disposable test instance")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *control != "" && *limit < 4 {
		return errors.New("max-runs must be at least 4 with a control")
	}
	if *limit < 2 {
		return errors.New("max-runs must be at least 2")
	}
	opts, source, err := replayConfig(*path)
	if err != nil {
		return err
	}
	var ctrl *url.URL
	if *control != "" {
		ctrl, err = url.Parse(*control)
		if err != nil || ctrl.Host == "" || (ctrl.Scheme != "http" && ctrl.Scheme != "https") || ctrl.User != nil {
			return errors.New("--control-url requires an HTTP(S) application URL")
		}
	}
	ri := slices.IndexFunc(opts.RouteSpecs, func(r manifest.Route) bool { return r.Name == *name })
	if ri < 0 {
		return fmt.Errorf("unknown --route %q", *name)
	}
	r := opts.RouteSpecs[ri]
	if ctrl != nil {
		// Absolute navigation in a saved route could silently send a control replay back to the faulty app.
		for _, path := range append([]string{r.Path}, navigationPaths(r.Steps)...) {
			u, e := url.Parse(path)
			if e != nil || u.IsAbs() || u.Host != "" {
				return errors.New("--control-url needs relative route and navigation paths")
			}
		}
	}
	if len(r.Steps) == 0 {
		return errors.New("route has no steps")
	}
	if (opts.ReadOnly || !*writes) && r.SideEffects {
		return errors.New("this route needs a writable test instance and --allow-writes")
	}
	tmp, err := os.MkdirTemp("", "loupe-minimize-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	opts.OutDir = tmp
	runs := 0
	replay := func(ids []int) (*audit.Report, error) {
		steps := make([]manifest.Step, 0, len(ids))
		for _, i := range ids {
			steps = append(steps, r.Steps[i])
		}
		rr := r
		rr.Steps = steps
		opts.RouteSpecs = []manifest.Route{rr}
		runs++
		return audit.Run(context.Background(), opts)
	}
	ids := make([]int, len(r.Steps))
	for i := range ids {
		ids[i] = i
	}
	rep, err := replay(ids)
	if err != nil {
		return err
	}
	sig, ok := firstFailure(rep, "")
	if !ok {
		return errors.New("route has no reproducible failed step")
	}
	controlPass := func(candidate []int) (bool, error) {
		if *control == "" {
			return true, nil
		}
		original := opts
		defer func() { opts = original }()
		var err error
		opts, err = controlOptions(opts, *control, r)
		if err != nil {
			return false, err
		}
		rep, err := replay(candidate)
		if err != nil {
			return false, err
		}
		for _, s := range rep.Shots {
			if s.Spec.Name == sig.shot {
				if s.Status == "FAIL" || len(s.Steps) < len(candidate) {
					return false, nil
				}
				for _, st := range s.Steps {
					if !st.OK {
						return false, nil
					}
				}
				return true, nil
			}
		}
		return false, nil
	}
	if ok, e := controlPass(ids); e != nil {
		return e
	} else if !ok {
		return errors.New("baseline also fails on the control instance")
	}
	ids = ids[:sig.index+1]
	same := func(candidate []int) (bool, error) {
		rep, err := replay(candidate)
		if err != nil {
			return false, err
		}
		f, ok := firstFailure(rep, sig.shot)
		if !ok || candidate[f.index] != sig.index || f.step.Action != sig.step.Action || f.step.Error != sig.step.Error {
			return false, nil
		}
		return controlPass(candidate)
	}
	// Keep preflight, save confirmation and cleanup registration together on writable journeys.
	protected := -1
	for i, st := range r.Steps[:sig.index+1] {
		switch st.Action {
		case "arm_cleanup", "confirm_cleanup", "require_visible", "require_new_values", "require_change", "remember_records", "remember_record_order":
			protected = i
		}
	}
	cost := 1
	if *control != "" {
		cost = 2
	}
	for chunk := (len(ids) + 1) / 2; chunk > 0 && runs+2*cost <= *limit; chunk /= 2 {
		for start := protected + 1; start < len(ids)-1 && runs+2*cost <= *limit; {
			end := min(start+chunk, len(ids)-1)
			candidate := append(slices.Clone(ids[:start]), ids[end:]...)
			ok, err := same(candidate)
			if err != nil {
				return err
			}
			if ok {
				ids = candidate
			} else {
				start = end
			}
		}
	}
	if ok, err := same(ids); err != nil {
		return err
	} else if !ok {
		return errors.New("original failure changed on final replay; no YAML written")
	}
	if err := writeReduced(source, *out, ri, ids, opts.ReadOnly); err != nil {
		return err
	}
	fmt.Printf("Created %s (%d -> %d steps, %d runs, %s)\n", *out, len(r.Steps), len(ids), runs, sig.step.Action)
	return nil
}
func navigationPaths(steps []manifest.Step) []string {
	var paths []string
	for _, s := range steps {
		switch s.Action {
		case "goto", "revisit", "open_tab", "arm_cleanup":
			paths = append(paths, s.Value)
		}
	}
	return paths
}
func mappingValue(n *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}
func writeReduced(source, dest string, route int, ids []int, readonly bool) error {
	raw, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	var doc yaml.Node
	if err = yaml.Unmarshal(raw, &doc); err != nil {
		return err
	}
	root := doc.Content[0]
	routes := mappingValue(root, "routes")
	if routes == nil || route >= len(routes.Content) {
		return errors.New("cannot reduce aliased route collection")
	}
	entry := routes.Content[route]
	steps := mappingValue(entry, "steps")
	if steps == nil {
		return errors.New("cannot reduce aliased step collection")
	}
	var kept []*yaml.Node
	for _, id := range ids {
		if id >= len(steps.Content) {
			return errors.New("source step list changed")
		}
		kept = append(kept, steps.Content[id])
	}
	steps.Content = kept
	routes.Content = []*yaml.Node{entry}
	if readonly {
		n := mappingValue(root, "read_only")
		if n == nil {
			n = &yaml.Node{}
			root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "read_only"}, n)
		}
		if err = n.Encode(true); err != nil {
			return err
		}
	}
	raw, err = yaml.Marshal(&doc)
	if err != nil {
		return err
	}
	// Reject dangling anchors before writing, retaining unexpanded environment references.
	var check config.File
	if err = yaml.Unmarshal(raw, &check); err != nil {
		return err
	}
	f, err := os.OpenFile(dest, os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	err = errors.Join(err, f.Close())
	if err != nil {
		os.Remove(dest)
	}
	return err
}
