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
	Personas     []Persona `json:"personas,omitempty"`
}

// Route describes one testable page and its expected UI contract.
type Route struct {
	Name            string   `json:"name"`
	Path            string   `json:"path"`
	Kind            string   `json:"kind,omitempty"`     // dashboard, resource_index, resource_create, resource_view, resource_edit, page, system
	Resource        string   `json:"resource,omitempty"` // optional resource slug
	ExpectComponent string   `json:"expect_component,omitempty"`
	ExpectColumns   []string `json:"expect_columns,omitempty"`
	ExpectFields    []string `json:"expect_fields,omitempty"`
	ExpectStatus    int      `json:"expect_status,omitempty"`
	Hash            string   `json:"hash,omitempty"`
	Steps           []Step   `json:"steps,omitempty"`
}

// Step defines a lightweight browser interaction or assertion executed over CDP.
type Step struct {
	Action     string `yaml:"action" json:"action"`                             // goto, click, right_click, dblclick, fill, type, select, check, uncheck, submit, press, drag, wheel, scroll, wait_text, wait_selector, wait_fn, stays, eval, assert_eval, assert_text, assert_no_text, assert_selector, assert_url, assert_value, assert_invalid, assert_valid, assert_no_overflow, slow_network, block_network, clear_network, snap
	Selector   string `yaml:"selector,omitempty" json:"selector,omitempty"`     // CSS selector (source for drag)
	ToSelector string `yaml:"to_selector,omitempty" json:"to_selector,omitempty"` // Target CSS selector for drag
	Label      string `yaml:"label,omitempty" json:"label,omitempty"`           // Form field label / aria-label / placeholder / name
	Text       string `yaml:"text,omitempty" json:"text,omitempty"`             // Button/link visible text
	Value      string `yaml:"value,omitempty" json:"value,omitempty"`           // Input value, JS expr, expected text, URL substring, key combo, or scroll target
	Name       string `yaml:"name,omitempty" json:"name,omitempty"`             // Optional snapshot name for "snap"
	DX         int    `yaml:"dx,omitempty" json:"dx,omitempty"`                 // Horizontal delta for drag/wheel
	DY         int    `yaml:"dy,omitempty" json:"dy,omitempty"`                 // Vertical delta for drag/wheel
	DurationMs int    `yaml:"duration_ms,omitempty" json:"duration_ms,omitempty"` // Duration for stays (default 500ms)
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
