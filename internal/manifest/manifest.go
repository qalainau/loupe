package manifest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Manifest is the standard contract served by framework adapters at GET {prefix}/_loupe/manifest.json.
type Manifest struct {
	Version      string    `json:"version"`
	Framework    string    `json:"framework"`
	Panel        string    `json:"panel,omitempty"`
	Prefix       string    `json:"prefix,omitempty"`
	Locales      []string  `json:"locales,omitempty"`
	RTLSupported bool      `json:"rtl_supported,omitempty"`
	AssetsHash   string    `json:"assets_hash,omitempty"`
	Routes       []Route   `json:"routes"`
	// SkippedRoutes lists pages the adapter found but could not turn into a visitable path.
	SkippedRoutes []SkippedRoute `json:"skipped_routes,omitempty"`
	Personas     []Persona `json:"personas,omitempty"`
	Looks        *Looks    `json:"looks,omitempty"`
}

// SkippedRoute is a page the adapter left out of Routes, with the reason.
type SkippedRoute struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Route describes one testable page and its expected UI contract.
type ValidationCase struct {
	Rule     string `json:"rule"`
	Case     string `json:"case"`
	Expected bool   `json:"expected"`
	Actual   bool   `json:"actual"`
}

// Exploration describes observed browser transitions used by the YAML generator.
type Exploration struct {
	Scenarios []Route           `json:"-"`
	Paths     map[string][]Step `json:"-"`
	Notes     []string          `json:"notes,omitempty"`
	Tried     int               `json:"transitions_tried"`
}
type Form struct {
 RecordEvidence []string `json:"record_evidence,omitempty"`
 RecordChecks *RecordChecks `json:"record_checks,omitempty"`
	RetrySaves      []RetrySave       `json:"retry_saves,omitempty"`
	ConcurrentEdits []ConcurrentEdit  `json:"concurrent_edits,omitempty"`
	HistoryChecks   []HistoryCheck    `json:"history_checks,omitempty"`
	OrderChecks     []OrderCheck      `json:"order_checks,omitempty"`
	Outputs         []string          `json:"outputs,omitempty"`
	SearchRaces     []SearchRace      `json:"search_races,omitempty"`
	Persistence     *Persistence      `json:"persistence,omitempty"`
	TabOrder        []string          `json:"tab_order,omitempty"`
	Paths           map[string][]Step `json:"paths,omitempty"`
	Unsupported     []Unsupported     `json:"unsupported,omitempty"`

	Exploration *Exploration `json:"-"`
	Wizards     []Wizard     `json:"wizards,omitempty"`
	Actions     []FormAction `json:"actions,omitempty"`
	Partial     bool         `json:"partial,omitempty"`
}
type Wizard struct {
	Next     string       `json:"next,omitempty"`
	Previous string       `json:"previous,omitempty"`
	ID       string       `json:"id"`
	Start    int          `json:"start"`
	Steps    []WizardStep `json:"steps"`
}
type WizardStep struct {
	Selector string   `json:"selector,omitempty"`
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Fields   []string `json:"fields"`
}
type FormAction struct {
	RestoreFocus    bool           `json:"restore_focus,omitempty"`
	SingleRequest   *RequestMatch  `json:"single_request,omitempty"`
	FormSelector    string         `json:"form_selector,omitempty"`
	Cancel          *ActionOutcome `json:"cancel,omitempty"`
	Success         *ActionOutcome `json:"success,omitempty"`
	ConfirmSelector string         `json:"confirm_selector,omitempty"`

	Selector    string `json:"selector,omitempty"`
	Dialog      string `json:"dialog,omitempty"`
	Close       string `json:"close,omitempty"`
	Name        string `json:"name"`
	Label       string `json:"label"`
	Modal       bool   `json:"modal"`
	CloseButton bool   `json:"close_button"`
	Handler     string `json:"handler"`
}
type FieldValidation struct {
	VisibleWhen    Conditions `json:"visible_when,omitempty"`
	RequiredWhen   Conditions `json:"required_when,omitempty"`
	DisabledWhen   Conditions `json:"disabled_when,omitempty"`
	Options        []string   `json:"options,omitempty"`
	ReadOnly       bool       `json:"read_only,omitempty"`
	AlwaysRequired bool       `json:"always_required,omitempty"`

	Binding           string            `json:"binding,omitempty"`
	Rules             []string          `json:"server_rules,omitempty"`
	Visible           *bool             `json:"visible,omitempty"`
	Selector          string            `json:"selector,omitempty"`
	ID                string            `json:"id,omitempty"`
	Control           string            `json:"control,omitempty"`
	Label             string            `json:"label,omitempty"`
	Editable          bool              `json:"editable,omitempty"`
	Field             string            `json:"field,omitempty"`
	Status            string            `json:"status"`
	Reason            string            `json:"reason,omitempty"`
	LaravelCases      []ValidationCase  `json:"laravel_cases,omitempty"`
	SkippedRules      []string          `json:"skipped_rules,omitempty"`
	BrowserAttributes map[string]string `json:"browser_attributes,omitempty"`
}

type Route struct {
	SideEffects     bool                `json:"side_effects,omitempty"`
	Unsupported     []Unsupported       `json:"unsupported,omitempty"`
	FormSchema      *ObjectSchema       `json:"form_schema,omitempty"`
	DiscoverForm    bool                `json:"discover_form,omitempty"`
	FormRules       map[string][]string `json:"form_rules,omitempty"`
	Form            *Form               `json:"form,omitempty"`
	FieldValidation []FieldValidation   `json:"field_validation,omitempty"`
	Name            string              `json:"name"`
	Path            string              `json:"path"`
	Kind            string              `json:"kind,omitempty"`     // dashboard, resource_index, resource_create, resource_view, resource_edit, page, system
	Resource        string              `json:"resource,omitempty"` // optional resource slug
	ExpectComponent string              `json:"expect_component,omitempty"`
	ExpectColumns   []string            `json:"expect_columns,omitempty"`
	ExpectFields    []string            `json:"expect_fields,omitempty"`
	ExpectStatus    int                 `json:"expect_status,omitempty"`
	Hash            string              `json:"hash,omitempty"`
	Steps           []Step              `json:"steps,omitempty"`
}

// Step defines a lightweight browser interaction or assertion executed over CDP.
type Step struct {
 Record *RecordSelection `json:"record,omitempty" yaml:"record,omitempty"`
	Outcome      string        `yaml:"outcome,omitempty" json:"outcome,omitempty"`
	Tab          string        `yaml:"tab,omitempty" json:"tab,omitempty"`
	Identity     string        `yaml:"identity,omitempty" json:"identity,omitempty"`
	CleanupGuard *CleanupGuard `json:"cleanup_guard,omitempty" yaml:"cleanup_guard,omitempty"`
	Request      *RequestMatch `json:"request,omitempty" yaml:"request,omitempty"`
	Position     string        `yaml:"position,omitempty" json:"position,omitempty"`
	Action       string        `yaml:"action" json:"action"`                               // goto, click, right_click, dblclick, fill, type, select, check, uncheck, submit, press, drag, wheel, scroll, wait_text, wait_selector, wait_fn, stays, eval, assert_eval, assert_text, assert_no_text, assert_selector, assert_url, assert_value, assert_invalid, assert_valid, assert_no_overflow, slow_network, block_network, clear_network, snap
	Selector     string        `yaml:"selector,omitempty" json:"selector,omitempty"`       // CSS selector (source for drag)
	ToSelector   string        `yaml:"to_selector,omitempty" json:"to_selector,omitempty"` // Target CSS selector for drag
	Label        string        `yaml:"label,omitempty" json:"label,omitempty"`             // Form field label / aria-label / placeholder / name
	Text         string        `yaml:"text,omitempty" json:"text,omitempty"`               // Button/link visible text
	Nth          int           `yaml:"nth,omitempty" json:"nth,omitempty"`                 // 1-based: which of several matches of selector, label or text to use
	Value        string        `yaml:"value,omitempty" json:"value,omitempty"`             // Input value, JS expr, expected text, URL substring, key combo, or scroll target
	Name         string        `yaml:"name,omitempty" json:"name,omitempty"`               // Optional snapshot name for "snap"
	DX           int           `yaml:"dx,omitempty" json:"dx,omitempty"`                   // Horizontal delta for drag/wheel
	DY           int           `yaml:"dy,omitempty" json:"dy,omitempty"`                   // Vertical delta for drag/wheel
	DurationMs   int           `yaml:"duration_ms,omitempty" json:"duration_ms,omitempty"` // Duration for stays (default 500ms)
	// Colors lists the colour modes of a "looks" step: as-is, dark and the names of looks.contrast.recolor palettes
	// (default: all of them). The step's Name is its label, Selector its scope.
	Colors []string `yaml:"colors,omitempty" json:"colors,omitempty"`
	// Covered turns the covered check of a "looks" step on or off (default: on, off inside an open modal).
	Covered *bool `yaml:"covered,omitempty" json:"covered,omitempty"`
}

// Persona defines an authentication identity (headers/cookies) for role-based visual sweeps.
type Persona struct {
	Name    string            `json:"name"`
	Headers map[string]string `json:"headers,omitempty"`
	Cookies []Cookie          `json:"cookies,omitempty"`
}

// Cookie is a name/value pair injected before navigation.
type Cookie struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Fetch tries GET {baseURL}/_loupe/manifest.json (or explicit manifestURL).
// Returns (nil, nil) if the server does not expose a Loupe manifest (404 / non-JSON).
func Fetch(ctx context.Context, baseURL, manifestURL string, headers map[string]string, cookies []Cookie) (*Manifest, error) {
	target := manifestURL
	if target == "" {
		target = strings.TrimRight(baseURL, "/") + "/_loupe/manifest.json"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if len(cookies) > 0 {
		var parts []string
		for _, ck := range cookies {
			parts = append(parts, fmt.Sprintf("%s=%s", ck.Name, ck.Value))
		}
		req.Header.Set("Cookie", strings.Join(parts, "; "))
	}

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil // Fallback cleanly to generic discovery
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if !strings.Contains(ct, "json") {
		return nil, nil
	}

	var m Manifest
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		return nil, fmt.Errorf("decode loupe manifest: %w", err)
	}
	if len(m.Routes) == 0 {
		return nil, nil
	}
	return &m, nil
}
