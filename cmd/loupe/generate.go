package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/qalainau/loupe/internal/config"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/generate"
	"github.com/qalainau/loupe/internal/manifest"
	"gopkg.in/yaml.v3"
)

func runGenerate(args []string) error {
	fs := flag.NewFlagSet("generate", flag.ContinueOnError)
	success := fs.Bool("include-action-success", false, "Generate confirmation scenarios for declared actions with observable outcomes")
	budget := fs.Int("max-transitions", 32, "Maximum offline transition probes per rendered page")
	depth := fs.Int("max-depth", 3, "Maximum transitions per explored path")
	auth := fs.String("config", "", "Use login, header and cookie settings from an existing Loupe config")
	var sources multiFlag
	fs.Var(&sources, "source", "Source or product specification file to include in AI planning context (repeatable)")
	base := fs.String("url", "", "Panel or form URL")
	manifestURL := fs.String("manifest", "", "Explicit manifest URL")
	route := fs.String("route", "", "Generate scenarios for one named manifest route")
	out := fs.String("out", "loupe.yaml", "New YAML file, or - for stdout")
	brief := fs.Bool("context", false, "Print discovered controls, rule scenarios, and AI planning instructions as JSON")
	intent := fs.String("intent", "", "Workflow to explore in AI mode")
	plan := fs.String("ai-plan", "", "Additional scenarios from an agent (JSON file)")
	provider := fs.String("ai-command", "", "Planner executable: reads context JSON on stdin and returns scenario JSON on stdout")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if *budget < 1 || *depth < 1 {
		return fmt.Errorf("exploration limits must be positive")
	}
	var opts audit.Options
	if *auth != "" {
		cfg, _, err := config.Load(*auth)
		if err != nil {
			return err
		}
		cfg.ApplyToOptions(&opts, nil)
	}
	authenticated := opts.Email != "" || opts.Password != "" || len(opts.Headers) > 0 || len(opts.Cookies) > 0
	if *base == "" {
		*base = opts.BaseURL
	}
	opts.BaseURL = *base
	u, err := url.Parse(*base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("provide an HTTP(S) --url")
	}
	if *plan != "" && *provider != "" || *brief && (*plan != "" || *provider != "") {
		return fmt.Errorf("choose one of --context, --ai-plan and --ai-command")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var cookies []manifest.Cookie
	for _, c := range opts.Cookies {
		cookies = append(cookies, manifest.Cookie{Name: c.Name, Value: c.Value})
	}
	m, err := manifest.Fetch(ctx, *base, *manifestURL, opts.Headers, cookies)
	if err != nil {
		return err
	}
	var routes []manifest.Route
	var skipped []string
	if m != nil {
		for _, r := range m.Routes {
			selected := *route != "" && r.Name == *route || *route == "" && (r.DiscoverForm || r.Form != nil || len(r.FieldValidation) > 0 || len(r.ExpectFields) > 0)
			if !selected {
				continue
			}
			ref, err := url.Parse(r.Path)
			if err != nil {
				return err
			}
			target := u.ResolveReference(ref)
			if !strings.EqualFold(target.Host, u.Host) || target.Scheme != u.Scheme {
				return fmt.Errorf("form route outside panel origin")
			}
			if r.Form == nil || (r.DiscoverForm && len(r.FieldValidation) == 0) || authenticated {
				actual, err := audit.DiscoverForm(ctx, target.String(), opts, *budget, *depth)
				wantPath := target.RequestURI()
				if target.Fragment != "" {
					wantPath += "#" + target.EscapedFragment()
				}
				if err == nil && actual.Path != wantPath && strings.TrimSuffix(actual.Path, "/") != strings.TrimSuffix(wantPath, "/") {
					err = fmt.Errorf("redirected during discovery; provide the form URL or --config with login settings")
				}
				if err != nil {
					if *route != "" {
						return fmt.Errorf("%s: %w", r.Name, err)
					}
					note := fmt.Sprintf("%s: %v", r.Name, err)
					skipped = append(skipped, note)
					fmt.Fprintln(os.Stderr, "Skipping", note)
					continue
				}
				r.AttachRenderedForm(actual)
			}
			routes = append(routes, r)
		}
	}
	if len(routes) == 0 {
		if *route != "" || *manifestURL != "" || len(skipped) > 0 {
			return fmt.Errorf("no eligible route in selected manifest")
		}
		r, err := audit.DiscoverForm(ctx, *base, opts, *budget, *depth)
		if err != nil {
			return err
		}
		routes = []manifest.Route{r}
	}
	c := generate.BuildWithActionSuccess(routes, *intent, *success)
	c.SkippedRoutes = skipped
	if len(sources) > 0 && !*brief && *provider == "" && *plan == "" {
		return fmt.Errorf("--source is used with --context, --ai-plan or --ai-command")
	}
	for _, path := range sources {
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if len(b) > 256*1024 {
			return fmt.Errorf("source %s exceeds 256 KiB", path)
		}
		if c.Sources == nil {
			c.Sources = map[string]string{}
		}
		c.Sources[path] = string(b)
	}
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if *brief {
		fmt.Println(string(raw))
		return nil
	}
	var extra []generate.Scenario
	if *plan != "" || *provider != "" {
		var resp []byte
		if *plan != "" {
			resp, err = os.ReadFile(*plan)
		} else {
			cmd := exec.CommandContext(ctx, *provider)
			cmd.Stdin = bytes.NewReader(raw)
			cmd.Stderr = os.Stderr
			resp, err = cmd.Output()
		}
		if err != nil {
			return err
		}
		extra, err = c.PlanScenarios(resp, *success)
		if err != nil {
			return fmt.Errorf("invalid AI plan: %w", err)
		}
	}
	for _, p := range c.Pages {
		for _, note := range p.Notes {
			fmt.Fprintf(os.Stderr, "%s: %s\n", p.Name, note)
		}
	}
	cfg, err := c.Compile(*base, extra)
	if err != nil {
		return err
	}
	raw, err = yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	// Config.Load expands dollar signs, including those in CSS selectors and sample strings.
	raw = bytes.ReplaceAll(raw, []byte("$"), []byte("$$"))
	raw, err = stampRoutes(raw, len(c.Rules))
	if err != nil {
		return err
	}
	if *out == "-" {
		_, err = os.Stdout.Write(raw)
		return err
	}
	f, err := os.OpenFile(*out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	if _, err = f.Write(raw); err != nil {
		f.Close()
		os.Remove(*out)
		return err
	}
	if err = f.Close(); err != nil {
		os.Remove(*out)
		return err
	}
	fmt.Printf("Created %s (%d rule scenarios, %d AI scenarios)\n", *out, len(c.Rules), len(extra))
	return nil
}
