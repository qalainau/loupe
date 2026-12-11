package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/config"
	"github.com/qalainau/loupe/internal/summary"
	"github.com/qalainau/loupe/internal/watch"
)

const version = "0.3.0"

// CheckArgs are the arguments of loupe_check.
type CheckArgs struct {
	Config      string          `json:"config"`
	URL         string          `json:"url"`
	OutDir      string          `json:"out_dir"`
	Cmd         string          `json:"cmd"`
	Resource    string          `json:"resource"`
	Routes      json.RawMessage `json:"routes"` // "a,b" or ["a","b"]
	Probe       *bool           `json:"probe"`
	Detail      string          `json:"detail"` // "", "failed" or "scenarios"
	AutoInputs  *bool           `json:"auto_inputs"`
	Dark        *bool           `json:"dark"`
	Mobile      *bool           `json:"mobile"`
	RTL         *bool           `json:"rtl"`
	LoginURL    string          `json:"login_url"`
	Email       string          `json:"email"`
	Password    string          `json:"password"`
	Concurrency int             `json:"concurrency"`
}

func (a CheckArgs) routeList() ([]string, error) {
	trimmed := strings.TrimSpace(string(a.Routes))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	var list []string
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal(a.Routes, &list); err != nil {
			return nil, fmt.Errorf("routes: %w", err)
		}
	} else {
		var text string
		if err := json.Unmarshal(a.Routes, &text); err != nil {
			return nil, fmt.Errorf("routes must be a comma-separated string or an array of strings")
		}
		list = strings.Split(text, ",")
	}
	var out []string
	for _, r := range list {
		if r = strings.TrimSpace(r); r != "" {
			out = append(out, r)
		}
	}
	return out, nil
}

// CheckText runs `loupe check` and returns what the CLI prints by default, plus (detail "failed") the findings of
// the failing shots. The full report stays in report.json.
func CheckText(ctx context.Context, a CheckArgs) (string, error) {
	routes, err := a.routeList()
	if err != nil {
		return "", err
	}
	if a.Detail != "" && a.Detail != "failed" && a.Detail != "scenarios" {
		return "", fmt.Errorf(`detail must be one of: "failed" (the findings of FAIL and WARN shots), "scenarios" (one line per scenario), or empty`)
	}
	cfg, path, err := config.Load(a.Config)
	if err != nil {
		return "", fmt.Errorf("load config: %w", err)
	}
	opts := audit.Options{AutoInputs: true, Dark: true, Mobile: true, ReuseBrowser: true, SessionCache: true, TLSWarnDays: 14, Concurrency: 8, TimeoutSec: 60, OutDir: filepath.Join(".loupe", "latest")}
	flags := map[string]bool{}
	setStr := func(flag string, v string, dst *string) {
		if v != "" {
			flags[flag] = true
			*dst = v
		}
	}
	setBool := func(flag string, v *bool, dst *bool) {
		if v != nil {
			flags[flag] = true
			*dst = *v
		}
	}
	setStr("url", a.URL, &opts.BaseURL)
	setStr("out", a.OutDir, &opts.OutDir)
	setStr("cmd", a.Cmd, &opts.Cmd)
	setStr("resource", a.Resource, &opts.Resource)
	setStr("login-url", a.LoginURL, &opts.LoginURL)
	setStr("email", a.Email, &opts.Email)
	setStr("password", a.Password, &opts.Password)
	setBool("auto-inputs", a.AutoInputs, &opts.AutoInputs)
	setBool("probe", a.Probe, &opts.Probe)
	setBool("dark", a.Dark, &opts.Dark)
	setBool("mobile", a.Mobile, &opts.Mobile)
	setBool("rtl", a.RTL, &opts.RTL)
	if a.RTL != nil {
		opts.RTLExplicit = true
	}
	if a.Concurrency > 0 {
		flags["concurrency"] = true
		opts.Concurrency = a.Concurrency
	}
	if len(routes) > 0 {
		flags["routes"] = true
		opts.Routes = routes
	}
	cfg.ApplyToOptions(&opts, flags)
	if path != "" {
		if abs, err := filepath.Abs(path); err == nil {
			opts.ConfigPath = abs
		}
	}

	if cfg != nil && len(cfg.Targets) > 0 && a.URL == "" {
		if len(routes) > 0 {
			return "", fmt.Errorf("configure routes per target, or pass url to check one site")
		}
		var targets []watch.Target
		for _, t := range cfg.BuildTargets(opts, flags) {
			targets = append(targets, watch.Target{Name: t.Name, Options: t.Options})
		}
		if len(targets) == 0 {
			return "", fmt.Errorf("no configured target has a URL")
		}
		conc := cfg.Watch.Concurrency
		if conc <= 0 {
			conc = 4
		}
		return summary.Sweep(watch.RunSweep(ctx, targets, conc, nil)), nil
	}
	if opts.BaseURL == "" {
		return "", fmt.Errorf("url is required: pass url or config, or set url in loupe.yaml")
	}
	rep, err := audit.Run(ctx, opts)
	if err != nil {
		return "", err
	}
	text := summary.Check(rep, version)
	if line, _ := summary.Scenarios(rep, 0); line != "" {
		// Right after the PASS/WARN/FAIL line (the second line of the summary).
		parts := strings.SplitAfterN(text, "\n", 3)
		if len(parts) == 3 {
			text = parts[0] + parts[1] + line + "\n" + parts[2]
		} else {
			text += line + "\n"
		}
	}
	switch a.Detail {
	case "failed":
		if d := summary.Detail(rep, 10); d != "" {
			text += "details:\n" + d
		}
	case "scenarios":
		if _, lines := summary.Scenarios(rep, 60); lines != "" {
			text += "scenarios:\n" + lines
		}
	}
	return text, nil
}
