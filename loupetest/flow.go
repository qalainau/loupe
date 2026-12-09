package loupetest

import (
	"context"
	"strings"
	"testing"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

// FlowBuilder provides a concise, Playwright-like fluent API for form & CRUD browser tests in Go.
type FlowBuilder struct {
	t              testing.TB
	name           string
	baseURL        string
	startPath      string
	steps          []manifest.Step
	headers        map[string]string
	skipIfNoChrome bool
}

// Flow starts a new browser interaction flow beginning at startURL (e.g. srv.URL + "/admin/orders/create").
func Flow(t testing.TB, startURL string) *FlowBuilder {
	t.Helper()
	return &FlowBuilder{
		t:              t,
		name:           "flow",
		baseURL:        startURL,
		startPath:      startURL,
		skipIfNoChrome: true,
	}
}

func (f *FlowBuilder) Named(name string) *FlowBuilder {
	f.name = name
	return f
}

func (f *FlowBuilder) WithHeader(k, v string) *FlowBuilder {
	if f.headers == nil {
		f.headers = make(map[string]string)
	}
	f.headers[k] = v
	return f
}

func (f *FlowBuilder) Goto(urlOrPath string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "goto", Value: urlOrPath})
	return f
}

// Fill fills an input or textarea matched by <label>, aria-label, placeholder, or name.
func (f *FlowBuilder) Fill(label, value string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "fill", Label: label, Value: value})
	return f
}

// FillSelector fills an input or textarea matched by a CSS selector.
func (f *FlowBuilder) FillSelector(selector, value string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "fill", Selector: selector, Value: value})
	return f
}

// Select chooses an option (by value or visible label) in a <select> matched by label.
func (f *FlowBuilder) Select(label, value string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "select", Label: label, Value: value})
	return f
}

// Check ensures a checkbox/toggle matched by label is checked.
func (f *FlowBuilder) Check(label string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "check", Label: label})
	return f
}

// Uncheck ensures a checkbox/toggle matched by label is unchecked.
func (f *FlowBuilder) Uncheck(label string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "uncheck", Label: label})
	return f
}

// Click clicks a button or link matched by its visible text.
func (f *FlowBuilder) Click(text string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "click", Text: text})
	return f
}

// ClickSelector clicks an element matched by a CSS selector.
func (f *FlowBuilder) ClickSelector(selector string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "click", Selector: selector})
	return f
}

// RightClick opens the context menu at the matched element.
func (f *FlowBuilder) RightClick(selector string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "right_click", Selector: selector})
	return f
}

func (f *FlowBuilder) DblClick(selector string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "dblclick", Selector: selector})
	return f
}

// Drag drags sourceSelector onto targetSelector using real CDP mouse events.
func (f *FlowBuilder) Drag(sourceSelector, targetSelector string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "drag", Selector: sourceSelector, ToSelector: targetSelector})
	return f
}

// DragBy drags sourceSelector by (dx, dy) pixels using real CDP mouse events (e.g. scheduler bars, canvas nodes, resize handles).
func (f *FlowBuilder) DragBy(sourceSelector string, dx, dy int) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "drag", Selector: sourceSelector, DX: dx, DY: dy})
	return f
}

func (f *FlowBuilder) Wheel(selector string, dx, dy int) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "wheel", Selector: selector, DX: dx, DY: dy})
	return f
}

// Type inserts real text via CDP Input.insertText into the focused or matched element.
func (f *FlowBuilder) Type(label, text string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "type", Label: label, Value: text})
	return f
}

// Press sends a real CDP key combo (e.g. "Enter", "Escape", "Meta+K", "Control+Enter", "ArrowDown").
func (f *FlowBuilder) Press(combo string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "press", Value: combo})
	return f
}

func (f *FlowBuilder) Eval(js string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "eval", Value: js})
	return f
}

func (f *FlowBuilder) AssertEval(jsExpr string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "assert_eval", Value: jsExpr})
	return f
}

func (f *FlowBuilder) WaitFn(jsExpr string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "wait_fn", Value: jsExpr})
	return f
}

// Stays verifies jsExpr remains truthy for the entire durationMs (e.g. no scroll loop / jitter).
func (f *FlowBuilder) Stays(jsExpr string, durationMs int) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "stays", Value: jsExpr, DurationMs: durationMs})
	return f
}

func (f *FlowBuilder) AssertInvalid(label string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "assert_invalid", Label: label})
	return f
}

func (f *FlowBuilder) AssertValid(label string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "assert_valid", Label: label})
	return f
}

// SlowNetwork delays matching requests by delayMs using CDP Fetch.requestPaused.
func (f *FlowBuilder) SlowNetwork(urlPattern string, delayMs int) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "slow_network", Value: urlPattern, DurationMs: delayMs})
	return f
}

// BlockNetwork fails matching requests using CDP Fetch.failRequest to test offline/error handling.
func (f *FlowBuilder) BlockNetwork(urlPattern string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "block_network", Value: urlPattern})
	return f
}

// ClearNetwork disables CDP Fetch interception and restores normal network behavior.
func (f *FlowBuilder) ClearNetwork() *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "clear_network"})
	return f
}

// Route converts the flow into a manifest.Route for execution inside a shared-Chrome Suite.
func (f *FlowBuilder) Route() manifest.Route {
	return manifest.Route{
		Name:  f.name,
		Path:  f.startPath,
		Steps: f.steps,
	}
}

// Suite executes multiple FlowBuilders in parallel inside a SINGLE shared Chrome process
// and produces one combined Contact Sheet PNG.
type Suite struct {
	t              testing.TB
	baseURL        string
	outDir         string
	concurrency    int
	headers        map[string]string
	flows          []*FlowBuilder
	skipIfNoChrome bool
}

// NewSuite creates a parallel test suite sharing one headless Chrome instance.
func NewSuite(t testing.TB, baseURL string) *Suite {
	t.Helper()
	return &Suite{
		t:              t,
		baseURL:        baseURL,
		concurrency:    8,
		skipIfNoChrome: true,
	}
}

func (s *Suite) Concurrency(n int) *Suite {
	s.concurrency = n
	return s
}

func (s *Suite) OutDir(dir string) *Suite {
	s.outDir = dir
	return s
}

func (s *Suite) WithHeader(k, v string) *Suite {
	if s.headers == nil {
		s.headers = make(map[string]string)
	}
	s.headers[k] = v
	return s
}

// Flow creates and registers a new FlowBuilder attached to this Suite.
func (s *Suite) Flow(name, pathOrURL string) *FlowBuilder {
	fb := &FlowBuilder{
		t:              s.t,
		name:           name,
		baseURL:        s.baseURL,
		startPath:      pathOrURL,
		skipIfNoChrome: s.skipIfNoChrome,
	}
	s.flows = append(s.flows, fb)
	return fb
}

// Run launches Chrome once, executes all registered flows in parallel tabs, and fails t on any error.
func (s *Suite) Run() *audit.Report {
	s.t.Helper()
	if s.skipIfNoChrome {
		if _, err := cdp.FindChrome(); err != nil {
			s.t.Skipf("loupetest.Suite skipped: %v", err)
		}
	}
	outDir := s.outDir
	if outDir == "" {
		outDir = s.t.TempDir()
	}
	routes := make([]manifest.Route, 0, len(s.flows))
	for _, f := range s.flows {
		routes = append(routes, f.Route())
	}
	rep, err := audit.Run(context.Background(), audit.Options{
		BaseURL:     s.baseURL,
		OutDir:      outDir,
		Concurrency: s.concurrency,
		Headers:     s.headers,
		RouteSpecs:  routes,
	})
	if err != nil {
		s.t.Fatalf("loupetest.Suite: %v", err)
	}
	for _, shot := range rep.Shots {
		if shot.Status == "FAIL" {
			s.t.Errorf("loupe suite flow %q FAILED: %s\n  contact sheet: %s\n  screenshot: %s",
				shot.Spec.Name, strings.Join(shot.Issues, "; "), rep.ContactSheet, shot.ImagePath)
		}
	}
	return rep
}

// Submit clicks the form's submit button and waits for navigation/network idle.
func (f *FlowBuilder) Submit() *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "submit"})
	return f
}

func (f *FlowBuilder) WaitText(text string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "wait_text", Value: text})
	return f
}

func (f *FlowBuilder) AssertURL(substr string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "assert_url", Value: substr})
	return f
}

func (f *FlowBuilder) AssertText(text string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "assert_text", Value: text})
	return f
}

func (f *FlowBuilder) AssertNoText(text string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "assert_no_text", Value: text})
	return f
}

func (f *FlowBuilder) AssertValue(label, expected string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "assert_value", Label: label, Value: expected})
	return f
}

func (f *FlowBuilder) AssertNoOverflow() *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "assert_no_overflow"})
	return f
}

func (f *FlowBuilder) Snap(name string) *FlowBuilder {
	f.steps = append(f.steps, manifest.Step{Action: "snap", Name: name})
	return f
}

// Run executes the flow over Chrome CDP and fails t with screenshot paths if any step fails.
func (f *FlowBuilder) Run() *audit.Report {
	f.t.Helper()
	if f.skipIfNoChrome {
		if _, err := cdp.FindChrome(); err != nil {
			f.t.Skipf("loupetest.Flow skipped: %v", err)
		}
	}
	rep, err := audit.Run(context.Background(), audit.Options{
		BaseURL: f.baseURL,
		OutDir:  f.t.TempDir(),
		Headers: f.headers,
		RouteSpecs: []manifest.Route{
			{
				Name:  f.name,
				Path:  f.startPath,
				Steps: f.steps,
			},
		},
	})
	if err != nil {
		f.t.Fatalf("loupetest.Flow: %v", err)
	}
	for _, s := range rep.Shots {
		if s.Status == "FAIL" {
			f.t.Errorf("loupe flow %q FAILED: %s\n  contact sheet: %s\n  screenshot: %s",
				f.name, strings.Join(s.Issues, "; "), rep.ContactSheet, s.ImagePath)
		}
	}
	return rep
}
