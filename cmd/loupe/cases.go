package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/config"
	"github.com/qalainau/loupe/internal/ingest"
	"github.com/qalainau/loupe/internal/manifest"
	"gopkg.in/yaml.v3"
)

type caseFile struct {
	Format    string          `json:"format"`
	RouteYAML string          `json:"route_yaml"`
	Step      int             `json:"failing_step"`
	Action    string          `json:"action"`
	Expected  string          `json:"expected"`
	Actual    string          `json:"actual"`
	ErrorHash string          `json:"error_sha256"`
	Setup     string          `json:"setup,omitempty"`
	Fixture   json.RawMessage `json:"fixture,omitempty"`
	ReadOnly  bool            `json:"read_only"`
	Width     int             `json:"width"`
	Height    int             `json:"height"`
	Mobile    bool            `json:"mobile,omitempty"`
	Dark      bool            `json:"dark,omitempty"`
	RTL       bool            `json:"rtl,omitempty"`
	Persona   string          `json:"persona,omitempty"`
}

func digest(s string) string { hash := sha256.Sum256([]byte(s)); return hex.EncodeToString(hash[:]) }

var safeName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func portableRoute(r manifest.Route) error {
	if !safeName.MatchString(r.Name) {
		return errors.New("case route requires a portable name (letters, digits, hyphen or underscore)")
	}
	for _, path := range append([]string{r.Path}, navigationPaths(r.Steps)...) {
		v, e := url.Parse(path)
		if e != nil || v.IsAbs() || v.Host != "" || strings.Contains(path, "\\") {
			return errors.New("case navigation requires relative paths")
		}
	}
	for _, s := range r.Steps {
		if s.Action == "snap" && s.Name != "" && !safeName.MatchString(s.Name) {
			return errors.New("invalid case snapshot name")
		}
	}
	return nil
}
func runPack(args []string) error {
	fs := flag.NewFlagSet("pack", flag.ContinueOnError)
	src := fs.String("config", "", "YAML used by the failed check")
	report := fs.String("report", "", "report.json for that check")
	observedURL := fs.String("url", "", "actual --url used if check overrode the config")
	route := fs.String("route", "", "route name")
	shot := fs.String("shot", "", "specific failed shot if there are multiple")
	expected := fs.String("expected", "", "human-readable expected outcome")
	actual := fs.String("actual", "", "description to include in place of the original error")
	setup := fs.String("setup", "", "application version and setup instructions")
	fixture := fs.String("fixture", "", "optional synthetic initial data JSON")
	out := fs.String("out", "failure.loupe-case.json", "new portable case")
	viewerURL := fs.String("viewer-url", "", "Loupe Pro ingest URL (default $LOUPE_VIEWER_URL or local viewer)")
	if e := fs.Parse(args); e != nil {
		return e
	}
	opts, path, e := replayConfig(*src)
	if e != nil {
		return e
	}
	var rep audit.Report
	if e = readJSON(*report, &rep); e != nil {
		return e
	}
	wantBase := opts.BaseURL
	if *observedURL != "" {
		wantBase = *observedURL
	}
	if strings.TrimRight(wantBase, "/") != strings.TrimRight(rep.BaseURL, "/") {
		return errors.New("report belongs to a different target; provide the original check --url explicitly")
	}
	var r manifest.Route
	for _, candidate := range opts.RouteSpecs {
		if candidate.Name == *route {
			r = candidate
			break
		}
	}
	if r.Name == "" {
		return errors.New("unknown route")
	}
	if e = portableRoute(r); e != nil {
		return e
	}
	var selected *audit.ShotResult
	for i, s := range rep.Shots {
		if (*shot != "" && *shot != s.Spec.Name) || !reflect.DeepEqual(s.Spec.Steps, r.Steps) || s.Status != "FAIL" {
			continue
		}
		if !sameCaseRoute(s, r, rep.BaseURL) {
			continue
		}
		if selected != nil {
			return errors.New("multiple matching failures; select --shot")
		}
		selected = &rep.Shots[i]
	}
	if selected == nil {
		return errors.New("report has no matching failed route and steps")
	}
	failure, ok := firstFailure(&rep, selected.Spec.Name)
	if !ok {
		return errors.New("case requires a failed interaction or assertion step")
	}
	raw, e := readDoc(path)
	if e != nil {
		return e
	}
	routes, e := namedRoutes(raw)
	if e != nil {
		return e
	}
	entry := routes[r.Name]
	if entry == nil {
		return errors.New("case route name must be literal")
	}
	// Only portable route fields travel with the case. Site credentials and runner commands stay local.
	only := &yaml.Node{Kind: yaml.MappingNode}
	for _, k := range []string{"name", "path", "side_effects", "steps", "expect_status", "expect_component"} {
		if v := mappingValue(entry, k); v != nil {
			setKey(only, k, v)
		}
	}
	b, e := yaml.Marshal(only)
	if e != nil {
		return e
	}
	var standalone manifest.Route
	if err := yaml.Unmarshal(b, &standalone); err != nil {
		return fmt.Errorf("case requires self-contained route YAML: %w", err)
	}
	msg := failure.step.Error
	result := caseFile{Format: "loupe-case/1", RouteYAML: string(b), Step: failure.index + 1, Action: failure.step.Action, Expected: *expected, Actual: *actual, ErrorHash: digest(msg), Setup: *setup, ReadOnly: opts.ReadOnly || rep.ReadOnly, Width: selected.Spec.Width, Height: selected.Spec.Height, Mobile: selected.Spec.Mobile, Dark: selected.Spec.Dark, RTL: selected.Spec.RTL, Persona: selected.Spec.Persona}
	if result.Expected == "" {
		expectedStep := mappingValue(only, "steps")
		if expectedStep == nil || len(expectedStep.Content) <= failure.index {
			return errors.New("aliased steps unavailable for export")
		}
		b, e := yaml.Marshal(expectedStep.Content[failure.index])
		if e != nil {
			return e
		}
		result.Expected = strings.TrimSpace(string(b))
	}
	if result.Actual == "" {
		result.Actual = msg
	}
	if *fixture != "" {
		b, e := os.ReadFile(*fixture)
		if e != nil {
			return e
		}
		if !json.Valid(b) {
			return errors.New("fixture must be JSON")
		}
		result.Fixture = b
	}
	if e = saveJSON(*out, result); e != nil {
		return e
	}
	fmt.Println(*out)
	if body, re := os.ReadFile(*out); re == nil && ingest.SendCase(body, filepath.Base(*out), *viewerURL) {
		fmt.Fprintln(os.Stderr, "Sent to Loupe Pro")
	}
	return nil
}
func sameCaseRoute(shot audit.ShotResult, r manifest.Route, base string) bool {
	if shot.Spec.RouteName != r.Name && !(shot.Spec.RouteName == "" && shot.Spec.Name == r.Name) {
		return false
	}
	u, e := url.Parse(base)
	if e != nil {
		return false
	}
	v, e := u.Parse(r.Path)
	return e == nil && shot.Spec.URL == v.String()
}
func runReplayCase(args []string) error {
	fs := flag.NewFlagSet("replay", flag.ContinueOnError)
	path := fs.String("case", "", "loupe-case/1 file")
	target := fs.String("url", "", "target app instance")
	auth := fs.String("config", "", "local authentication and peer configuration")
	expect := fs.String("expect", "failure", "failure or pass")
	out := fs.String("out", ".loupe/replay", "capture directory")
	prepare := fs.String("prepare", "", "local executable receiving fixture JSON on stdin and LOUPE_CASE_URL")
	fixtureOut := fs.String("fixture-out", "", "extract fixture JSON to a new file")
	allow := fs.Bool("allow-writes", false, "allow a writable replay on a test instance")
	if e := fs.Parse(args); e != nil {
		return e
	}
	var c caseFile
	if e := readJSON(*path, &c); e != nil {
		return e
	}
	if c.Format != "loupe-case/1" || c.Step < 1 || (*expect != "pass" && *expect != "failure") {
		return errors.New("invalid case format or expectation")
	}
	if *fixtureOut != "" {
		if len(c.Fixture) == 0 {
			return errors.New("this case has no fixture")
		}
		if e := freshFile(*fixtureOut, c.Fixture); e != nil {
			return e
		}
		if *target == "" {
			return nil
		}
	}
	u, e := url.Parse(*target)
	if e != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return errors.New("--url must name an HTTP(S) test application")
	}
	// Use the regular loader so environment references in the route keep their normal meaning.
	dir, e := os.MkdirTemp("", "loupe-case-*")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	var entry yaml.Node
	if e = yaml.Unmarshal([]byte(c.RouteYAML), &entry); e != nil {
		return e
	}
	if len(entry.Content) != 1 || entry.Content[0].Kind != yaml.MappingNode {
		return errors.New("invalid portable route")
	}
	root := &yaml.Node{Kind: yaml.MappingNode}
	setKey(root, "url", scalar(strings.ReplaceAll(*target, "$", "$$")))
	setKey(root, "routes", &yaml.Node{Kind: yaml.SequenceNode, Content: entry.Content})
	raw, e := yaml.Marshal(root)
	if e != nil {
		return e
	}
	file := filepath.Join(dir, "case.yaml")
	if e = os.WriteFile(file, raw, 0600); e != nil {
		return e
	}
	cfg, _, e := replayConfig(file)
	if e != nil {
		return e
	}
	if *auth != "" {
		local, _, e := config.Load(*auth)
		if e != nil {
			return e
		}
		local.ApplyToOptions(&cfg, map[string]bool{"url": true, "routes": true, "cmd": true, "out": true})
	}
	r := cfg.RouteSpecs[0]
	if e = portableRoute(r); e != nil {
		return e
	}
	if c.Step > len(r.Steps) || c.Action != r.Steps[c.Step-1].Action {
		return errors.New("failed step differs from case")
	}
	cfg.ReadOnly = cfg.ReadOnly || c.ReadOnly || !*allow
	if r.SideEffects && cfg.ReadOnly {
		return errors.New("writable case requires --allow-writes and a writable configuration")
	}
	cfg.OutDir = *out
	cfg.AutoInputs = false
	if c.Width > 0 && c.Height > 0 {
		cfg.Viewports = []audit.Viewport{{Name: "case", Width: c.Width, Height: c.Height, Mobile: c.Mobile, Dark: c.Dark, RTL: c.RTL}}
	}
	if c.Persona != "" {
		var found []audit.PersonaConfig
		for _, p := range cfg.Personas {
			if p.Name == c.Persona {
				found = append(found, p)
			}
		}
		if len(found) != 1 {
			return fmt.Errorf("provide local --config with persona %q", c.Persona)
		}
		cfg.Personas = found
	} else {
		cfg.Personas = nil
	}
	if *prepare != "" {
		if !*allow {
			return errors.New("--prepare needs --allow-writes on a test instance")
		}
		cmd := exec.Command(*prepare)
		cmd.Env = append(os.Environ(), "LOUPE_CASE_URL="+*target)
		cmd.Stdin = bytes.NewReader(c.Fixture)
		cmd.Stdout = os.Stderr
		cmd.Stderr = os.Stderr
		if e = cmd.Run(); e != nil {
			return e
		}
	}
	rep, e := audit.Run(context.Background(), cfg)
	if e != nil {
		return e
	}
	if *expect == "pass" {
		if !fullyRan(rep, r) {
			return errors.New("case failed or skipped on expected passing build")
		}
		fmt.Println("PASS")
		return nil
	}
	f, ok := firstFailure(rep, "")
	if !ok || f.index+1 != c.Step || f.step.Action != c.Action || digest(f.step.Error) != c.ErrorHash {
		return errors.New("original failure did not reproduce")
	}
	fmt.Printf("Reproduced step %d (%s)\n", c.Step, c.Action)
	return nil
}
