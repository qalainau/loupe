package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/qalainau/loupe/internal/audit"
	"gopkg.in/yaml.v3"
)

// Validate checks a file locally, without starting its command or visiting its URLs.
func Validate(explicit string) (string, error) {
	path, _, err := ValidateWithWarnings(explicit)
	return path, err
}

// ValidateWithWarnings is Validate plus the problems that do not make the file invalid (for example a skip entry
// without a reason, which is ignored at run time).
func ValidateWithWarnings(explicit string) (string, []string, error) {
	path := configPath(explicit)
	if path == "" {
		return "", nil, errors.New("no loupe.yaml, loupe.yml or loupe.json found")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return path, nil, err
	}
	env := loadDotEnv(filepath.Join(filepath.Dir(path), ".env.loupe"))
	var missing []string
	expanded := expandEnv(string(raw), func(key string) string {
		if value, ok := os.LookupEnv(key); ok {
			return value
		}
		if value, ok := env[key]; ok {
			return value
		}
		missing = append(missing, key)
		return fmt.Sprintf("__LOUPE_MISSING_%d__", len(missing))
	})

	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(expanded), &doc); err != nil {
		return path, nil, fmt.Errorf("%s: %w", path, err)
	}
	var issues []error
	if len(missing) > 0 {
		var visit func(*yaml.Node)
		visit = func(n *yaml.Node) {
			if n.Kind == yaml.ScalarNode {
				for i, name := range missing {
					if strings.Contains(n.Value, fmt.Sprintf("__LOUPE_MISSING_%d__", i+1)) {
						issues = append(issues, fmt.Errorf("line %d: environment variable %s is unset", n.Line, name))
					}
				}
			}
			for _, child := range n.Content {
				visit(child)
			}
		}
		visit(&doc)
	}
	if strings.EqualFold(filepath.Ext(path), ".json") && !json.Valid([]byte(expanded)) {
		issues = append(issues, errors.New("invalid JSON"))
	}
	var cfg File
	decoder := yaml.NewDecoder(strings.NewReader(expanded))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		issues = append(issues, err)
	}
	if err := decoder.Decode(&yaml.Node{}); err != io.EOF {
		issues = append(issues, errors.New("expected a single configuration document"))
	}
	validateRoutes := func(prefix string, routes []RouteEntry) {
		for i, r := range routes {
			if r.Path == "" {
				issues = append(issues, fmt.Errorf("%sroutes[%d].path is required", prefix, i))
			}
			labels := map[string]bool{}
			for j, step := range r.Steps {
				if !knownAction(step.Action) {
					issues = append(issues, fmt.Errorf("%sroutes[%d].steps[%d].action: unknown action %q", prefix, i, j, step.Action))
				}
				if step.Action == "looks" {
					if err := audit.ValidateLooksStep(step, labels); err != nil {
						issues = append(issues, fmt.Errorf("%sroutes[%d].steps[%d]: %w", prefix, i, j, err))
					}
				}
			}
		}
	}
	validateRoutes("", cfg.Routes)
	var warnings []string
	for i, e := range cfg.Skip {
		switch {
		case strings.TrimSpace(e.Page) == "":
			warnings = append(warnings, fmt.Sprintf("skip[%d].page is empty, so the entry is ignored", i))
		case strings.TrimSpace(e.Reason) == "":
			warnings = append(warnings, fmt.Sprintf("skip[%d] (%s) has no reason, so the entry is ignored", i, e.Page))
		}
	}
	if cfg.Looks != nil && cfg.Looks.Modals != nil && cfg.Looks.Modals.Watch != "" && cfg.Looks.Modals.NoneState == "" {
		warnings = append(warnings, "looks.modals.watch has no effect without looks.modals.none_state (nothing reads what it records)")
	}
	if err := audit.ValidateViewports(cfg.Viewports); err != nil {
		issues = append(issues, err)
	}
	if err := audit.ValidateLooks(cfg.Looks, cfg.Viewports); err != nil {
		issues = append(issues, err)
	}
	for i, t := range cfg.Targets {
		prefix := fmt.Sprintf("targets[%d].", i)
		if t.URL == "" {
			issues = append(issues, fmt.Errorf("%surl is required", prefix))
		}
		validateRoutes(prefix, t.Routes)
		if err := audit.ValidateViewports(t.Viewports); err != nil {
			issues = append(issues, fmt.Errorf("%s%w", prefix, err))
		}
	}
	if err := errors.Join(issues...); err != nil {
		return path, warnings, fmt.Errorf("%s: %w", path, err)
	}
	return path, warnings, nil
}

func knownAction(action string) bool {
	switch action {
	case "remember_records", "reveal_record", "assert_records", "assert_error_message", "require_record_keys", "require_unique", "assert_unique", "remember_record_order", "assert_record_order", "assert_attachments", "drag_cancel", "attach_image", "hold_record_response", "assert_response_status", "mark_retry", "remember_value", "assert_original_value", "require_change", "view_link", "remember_location", "assert_location", "assert_link_location", "open_tab", "lose_response", "assert_response_lost", "history_back", "history_forward", "reload_page", "remember_scroll", "assert_scroll", "confirm_cleanup", "require_visible", "require_new_values", "wait_output", "hold_response", "wait_held", "release_response", "revisit", "arm_cleanup", "remember_output", "assert_same_output", "assert_output", "assert_focus", "ime_commit", "paste", "select_all", "assert_request_count", "mark_requests", "assert_request", "assert_no_request", "mark_document", "assert_reloaded", "assert_same_document", "remember_form_values", "assert_form_values", "assert_form_changed", "assert_required", "assert_optional", "assert_checked", "assert_unchecked", "assert_enabled", "assert_disabled", "assert_open", "assert_closed", "assert_expanded", "assert_collapsed", "assert_selected", "assert_order", "assert_inside", "goto", "click", "right_click", "submit", "fill", "select", "check", "uncheck", "dblclick", "drag",
		"wheel", "type", "press", "eval", "assert_eval", "wait_fn", "stays", "assert_invalid",
		"assert_valid", "scroll", "wait_text", "wait_selector", "wait_visible", "wait_hidden", "assert_text", "assert_no_text",
		"assert_selector", "assert_url", "assert_value", "assert_no_overflow", "slow_network", "read", "assert_count", "assert_visible", "assert_hidden",
		"block_network", "clear_network", "snap", "looks":
		return true
	}
	return false
}
