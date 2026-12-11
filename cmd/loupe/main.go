package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/config"
	"github.com/qalainau/loupe/internal/mcp"
	"github.com/qalainau/loupe/internal/report"
	"github.com/qalainau/loupe/internal/watch"
)

const version = "0.3.0"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "mutate", "minimize", "sync", "explore", "coverage", "pack", "replay":
		commands := map[string]func([]string) error{"mutate": runMutate, "minimize": runMinimize, "sync": runSync, "explore": runExplore, "coverage": runCoverage, "pack": runPack, "replay": runReplayCase}
		if err := commands[os.Args[1]](os.Args[2:]); err != nil && !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(os.Stderr, "loupe %s: %v\n", os.Args[1], err)
			if errors.Is(err, errFound) {
				os.Exit(2)
			}
			os.Exit(1)
		}
	case "generate":
		if err := runGenerate(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "loupe generate:", err)
			os.Exit(1)
		}
	case "inspect":
		if err := runInspect(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "loupe inspect: %v\n", err)
			os.Exit(1)
		}
	case "overview":
		if err := runOverview(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "loupe overview: %v\n", err)
			os.Exit(1)
		}
	case "validate":
		if err := runValidate(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "loupe validate: %v\n", err)
			os.Exit(1)
		}
	case "init":
		if err := runInit(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "loupe init: %v\n", err)
			os.Exit(1)
		}
	case "check":
		if err := runCheck(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "loupe check: %v\n", err)
			os.Exit(1)
		}
	case "watch":
		if err := runWatch(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "loupe watch: %v\n", err)
			os.Exit(1)
		}
	case "diff":
		if err := runDiff(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "loupe diff: %v\n", err)
			os.Exit(1)
		}
	case "report":
		if err := runReport(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "loupe report: %v\n", err)
			os.Exit(1)
		}
	case "mcp":
		if err := mcp.Serve(context.Background(), os.Stdin, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "loupe mcp: %v\n", err)
			os.Exit(1)
		}
	case "stop":
		if err := cdp.StopDaemon(); err != nil {
			fmt.Fprintf(os.Stderr, "loupe stop: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("Stopped warm Chrome daemon.")
	case "version", "-v", "--version":
		fmt.Printf("loupe %s\n", version)
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`Loupe — AI-first visual testing CLI & MCP server (zero Playwright required)

Usage:
  loupe <command> [flags]

Commands:
  generate  Generate interaction scenarios from a manifest or rendered form, optionally with AI
  explore   Run seeded operation sequences and save failing YAML
  coverage  Show the runtime evidence for each operation
  sync      Review generated YAML changes alongside hand edits
  pack      Package one failed scenario with its expected result and fixture
  replay    Reproduce a portable case on another app instance
  mutate    Measure which interaction scenarios detect injected browser faults
  minimize  Reduce a failing route to a verified replayable YAML
  overview  Map of the app: one line per page (forms, actions, scenarios)
  inspect   Fields, buttons and selectors of one page, for writing scenarios
  validate  Validate configuration before capture
  init    Create a starter loupe.yaml config file in the current directory
  check   Capture routes (or multi-site targets:) in parallel, run DOM audits, and render a Contact Sheet PNG
  watch   Periodically patrol one or more servers and alert via Webhook / OS notification on issues
  diff    Compare two capture directories and render a red-highlighted diff sheet
  report  Generate a single self-contained HTML acceptance report (printable to PDF)
  mcp     Start a stdio MCP server (check, overview, inspect, steps, try, save, diff)
  stop    Stop the warm background Chrome daemon
  version Print Loupe version

Examples:
  loupe check --url http://localhost:8000/admin
  loupe check --config servers.yaml
  loupe watch --config servers.yaml --interval 10m --webhook https://hooks.slack.com/...
  loupe diff --base .loupe/before --cur .loupe/after`)
}

type multiFlag []string

func (m *multiFlag) String() string { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}

func runValidate(args []string) error {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	path := fs.String("config", "", "Loupe YAML or JSON config file (auto-detected if omitted)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("use --config PATH to select a config file")
	}
	name, warnings, err := config.ValidateWithWarnings(*path)
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "loupe: warning: %s\n", w)
	}
	if err == nil {
		fmt.Printf("Valid configuration: %s\n", name)
	}
	return err
}

func runInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	var (
		path  string
		force bool
	)
	fs.StringVar(&path, "out", "loupe.yaml", "Config file path")
	fs.BoolVar(&force, "force", false, "Overwrite existing file")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if err := config.WriteSample(path, force); err != nil {
		return err
	}
	fmt.Printf("Created %s\n", path)
	return nil
}

func runCheck(args []string) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	var (
		opts        audit.Options
		configPath  string
		routes      string
		fresh       bool
		baselineDir string
		failOnDiff  float64
		headers     multiFlag
		cookies     multiFlag
		looks       bool
		jsonOut     bool
	)
	fs.StringVar(&configPath, "config", "", "Path to loupe.yaml / loupe.json (auto-detected if omitted)")
	fs.BoolVar(&jsonOut, "json", false, "Print the full JSON report to stdout instead of the summary")
	fs.StringVar(&opts.BaseURL, "url", "", "Base URL to inspect (or set url in loupe.yaml)")
	fs.StringVar(&opts.OutDir, "out", ".loupe/latest", "Output directory")
	fs.StringVar(&opts.Cmd, "cmd", "", "Optional local command to start the app before capture")
	fs.StringVar(&opts.ManifestURL, "manifest", "", "Optional explicit Loupe manifest URL")
	fs.StringVar(&opts.Resource, "resource", "", "Target resource slug (empty = auto-discover)")
	fs.BoolVar(&opts.All, "all", false, "Capture all routes from manifest or sidebar, in every enabled variant")
	fs.BoolVar(&opts.KeyScreensOnly, "key-screens-only", false, "With --all, keep dark/mobile/RTL variants to key screens (dashboard, resource index) only")
	fs.BoolVar(&looks, "looks", false, "Run the looks checks (clipped, offscreen, locales, ...); --looks=false turns them off even when looks: is configured")
	fs.BoolVar(&opts.KeepLooksBaseline, "keep-looks-baseline", false, "Never lower the looks baseline file after a passing run")
	fs.BoolVar(&opts.UpdateLooksBaseline, "update-looks-baseline", false, "Rewrite the looks baseline with the counts of the variants that ran (implies looks)")
	fs.BoolVar(&opts.Affected, "affected", false, "Capture changed, untested, or previously failed manifest routes")
	fs.BoolVar(&opts.AutoInputs, "auto-inputs", true, "Test discovered editable fields in an isolated offline replay")
	fs.BoolVar(&opts.Probe, "probe", false, "Probe editable canvases and grids: Esc cancels typing and drags, context menus close and give focus back (changes the page, runs last)")
	fs.BoolVar(&opts.ProbeCommit, "probe-commit", false, "With --probe, also type a value, commit it with Enter and undo it (changes the data the page shows)")
	fs.BoolVar(&opts.ReadOnly, "read-only", false, "Production safety guard: block POST/PUT/PATCH/DELETE requests during capture")
	fs.BoolVar(&opts.SessionCache, "session-cache", true, "Cache login session cookies in .loupe/sessions/ (0600)")
	fs.BoolVar(&opts.Snapshots, "snapshots", false, "Always save MHTML DOM snapshots (default: saved on FAIL and on the first 20 WARN shots of a run)")
	fs.BoolVar(&opts.Filmstrip, "filmstrip", false, "Capture a thumbnail after every interaction step")
	fs.StringVar(&opts.ViewerURL, "viewer-url", "", "Override Loupe Pro viewer ingest URL (default http://127.0.0.1:23518/ingest)")
	fs.IntVar(&opts.TLSWarnDays, "tls-warn-days", 14, "Warn when HTTPS certificate expires within N days")
	fs.IntVar(&opts.MaxTTFBMs, "max-ttfb-ms", 0, "Warn when page TTFB exceeds N milliseconds (0 = disabled)")
	fs.StringVar(&baselineDir, "baseline", "", "Optional baseline directory to diff against after capture")
	fs.Float64Var(&failOnDiff, "fail-on-diff", 0, "Exit non-zero on added/missing shots or if any shot differs from --baseline by >= N% (e.g. 1.0)")
	fs.BoolVar(&fresh, "fresh", false, "Launch a fresh Chrome instance instead of reusing the warm daemon")
	fs.StringVar(&opts.Persona, "persona", "", "Persona name from manifest (or 'all')")
	fs.StringVar(&routes, "routes", "", "Comma-separated explicit routes (disables auto-discovery)")
	fs.IntVar(&opts.Concurrency, "concurrency", 8, "Parallel browser tabs")
	fs.BoolVar(&opts.Dark, "dark", true, "Include dark mode variant")
	fs.BoolVar(&opts.Mobile, "mobile", true, "Include mobile viewport variant")
	fs.BoolVar(&opts.RTL, "rtl", false, "Include RTL layout variant")
	fs.IntVar(&opts.WaitMs, "wait-ms", 0, "Optional extra wait milliseconds after smart stability wait")
	fs.IntVar(&opts.TimeoutSec, "timeout", 60, "Overall timeout in seconds")
	fs.StringVar(&opts.LoginURL, "login-url", "", "Optional login page URL (default <url>/login)")
	fs.StringVar(&opts.Email, "email", "", "Optional login email")
	fs.StringVar(&opts.Password, "password", "", "Optional login password")
	fs.Var(&headers, "header", "Extra HTTP header (Key:Value), repeatable")
	fs.Var(&cookies, "cookie", "Cookie to inject (name=value), repeatable")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	setFlags := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })

	cfg, loadedPath, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	cfg.ApplyToOptions(&opts, setFlags)
	opts.ReuseBrowser = !fresh
	if setFlags["rtl"] {
		opts.RTLExplicit = true
	}
	if setFlags["looks"] {
		opts.LooksOverride = &looks
	}
	if setFlags["timeout"] {
		opts.TimeoutExplicit = true
	}
	if loadedPath != "" {
		if abs, aerr := filepath.Abs(loadedPath); aerr == nil {
			opts.ConfigPath = abs
		}
	}

	// Multi-target sweep mode when `targets:` is defined in loupe.yaml and --url was not explicitly passed.
	if cfg != nil && len(cfg.Targets) > 0 && !setFlags["url"] {
		for _, flagName := range []string{"routes", "header", "cookie", "baseline", "fail-on-diff"} {
			if setFlags[flagName] {
				return fmt.Errorf("--%s is unsupported with targets: use --url to check one site, or configure routes and credentials per target", flagName)
			}
		}
		resolved := cfg.BuildTargets(opts, setFlags)
		if len(resolved) == 0 {
			return errors.New("targets is configured in config file, but no target has a url")
		}
		targets := make([]watch.Target, 0, len(resolved))
		for _, rt := range resolved {
			targets = append(targets, watch.Target{Name: rt.Name, Options: rt.Options})
		}
		sweepConc := cfg.Watch.Concurrency
		if sweepConc <= 0 {
			sweepConc = 4
		}
		sweep := watch.RunSweep(context.Background(), targets, sweepConc, nil)
		if jsonOut {
			raw, _ := json.MarshalIndent(sweep, "", "  ")
			fmt.Println(string(raw))
		} else {
			fmt.Print(sweepSummary(sweep))
		}
		if sweep.Summary.Fail > 0 || sweep.Summary.Error > 0 {
			os.Exit(2)
		}
		return nil
	}

	if setFlags["fail-on-diff"] && failOnDiff > 0 && baselineDir == "" {
		return errors.New("--fail-on-diff requires --baseline")
	}
	if opts.BaseURL == "" {
		return errors.New("--url is required (or set url / targets in loupe.yaml)")
	}
	if routes != "" {
		for _, r := range strings.Split(routes, ",") {
			if trimmed := strings.TrimSpace(r); trimmed != "" {
				opts.Routes = append(opts.Routes, trimmed)
			}
		}
	}
	if len(headers) > 0 {
		opts.Headers = make(map[string]string, len(headers))
		for _, h := range headers {
			if k, v, ok := strings.Cut(h, ":"); ok {
				opts.Headers[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		}
	}
	for _, ck := range cookies {
		if k, v, ok := strings.Cut(ck, "="); ok {
			opts.Cookies = append(opts.Cookies, audit.CookieSpec{
				Name:  strings.TrimSpace(k),
				Value: strings.TrimSpace(v),
			})
		}
	}

	opts.ReuseBrowser = !fresh
	rep, err := audit.Run(context.Background(), opts)
	if err != nil {
		return err
	}
	diffExceeded := false
	if baselineDir != "" {
		thresh := failOnDiff
		if thresh <= 0 {
			thresh = 0.05
		}
		drep, derr := audit.DiffDirs(baselineDir, opts.OutDir, opts.OutDir+"-diff", thresh)
		if derr != nil {
			return fmt.Errorf("baseline diff: %w", derr)
		}
		rep.VisualDiff = drep
		diffExceeded = drep.FailsAt(failOnDiff)
	}
	if jsonOut {
		raw, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(raw))
	} else {
		fmt.Print(checkSummary(rep, version))
	}
	if rep.Incomplete != "" {
		fmt.Fprintln(os.Stderr, "loupe:", rep.Incomplete)
	}
	if rep.Summary.Fail > 0 || rep.Incomplete != "" || diffExceeded {
		os.Exit(2)
	}
	return nil
}

func runWatch(args []string) error {
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	var (
		opts        audit.Options
		configPath  string
		intervalStr string
		webhook     string
		notifyOS    bool
		notifyOn    string
		targetConc  int
		maxCycles   int
		jsonOut     bool
		fresh       bool
	)
	fs.StringVar(&configPath, "config", "", "Path to loupe.yaml / loupe.json (auto-detected if omitted)")
	fs.StringVar(&opts.BaseURL, "url", "", "Single URL to watch (optional if targets: is set in config)")
	fs.StringVar(&opts.OutDir, "out", ".loupe/watch", "Output directory")
	fs.StringVar(&intervalStr, "interval", "5m", "Check interval (e.g. 30s, 5m, 1h)")
	fs.StringVar(&webhook, "webhook", "", "Slack / Discord / JSON webhook URL for alerts")
	fs.BoolVar(&notifyOS, "notify-os", true, "Show macOS / Linux desktop notification on alerts")
	fs.StringVar(&notifyOn, "notify-on", "fail", "When to notify: fail, warn, or always")
	fs.IntVar(&targetConc, "concurrency", 4, "Parallel targets per sweep")
	fs.IntVar(&maxCycles, "max-cycles", 0, "Stop after N cycles (0 = run until Ctrl+C)")
	fs.BoolVar(&jsonOut, "json", false, "Print full JSON SweepReport after each cycle")
	fs.BoolVar(&opts.ReadOnly, "read-only", true, "Production safety guard (default true in watch mode)")
	fs.BoolVar(&opts.Dark, "dark", false, "Include dark mode variant")
	fs.BoolVar(&opts.Mobile, "mobile", false, "Include mobile viewport variant")
	fs.BoolVar(&opts.Snapshots, "snapshots", false, "Always save MHTML DOM snapshots")
	fs.StringVar(&opts.ViewerURL, "viewer-url", "", "Override Loupe Pro viewer ingest URL")
	fs.IntVar(&opts.TimeoutSec, "timeout", 60, "Per-target timeout in seconds")
	fs.BoolVar(&fresh, "fresh", false, "Launch a fresh Chrome instance instead of reusing the warm daemon")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	setFlags := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })

	cfg, _, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	cfg.ApplyToOptions(&opts, setFlags)
	opts.ReuseBrowser = !fresh

	if cfg != nil {
		if !setFlags["interval"] && cfg.Watch.Interval != "" {
			intervalStr = cfg.Watch.Interval
		}
		if !setFlags["webhook"] && cfg.Watch.Webhook != "" {
			webhook = cfg.Watch.Webhook
		}
		if !setFlags["notify-os"] && cfg.Watch.NotifyOS != nil {
			notifyOS = *cfg.Watch.NotifyOS
		}
		if !setFlags["notify-on"] && cfg.Watch.NotifyOn != "" {
			notifyOn = cfg.Watch.NotifyOn
		}
		if !setFlags["concurrency"] && cfg.Watch.Concurrency > 0 {
			targetConc = cfg.Watch.Concurrency
		}
	}

	interval, err := time.ParseDuration(intervalStr)
	if err != nil || interval <= 0 {
		return fmt.Errorf("invalid --interval %q (example: 30s, 5m, 1h)", intervalStr)
	}

	var targets []watch.Target
	if cfg != nil && len(cfg.Targets) > 0 && !setFlags["url"] {
		for _, rt := range cfg.BuildTargets(opts, setFlags) {
			targets = append(targets, watch.Target{Name: rt.Name, Options: rt.Options})
		}
	} else if opts.BaseURL != "" {
		targets = append(targets, watch.Target{Name: opts.BaseURL, Options: opts})
	} else {
		return errors.New("--url is required (or configure targets: in loupe.yaml)")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fmt.Fprintf(os.Stderr, "Loupe watch started: %d target(s), interval=%s, notify_on=%s\n", len(targets), interval, notifyOn)
	return watch.Run(ctx, watch.Options{
		Targets:     targets,
		Interval:    interval,
		Concurrency: targetConc,
		MaxCycles:   maxCycles,
		Notify: watch.NotifyConfig{
			Webhook:  webhook,
			NotifyOS: notifyOS,
			NotifyOn: notifyOn,
		},
		OnCycle: func(cycle int, sweep *watch.SweepReport) {
			if jsonOut {
				raw, _ := json.MarshalIndent(sweep, "", "  ")
				fmt.Println(string(raw))
				return
			}
			fmt.Printf("[%s] cycle #%d — %s\n", time.Now().Format("15:04:05"), cycle, watch.FormatAlertText(sweep))
		},
		OnAlertErr: func(err error) {
			fmt.Fprintf(os.Stderr, "loupe watch alert error: %v\n", err)
		},
	})
}

func runDiff(args []string) error {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	var (
		baseDir      string
		curDir       string
		outDir       string
		thresholdPct float64
		failOnDiff   float64
	)
	fs.StringVar(&baseDir, "base", "", "Baseline screenshot directory (required)")
	fs.StringVar(&curDir, "cur", "", "Current screenshot directory (required)")
	fs.StringVar(&outDir, "out", "", "Output directory for diff images")
	fs.Float64Var(&thresholdPct, "threshold", 0.05, "Diff percent threshold")
	fs.Float64Var(&failOnDiff, "fail-on-diff", 0, "Exit with code 2 on added/missing shots or if any shot differs by >= N% (e.g. 1.0)")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if baseDir == "" || curDir == "" {
		return errors.New("--base and --cur are required")
	}
	rep, err := audit.DiffDirs(baseDir, curDir, outDir, thresholdPct)
	if err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Println(string(raw))
	if rep.FailsAt(failOnDiff) {
		os.Exit(2)
	}
	return nil
}

func runReport(args []string) error {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	var opts report.Options
	fs.StringVar(&opts.InDir, "in", ".loupe/latest", "Loupe capture directory containing report.json")
	fs.StringVar(&opts.BaseDir, "base", "", "Optional baseline directory to embed Before/After diff images")
	fs.StringVar(&opts.OutPath, "out", "", "Output HTML file path (default <in>/acceptance-report.html)")
	fs.StringVar(&opts.Title, "title", "", "Custom report title")
	fs.StringVar(&opts.Lang, "lang", "ja", "Report language: ja or en")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	outPath, err := report.GenerateHTML(opts)
	if err != nil {
		return err
	}
	fmt.Println(outPath)
	return nil
}
