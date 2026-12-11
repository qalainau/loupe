package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/config"
)

const (
	initSteps         = 10
	initKnownFile     = "loupe-known.json"
	initEnvFile       = ".env.loupe"
	agentsStartMarker = "<!-- loupe:start -->"
	agentsEndMarker   = "<!-- loupe:end -->"
	filamentPlugin    = `->plugin(\Loupe\Filament\LoupePlugin::make())`
)

// initOpts are the flags of `loupe init`.
type initOpts struct {
	URL, Framework, Email, Password string
	Install, DryRun, Force          bool
	NoRun, NoAgents, CI             bool
}

// initRunner carries what the steps of `loupe init` need, so tests can replace the network, the shell and the check.
type initRunner struct {
	opts     initOpts
	dir      string
	out      io.Writer
	client   *http.Client
	exec     func(dir, name string, args ...string) error
	lookPath func(string) (string, error)
	check    func(args []string) (*audit.Report, int, error)
	getenv   func(string) string
}

func runInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	var (
		o      initOpts
		sample bool
		path   string
	)
	fs.StringVar(&o.URL, "url", "", "App URL (default: from .env APP_URL or the framework's dev server)")
	fs.StringVar(&o.Framework, "framework", "", "Override detection: filament, laravel, nextjs, nuxt, rails, django, generic")
	fs.BoolVar(&o.Install, "install", false, "Install the framework adapter (composer require, panel registration)")
	fs.StringVar(&o.Email, "email", "", "Login email (or LOUPE_EMAIL); stored in .env.loupe, never in loupe.yaml")
	fs.StringVar(&o.Password, "password", "", "Login password (or LOUPE_PASSWORD); stored in .env.loupe, never in loupe.yaml")
	fs.BoolVar(&o.DryRun, "dry-run", false, "Print what would be done; write and run nothing")
	fs.BoolVar(&o.Force, "force", false, "Overwrite an existing loupe.yaml (and CI workflow)")
	fs.BoolVar(&o.NoRun, "no-run", false, "Skip the first run that records the looks baseline")
	fs.BoolVar(&o.NoAgents, "no-agents", false, "Do not add the Loupe section to AGENTS.md / CLAUDE.md")
	fs.BoolVar(&o.CI, "ci", false, "Also write .github/workflows/loupe.yml")
	fs.BoolVar(&sample, "sample", false, "Only write a starter loupe.yaml (the old behavior of init)")
	fs.StringVar(&path, "out", "loupe.yaml", "With --sample: config file path")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("init takes no arguments (see loupe init -h)")
	}
	if sample {
		if err := config.WriteSample(path, o.Force); err != nil {
			return err
		}
		fmt.Printf("Created %s\n", path)
		return nil
	}
	switch o.Framework {
	case "", "filament", "laravel", "nextjs", "nuxt", "rails", "django", "generic":
	default:
		return fmt.Errorf("unknown --framework %q (filament, laravel, nextjs, nuxt, rails, django, generic)", o.Framework)
	}
	r := &initRunner{
		opts:     o,
		dir:      ".",
		out:      os.Stdout,
		client:   &http.Client{Timeout: 3 * time.Second},
		lookPath: exec.LookPath,
		getenv:   os.Getenv,
		exec: func(dir, name string, args ...string) error {
			// Output is kept and shown only when the command fails (composer prints pages of progress).
			var buf bytes.Buffer
			cmd := exec.Command(name, args...)
			cmd.Dir = dir
			cmd.Stdout, cmd.Stderr = &buf, &buf
			if err := cmd.Run(); err != nil {
				lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
				if len(lines) > 20 {
					lines = lines[len(lines)-20:]
				}
				return fmt.Errorf("%w\n%s", err, strings.Join(lines, "\n"))
			}
			return nil
		},
		check: runCheckCode,
	}
	return r.run()
}

// ---- detection ---------------------------------------------------------------------------------------------------

type composerFile struct {
	Require    map[string]json.RawMessage `json:"require"`
	RequireDev map[string]json.RawMessage `json:"require-dev"`
}

func readComposer(dir string) *composerFile {
	raw, err := os.ReadFile(filepath.Join(dir, "composer.json"))
	if err != nil {
		return nil
	}
	var c composerFile
	if json.Unmarshal(raw, &c) != nil {
		return nil
	}
	return &c
}

func (c *composerFile) has(pkg string) bool {
	if c == nil {
		return false
	}
	_, a := c.Require[pkg]
	_, b := c.RequireDev[pkg]
	return a || b
}

// detectFramework looks at the project files in dir. It returns the framework name and the evidence for it.
func detectFramework(dir string) (string, string) {
	if c := readComposer(dir); c != nil {
		if c.has("filament/filament") {
			return "filament", "composer.json requires filament/filament"
		}
		if c.has("laravel/framework") {
			return "laravel", "composer.json requires laravel/framework"
		}
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
		var p struct {
			Dependencies map[string]json.RawMessage `json:"dependencies"`
		}
		if json.Unmarshal(raw, &p) == nil {
			if _, ok := p.Dependencies["next"]; ok {
				return "nextjs", "package.json depends on next"
			}
			if _, ok := p.Dependencies["nuxt"]; ok {
				return "nuxt", "package.json depends on nuxt"
			}
		}
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "Gemfile")); err == nil {
		if regexp.MustCompile(`(?m)^\s*gem\s+['"]rails['"]`).Match(raw) {
			return "rails", "Gemfile has rails"
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "manage.py")); err == nil {
		return "django", "manage.py found"
	}
	return "generic", "no known framework found"
}

var panelPathRe = regexp.MustCompile(`->path\(\s*['"]([^'"]*)['"]\s*\)`)

// filamentPanelPath returns the URL path of the default panel (the one with ->default(), else the first one). A panel
// without ->path() lives at the root.
func filamentPanelPath(dir string) string {
	files, _ := filepath.Glob(filepath.Join(dir, "app", "Providers", "Filament", "*PanelProvider.php"))
	sort.Strings(files)
	first, found := "", false
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		src := string(raw)
		p := ""
		if m := panelPathRe.FindStringSubmatch(src); m != nil {
			p = m[1]
		}
		if strings.Contains(src, "->default()") {
			return p
		}
		if !found {
			first, found = p, true
		}
	}
	return first
}

func dotEnvValue(dir, key string) string {
	raw, err := os.ReadFile(filepath.Join(dir, ".env"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if k, v, ok := strings.Cut(line, "="); ok && strings.TrimSpace(k) == key {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return ""
}

// defaultURL is the URL the app most likely listens on, and where that came from.
func (r *initRunner) defaultURL(fw string) (string, string) {
	switch fw {
	case "filament", "laravel":
		base, from := dotEnvValue(r.dir, "APP_URL"), ".env APP_URL"
		if base == "" {
			base, from = "http://127.0.0.1:8000", "Laravel default"
		}
		base = strings.TrimRight(base, "/")
		if fw == "filament" {
			if p := strings.Trim(filamentPanelPath(r.dir), "/"); p != "" {
				return base + "/" + p, from + " + panel path"
			}
		}
		return base, from
	case "nextjs", "nuxt", "rails":
		return "http://localhost:3000", "framework default"
	case "django":
		return "http://127.0.0.1:8000", "framework default"
	}
	return "http://localhost:8000", "no framework default; pass --url"
}

func startExample(fw string) string {
	switch fw {
	case "filament", "laravel":
		return "php artisan serve"
	case "nextjs", "nuxt":
		return "npm run dev"
	case "rails":
		return "bin/rails server"
	case "django":
		return "python manage.py runserver"
	}
	return "your app's dev server"
}

// ---- the steps ---------------------------------------------------------------------------------------------------

func (r *initRunner) say(n int, title, format string, a ...any) {
	fmt.Fprintf(r.out, "[%d/%d] %-14s %s\n", n, initSteps, title, fmt.Sprintf(format, a...))
}

func (r *initRunner) note(format string, a ...any) {
	fmt.Fprintf(r.out, "       %s\n", fmt.Sprintf(format, a...))
}

func (r *initRunner) path(name string) string { return filepath.Join(r.dir, name) }

func (r *initRunner) run() error {
	o := r.opts
	if o.DryRun {
		fmt.Fprintln(r.out, "Dry run: nothing will be written or executed.")
	}

	// 1. framework
	fw, why := detectFramework(r.dir)
	if o.Framework != "" {
		fw, why = o.Framework, "--framework"
	}
	r.say(1, "framework", "%s (%s)", fw, why)

	// 2. URL
	appURL, from := o.URL, "--url"
	if appURL == "" {
		appURL, from = r.defaultURL(fw)
	}
	appURL = strings.TrimRight(appURL, "/")
	reachable := false
	if resp, err := r.client.Get(appURL); err == nil {
		resp.Body.Close()
		reachable = true
		r.say(2, "app url", "%s (%s) ok, the app answers", appURL, from)
	} else {
		r.say(2, "app url", "%s (%s) is not reachable", appURL, from)
		r.note("Start your app, then run \"loupe init\" again. For example:")
		r.note("  %s", startExample(fw))
		r.note("If it listens somewhere else, pass --url.")
		if !o.DryRun {
			return fmt.Errorf("the app does not answer at %s", appURL)
		}
	}

	// 3. adapter
	if err := r.stepAdapter(fw, appURL, reachable); err != nil {
		return err
	}

	// 4. login
	needLogin, loginURL, err := r.stepLogin(appURL, reachable)
	if err != nil {
		return err
	}

	// 5. loupe.yaml
	if err := r.stepConfig(appURL, needLogin, loginURL); err != nil {
		return err
	}

	// 6. .gitignore
	r.stepGitignore()

	// 7. first run
	if err := r.stepFirstRun(); err != nil {
		return err
	}

	// 8. agents
	r.stepAgents()

	// 9. CI
	r.stepCI(fw, needLogin)

	// 10. next
	r.stepNext()
	return nil
}

func (r *initRunner) manifestOK(appURL string) bool {
	resp, err := r.client.Get(strings.TrimRight(appURL, "/") + "/_loupe/manifest.json")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return json.Valid(raw)
}

type adapterInfo struct{ install, register string }

var adapters = map[string]adapterInfo{
	"filament": {"composer require --dev qalainau/loupe-filament", `->plugin(\Loupe\Filament\LoupePlugin::make())   (in each app/Providers/Filament/*PanelProvider.php)`},
	"laravel":  {"composer require --dev qalainau/loupe-laravel", "(auto-discovered, nothing to register)"},
	"nextjs":   {"npm install -D loupe-next", "export const GET = createLoupeManifestHandler()   (app/_loupe/manifest.json/route.ts)"},
	"nuxt":     {"npm install -D loupe-nuxt", "export default defineEventHandler(createLoupeNuxtHandler())   (server/routes/_loupe/manifest.json.get.ts)"},
	"rails":    {`gem "loupe-rails", group: [:development, :test]`, `mount Loupe::Rails::Engine => "/_loupe"   (config/routes.rb)`},
	"django":   {"pip install loupe-django", `path("_loupe/", include("loupe_django.urls"))   (urls.py)`},
}

func (r *initRunner) stepAdapter(fw, appURL string, reachable bool) error {
	const n, title = 3, "adapter"
	if !reachable {
		r.say(n, title, "skipped (app not reachable in this dry run)")
		return nil
	}
	if r.manifestOK(appURL) {
		r.say(n, title, "ok, %s/_loupe/manifest.json answers", appURL)
		return nil
	}
	info, known := adapters[fw]
	if !known {
		r.say(n, title, "none needed, continuing with sidebar discovery (no /_loupe/manifest.json)")
		return nil
	}
	r.say(n, title, "no manifest at %s/_loupe/manifest.json", appURL)
	if !r.opts.Install {
		r.note("To add the adapter:")
		r.note("  %s", info.install)
		r.note("  %s", info.register)
		if fw == "filament" || fw == "laravel" {
			r.note("or run \"loupe init --install\" to do it for you.")
		}
		return nil
	}
	if fw != "filament" && fw != "laravel" {
		r.note("--install only works for filament and laravel; %s is manual. Steps above.", fw)
		return nil
	}
	pkg := "qalainau/loupe-" + fw
	if r.opts.DryRun {
		r.note("would run: composer require --dev %s", pkg)
		if fw == "filament" {
			r.patchProviders()
		}
		return nil
	}
	if c := readComposer(r.dir); c.has(pkg) {
		r.note("composer: ok (%s is already in composer.json)", pkg)
	} else {
		if _, err := r.lookPath("composer"); err != nil {
			return errors.New("composer is not on PATH; install it or add the adapter by hand (see above)")
		}
		r.note("running: composer require --dev %s (can take a minute)", pkg)
		if err := r.exec(r.dir, "composer", "require", "--dev", "--no-interaction", "--no-ansi", pkg); err != nil {
			return fmt.Errorf("composer require failed: %w (fix the error above, then run \"loupe init --install\" again)", err)
		}
	}
	if fw == "filament" {
		r.patchProviders()
	}
	if r.manifestOK(appURL) {
		r.note("ok, the manifest answers now")
		return nil
	}
	r.note("The manifest still answers nothing. Try: php artisan optimize:clear, and restart the server.")
	r.note("Continuing without the adapter; run \"loupe init\" again once it answers to pick up its defaults.")
	return nil
}

// patchProviders registers the plugin in every Filament panel provider.
func (r *initRunner) patchProviders() {
	files, _ := filepath.Glob(filepath.Join(r.dir, "app", "Providers", "Filament", "*PanelProvider.php"))
	sort.Strings(files)
	if len(files) == 0 {
		r.note("warning: no app/Providers/Filament/*PanelProvider.php found; add %s to your panel by hand", filamentPlugin)
		return
	}
	for _, f := range files {
		rel, _ := filepath.Rel(r.dir, f)
		raw, err := os.ReadFile(f)
		if err != nil {
			r.note("warning: cannot read %s: %v", rel, err)
			continue
		}
		patched, status := patchPanelProvider(string(raw))
		switch status {
		case "already":
			r.note("%s: ok (plugin already registered)", rel)
		case "patched":
			if r.opts.DryRun {
				r.note("%s: would add  %s", rel, filamentPlugin)
				continue
			}
			if err := os.WriteFile(f, []byte(patched), 0o644); err != nil {
				r.note("warning: cannot write %s: %v", rel, err)
				continue
			}
			r.note("%s: added  %s", rel, filamentPlugin)
		default:
			r.note("warning: %s: could not find a place to add the plugin; add %s after \"return $panel\" yourself", rel, filamentPlugin)
		}
	}
}

var panelChainRe = regexp.MustCompile(`(return\s+\$panel)(\s*)->`)

// patchPanelProvider inserts the Loupe plugin before the first call of the chain after `return $panel`.
// status is "patched", "already" or "unpatchable" (no chain on its own lines).
func patchPanelProvider(src string) (string, string) {
	if strings.Contains(src, "LoupePlugin::make()") {
		return src, "already"
	}
	loc := panelChainRe.FindStringSubmatchIndex(src)
	if loc == nil {
		return src, "unpatchable"
	}
	ws := src[loc[4]:loc[5]]
	if !strings.Contains(ws, "\n") {
		return src, "unpatchable"
	}
	insertAt := loc[5] // just before "->"
	return src[:insertAt] + filamentPlugin + ws + src[insertAt:], "patched"
}

var passwordFieldRe = regexp.MustCompile(`(?i)<input[^>]+type\s*=\s*["']?password`)

// needsLogin opens the app like a visitor and reports whether it lands on a login screen.
func (r *initRunner) needsLogin(appURL string) (bool, string) {
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Timeout: 5 * time.Second, Jar: jar, Transport: r.client.Transport}
	resp, err := c.Get(appURL)
	if err != nil {
		return false, ""
	}
	defer resp.Body.Close()
	final := resp.Request.URL
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode == http.StatusUnauthorized ||
		strings.Contains(strings.ToLower(final.Path), "login") || passwordFieldRe.Match(body) {
		return true, final.String()
	}
	return false, ""
}

func (r *initRunner) stepLogin(appURL string, reachable bool) (bool, string, error) {
	const n, title = 4, "login"
	if !reachable {
		r.say(n, title, "skipped (app not reachable in this dry run)")
		return false, "", nil
	}
	need, final := r.needsLogin(appURL)
	if !need {
		r.say(n, title, "ok, no login needed")
		return false, "", nil
	}
	email, pass := r.opts.Email, r.opts.Password
	if email == "" {
		email = r.getenv("LOUPE_EMAIL")
	}
	if pass == "" {
		pass = r.getenv("LOUPE_PASSWORD")
	}
	have := config.ReadEnvFile(r.path(initEnvFile))
	switch {
	case email != "" && pass != "":
		if have["LOUPE_EMAIL"] == email && have["LOUPE_PASSWORD"] == pass {
			r.say(n, title, "ok, login required; %s already holds the credentials", initEnvFile)
			return true, final, nil
		}
		if strings.ContainsAny(pass+email, "'\r\n") {
			r.note("warning: a ' or a line break in the email or password does not survive loupe.yaml; edit it by hand")
		}
		if r.opts.DryRun {
			r.say(n, title, "login required; would write %s (mode 0600) with LOUPE_EMAIL and LOUPE_PASSWORD", initEnvFile)
			return true, final, nil
		}
		if err := writeEnvFile(r.path(initEnvFile), map[string]string{"LOUPE_EMAIL": email, "LOUPE_PASSWORD": pass}); err != nil {
			return false, "", err
		}
		r.say(n, title, "login required; wrote the credentials to %s (mode 0600, not in loupe.yaml)", initEnvFile)
	case have["LOUPE_EMAIL"] != "" && have["LOUPE_PASSWORD"] != "":
		r.say(n, title, "ok, login required; using the credentials in %s", initEnvFile)
	case r.configHasCredentials():
		r.say(n, title, "ok, login required; using the credentials in loupe.yaml")
	default:
		r.say(n, title, "login required (%s)", final)
		r.note("Run again with credentials:")
		r.note("  LOUPE_EMAIL=you@example.com LOUPE_PASSWORD=... loupe init")
		if !r.opts.DryRun {
			return false, "", errors.New("the app needs a login and no credentials were given")
		}
	}
	return true, final, nil
}

func (r *initRunner) configHasCredentials() bool {
	p := ""
	for _, name := range config.DefaultNames {
		if _, err := os.Stat(r.path(name)); err == nil {
			p = r.path(name)
			break
		}
	}
	if p == "" {
		return false
	}
	cfg, _, err := config.Load(p)
	return err == nil && cfg != nil && cfg.Email != "" && cfg.Password != ""
}

// writeEnvFile sets keys in a dotenv file (created 0600), keeping its other lines.
func writeEnvFile(path string, set map[string]string) error {
	var lines []string
	if raw, err := os.ReadFile(path); err == nil {
		for _, l := range strings.Split(strings.TrimRight(string(raw), "\n"), "\n") {
			k, _, ok := strings.Cut(l, "=")
			if _, replaced := set[strings.TrimSpace(k)]; ok && replaced {
				continue
			}
			if l != "" || len(lines) > 0 {
				lines = append(lines, l)
			}
		}
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		lines = append(lines, k+"="+set[k])
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

func (r *initRunner) existingConfig() string {
	for _, name := range config.DefaultNames {
		if _, err := os.Stat(r.path(name)); err == nil {
			return name
		}
	}
	return ""
}

func (r *initRunner) stepConfig(appURL string, needLogin bool, loginURL string) error {
	const n, title = 5, "loupe.yaml"
	if existing := r.existingConfig(); existing != "" && !r.opts.Force {
		r.say(n, title, "ok (exists) %s, left as it is", existing)
		return nil
	}
	var b strings.Builder
	b.WriteString("# Written by \"loupe init\". \"loupe check\" reads this file.\n")
	fmt.Fprintf(&b, "url: %s\n", appURL)
	if needLogin {
		if loginURL != "" && strings.TrimRight(loginURL, "/") != appURL+"/login" {
			fmt.Fprintf(&b, "login_url: %s\n", loginURL)
		}
		b.WriteString("# Credentials come from the environment or from " + initEnvFile + " (not committed).\n")
		b.WriteString("email: '${LOUPE_EMAIL}'\npassword: '${LOUPE_PASSWORD}'\n")
	}
	b.WriteString("all: true\n")
	b.WriteString("# A full run of a big admin panel takes about a minute; the default limit is 60 s.\n")
	b.WriteString("timeout_sec: 300\n")
	b.WriteString("# Tests the editing rules of editable grids and draggable items (Esc cancels, undo works, menus close).\n")
	b.WriteString("probe: true\n\n")
	b.WriteString("looks:\n")
	b.WriteString("  # Viewports, locales and personas come from the adapter's manifest (/_loupe/manifest.json).\n")
	b.WriteString("  # To change them, set viewports:, locales:, ... here; see the README (Looks checks).\n")
	fmt.Fprintf(&b, "  baseline: %s\n", initKnownFile)
	if r.opts.DryRun {
		r.say(n, title, "would write loupe.yaml (url, all: true, probe: true, looks.baseline: %s)", initKnownFile)
		return nil
	}
	if err := os.WriteFile(r.path("loupe.yaml"), []byte(b.String()), 0o644); err != nil {
		return err
	}
	r.say(n, title, "wrote loupe.yaml (url, all: true, probe: true, looks.baseline: %s)", initKnownFile)
	return nil
}

// addLines appends the lines of want that file does not have yet. It reports which ones it added.
func addMissingLines(content string, want []string, same func(line, want string) bool) (string, []string) {
	have := strings.Split(content, "\n")
	var added []string
	for _, w := range want {
		found := false
		for _, l := range have {
			if same(strings.TrimSpace(l), w) {
				found = true
				break
			}
		}
		if !found {
			added = append(added, w)
		}
	}
	if len(added) == 0 {
		return content, nil
	}
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	return content + strings.Join(added, "\n") + "\n", added
}

func (r *initRunner) stepGitignore() {
	const n, title = 6, ".gitignore"
	raw, _ := os.ReadFile(r.path(".gitignore"))
	updated, added := addMissingLines(string(raw), []string{".loupe/", initEnvFile}, func(line, want string) bool {
		return strings.TrimPrefix(strings.TrimSuffix(line, "/"), "/") == strings.TrimSuffix(want, "/")
	})
	if len(added) == 0 {
		r.say(n, title, "ok, already ignores .loupe/ and %s", initEnvFile)
		return
	}
	if r.opts.DryRun {
		r.say(n, title, "would add %s", strings.Join(added, ", "))
		return
	}
	if err := os.WriteFile(r.path(".gitignore"), []byte(updated), 0o644); err != nil {
		r.say(n, title, "warning: cannot write .gitignore: %v", err)
		return
	}
	r.say(n, title, "added %s", strings.Join(added, ", "))
}

var baselineNoteRe = regexp.MustCompile(`baseline written to (\S+) \(`)

func (r *initRunner) stepFirstRun() error {
	const n, title = 7, "first run"
	switch {
	case r.opts.NoRun:
		r.say(n, title, "skipped (--no-run)")
		return nil
	case r.opts.DryRun:
		r.say(n, title, "would run: loupe check --update-looks-baseline")
		return nil
	}
	r.say(n, title, "running: loupe check --update-looks-baseline (this takes a while)")
	rep, _, err := r.check([]string{"--update-looks-baseline"})
	if err != nil {
		return fmt.Errorf("first run failed: %w", err)
	}
	if rep == nil {
		return nil
	}
	known, path := 0, initKnownFile
	for _, note := range rep.LooksNotes {
		if m := baselineNoteRe.FindStringSubmatch(note); m != nil {
			path = m[1]
		}
	}
	if raw, rerr := os.ReadFile(r.path(path)); rerr == nil {
		counts := map[string]int{}
		if json.Unmarshal(raw, &counts) == nil {
			for _, c := range counts {
				known += c
			}
		}
	}
	fmt.Fprintf(r.out, "Recorded %d known findings in %s. From now on \"loupe check\" fails only on new ones.\n", known, path)
	if rep.Summary.Fail > 0 || rep.Incomplete != "" {
		fmt.Fprintf(r.out, "%d shots failed for reasons other than looks (login, HTTP errors, JS exceptions, ...). Those are not recorded:\n", rep.Summary.Fail)
		fmt.Fprintln(r.out, "fix them, or list the routes under skip: (with a reason) in loupe.yaml, then run \"loupe check\".")
	}
	return nil
}

func agentsSection() string {
	return agentsStartMarker + `
## Loupe visual checks
- After changing any UI, run ` + "`loupe check`" + ` and read the summary it prints.
- If it fails, read the FAIL lines and open the Contact Sheet (` + "`.loupe/latest/contact-sheet.png`" + `) before editing.
- To accept findings on purpose, run ` + "`loupe check --update-looks-baseline`" + ` and commit loupe-known.json.
- To check one page only: ` + "`loupe check --routes /path`" + `.
` + agentsEndMarker + "\n"
}

// withAgentsSection adds the Loupe section at the end of content, or replaces the one between the markers.
func withAgentsSection(content string) string {
	section := agentsSection()
	if s := strings.Index(content, agentsStartMarker); s >= 0 {
		if e := strings.Index(content[s:], agentsEndMarker); e >= 0 {
			end := s + e + len(agentsEndMarker)
			return content[:s] + strings.TrimSuffix(section, "\n") + content[end:]
		}
	}
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	if content != "" {
		content += "\n"
	}
	return content + section
}

func (r *initRunner) stepAgents() {
	const n, title = 8, "agents"
	if r.opts.NoAgents {
		r.say(n, title, "skipped (--no-agents)")
		return
	}
	var targets []string
	for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
		if _, err := os.Stat(r.path(name)); err == nil {
			targets = append(targets, name)
		}
	}
	if len(targets) == 0 {
		targets = []string{"AGENTS.md"}
	}
	for _, name := range targets {
		raw, _ := os.ReadFile(r.path(name))
		updated := withAgentsSection(string(raw))
		switch {
		case updated == string(raw):
			r.say(n, title, "ok, %s already has the Loupe section", name)
		case r.opts.DryRun:
			r.say(n, title, "would add the Loupe section to %s", name)
		default:
			if err := os.WriteFile(r.path(name), []byte(updated), 0o644); err != nil {
				r.say(n, title, "warning: cannot write %s: %v", name, err)
				continue
			}
			r.say(n, title, "added the Loupe section to %s", name)
		}
	}
}

func (r *initRunner) stepCI(fw string, needLogin bool) {
	const n, title = 9, "ci"
	if !r.opts.CI {
		r.say(n, title, "skipped (use --ci to write .github/workflows/loupe.yml)")
		return
	}
	rel := filepath.Join(".github", "workflows", "loupe.yml")
	if _, err := os.Stat(r.path(rel)); err == nil && !r.opts.Force {
		r.say(n, title, "ok (exists) %s", rel)
		return
	}
	if r.opts.DryRun {
		r.say(n, title, "would write %s", rel)
		return
	}
	if err := os.MkdirAll(filepath.Dir(r.path(rel)), 0o755); err != nil {
		r.say(n, title, "warning: %v", err)
		return
	}
	if err := os.WriteFile(r.path(rel), []byte(ciWorkflow(fw, needLogin)), 0o644); err != nil {
		r.say(n, title, "warning: %v", err)
		return
	}
	r.say(n, title, "wrote %s (start your app where it says TODO)", rel)
}

func ciWorkflow(fw string, needLogin bool) string {
	var b strings.Builder
	b.WriteString(`name: loupe
on: [push, pull_request]
jobs:
  loupe:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - name: Install Loupe
        run: |
          curl -fsSL https://raw.githubusercontent.com/qalainau/loupe/main/install.sh | sh
          echo "$HOME/.local/bin" >> "$GITHUB_PATH"
      # TODO: start your app here and wait until it answers at the url in loupe.yaml.
`)
	if fw == "laravel" || fw == "filament" {
		b.WriteString(`      #   - run: composer install --no-interaction && cp .env.example .env && php artisan key:generate
      #   - run: php artisan migrate --seed && (php artisan serve --port=8000 &) && sleep 3
`)
	}
	b.WriteString("      - name: Loupe check\n        run: loupe check\n")
	if needLogin {
		b.WriteString("        env:\n          LOUPE_EMAIL: ${{ secrets.LOUPE_EMAIL }}\n          LOUPE_PASSWORD: ${{ secrets.LOUPE_PASSWORD }}\n")
	}
	b.WriteString(`      - uses: actions/upload-artifact@v4
        if: always()
        with:
          name: loupe
          path: .loupe/latest
`)
	return b.String()
}

func (r *initRunner) stepNext() {
	files := []string{"loupe.yaml"}
	if _, err := os.Stat(r.path(initKnownFile)); err == nil {
		files = append(files, initKnownFile)
	}
	for _, f := range []string{"AGENTS.md", "CLAUDE.md"} {
		if _, err := os.Stat(r.path(f)); err == nil {
			files = append(files, f)
		}
	}
	files = append(files, ".gitignore")
	fmt.Fprintf(r.out, "[%d/%d] next\n", initSteps, initSteps)
	r.note("1. git add %s", strings.Join(files, " "))
	r.note("2. Run \"loupe check\" after every UI change (your AI agent now knows to).")
	r.note("3. To accept a finding on purpose: loupe check --update-looks-baseline")
	if r.opts.DryRun {
		fmt.Fprintln(r.out, "Dry run: nothing was written or executed.")
	}
}
