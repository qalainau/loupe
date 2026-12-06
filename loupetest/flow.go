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
