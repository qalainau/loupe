package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/config"
)

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDetectFramework(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"filament", map[string]string{"composer.json": `{"require":{"laravel/framework":"^12","filament/filament":"^5"}}`}, "filament"},
		{"laravel", map[string]string{"composer.json": `{"require":{"laravel/framework":"^12"}}`}, "laravel"},
		{"laravel dev", map[string]string{"composer.json": `{"require-dev":{"laravel/framework":"^12"}}`}, "laravel"},
		{"next", map[string]string{"package.json": `{"dependencies":{"next":"15"}}`}, "nextjs"},
		{"nuxt", map[string]string{"package.json": `{"dependencies":{"nuxt":"4"}}`}, "nuxt"},
		{"rails", map[string]string{"Gemfile": "source 'https://rubygems.org'\ngem \"rails\", \"~> 8\"\n"}, "rails"},
		{"django", map[string]string{"manage.py": "#!/usr/bin/env python\n"}, "django"},
		{"react only", map[string]string{"package.json": `{"dependencies":{"react":"19"}}`}, "generic"},
		{"empty", nil, "generic"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for n, c := range tc.files {
				writeFile(t, dir, n, c)
			}
			if got, _ := detectFramework(dir); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestPatchPanelProvider(t *testing.T) {
	src := "<?php\nclass AdminPanelProvider\n{\n    public function panel(Panel $panel): Panel\n    {\n        return $panel\n            ->default()\n            ->id('admin');\n    }\n}\n"
	got, status := patchPanelProvider(src)
	if status != "patched" {
		t.Fatalf("status %s", status)
	}
	want := "        return $panel\n            ->plugin(\\Loupe\\Filament\\LoupePlugin::make())\n            ->default()\n"
	if !strings.Contains(got, want) {
		t.Fatalf("plugin not inserted before the first call with the next line's indent:\n%s", got)
	}
	again, status := patchPanelProvider(got)
	if status != "already" || again != got {
		t.Fatalf("second patch: %s", status)
	}
	if _, status := patchPanelProvider("<?php\nreturn $panel->default();\n"); status != "unpatchable" {
		t.Fatalf("one-line chain: %s", status)
	}
	if _, status := patchPanelProvider("<?php\nreturn $panel;\n"); status != "unpatchable" {
		t.Fatalf("no chain: %s", status)
	}
}

func TestInitAppendsAreIdempotent(t *testing.T) {
	r := &initRunner{dir: t.TempDir(), out: &bytes.Buffer{}}
	writeFile(t, r.dir, ".gitignore", "vendor\n/.loupe\n")
	writeFile(t, r.dir, "AGENTS.md", "# Project\nSome rules")
	for i := 0; i < 2; i++ {
		r.stepGitignore()
		r.stepAgents()
	}
	gi, _ := os.ReadFile(filepath.Join(r.dir, ".gitignore"))
	if string(gi) != "vendor\n/.loupe\n.env.loupe\n" {
		t.Fatalf(".gitignore:\n%q", gi)
	}
	ag, _ := os.ReadFile(filepath.Join(r.dir, "AGENTS.md"))
	if strings.Count(string(ag), agentsStartMarker) != 1 || !strings.HasPrefix(string(ag), "# Project\nSome rules\n\n"+agentsStartMarker) {
		t.Fatalf("AGENTS.md:\n%s", ag)
	}
	// an old section is replaced in place, text after it stays
	old := "# P\n" + agentsStartMarker + "\nold\n" + agentsEndMarker + "\nafter\n"
	writeFile(t, r.dir, "AGENTS.md", old)
	r.stepAgents()
	ag, _ = os.ReadFile(filepath.Join(r.dir, "AGENTS.md"))
	if strings.Contains(string(ag), "old") || !strings.HasSuffix(string(ag), agentsEndMarker+"\nafter\n") {
		t.Fatalf("section not replaced:\n%s", ag)
	}
	if lines := strings.Count(agentsSection(), "\n"); lines > 10 {
		t.Fatalf("section has %d lines", lines)
	}
	if _, err := os.Stat(filepath.Join(r.dir, "CLAUDE.md")); err == nil {
		t.Fatal("CLAUDE.md must not be created")
	}
}

func TestInitCreatesAgentsWhenNoFileExists(t *testing.T) {
	r := &initRunner{dir: t.TempDir(), out: &bytes.Buffer{}}
	r.stepAgents()
	if _, err := os.Stat(filepath.Join(r.dir, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
}

func TestEnvFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, ".env.loupe")
	writeFile(t, dir, ".env.loupe", "OTHER=1\nLOUPE_EMAIL=old\n")
	if err := writeEnvFile(p, map[string]string{"LOUPE_EMAIL": "a@b.c", "LOUPE_PASSWORD": "pw"}); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(p); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode())
	}
	got := config.ReadEnvFile(p)
	if got["OTHER"] != "1" || got["LOUPE_EMAIL"] != "a@b.c" || got["LOUPE_PASSWORD"] != "pw" {
		t.Fatalf("%v", got)
	}
	t.Cleanup(func() { os.Unsetenv("LOUPE_EMAIL"); os.Unsetenv("LOUPE_PASSWORD"); os.Unsetenv("OTHER") })
	os.Unsetenv("LOUPE_EMAIL")
	t.Setenv("LOUPE_PASSWORD", "from-env")
	config.LoadEnvFile(p)
	if os.Getenv("LOUPE_EMAIL") != "a@b.c" || os.Getenv("LOUPE_PASSWORD") != "from-env" {
		t.Fatalf("env: %q %q", os.Getenv("LOUPE_EMAIL"), os.Getenv("LOUPE_PASSWORD"))
	}
}

// loginApp serves a site whose root redirects to /login.
func loginApp(withManifest bool) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/login", http.StatusFound) })
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<form><input type="password" name="p"></form>`))
	})
	if withManifest {
		mux.HandleFunc("/_loupe/manifest.json", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"routes":[]}`))
		})
	}
	return httptest.NewServer(mux)
}

func newTestRunner(t *testing.T, o initOpts) (*initRunner, *bytes.Buffer, *[]string) {
	t.Helper()
	out := &bytes.Buffer{}
	var ran []string
	r := &initRunner{
		opts: o, dir: t.TempDir(), out: out,
		client:   &http.Client{Timeout: 3 * time.Second},
		lookPath: func(string) (string, error) { return "/bin/true", nil },
		getenv:   func(string) string { return "" },
		exec: func(dir, name string, args ...string) error {
			ran = append(ran, name+" "+strings.Join(args, " "))
			return nil
		},
		check: func(args []string) (*audit.Report, int, error) {
			ran = append(ran, "check "+strings.Join(args, " "))
			return &audit.Report{}, 0, nil
		},
	}
	return r, out, &ran
}

// snapshot lists every file under dir with its content, to prove a run wrote nothing.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	got := map[string]string{}
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			b, _ := os.ReadFile(p)
			got[p] = string(b)
		}
		return nil
	})
	return got
}

func TestInitDryRunWritesAndRunsNothing(t *testing.T) {
	srv := loginApp(false)
	defer srv.Close()
	r, out, ran := newTestRunner(t, initOpts{URL: srv.URL, DryRun: true, Install: true, CI: true, Email: "a@b.c", Password: "pw"})
	writeFile(t, r.dir, "composer.json", `{"require":{"filament/filament":"^5"}}`)
	writeFile(t, r.dir, "app/Providers/Filament/AdminPanelProvider.php", "<?php\nreturn $panel\n    ->id('admin');\n")
	before := snapshot(t, r.dir)
	if err := r.run(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(*ran) != 0 {
		t.Fatalf("dry run executed: %v", *ran)
	}
	if after := snapshot(t, r.dir); len(after) != len(before) {
		t.Fatalf("dry run wrote files: %v", after)
	} else {
		for k, v := range before {
			if after[k] != v {
				t.Fatalf("%s changed", k)
			}
		}
	}
	if !strings.Contains(out.String(), "would") || !strings.Contains(out.String(), "composer require --dev qalainau/loupe-filament") {
		t.Fatalf("dry run did not say what it would do:\n%s", out)
	}
}

func TestInitInstallFilamentAndLoginFlow(t *testing.T) {
	srv := loginApp(false)
	defer srv.Close()
	r, out, ran := newTestRunner(t, initOpts{URL: srv.URL, Install: true, Email: "a@b.c", Password: "pw"})
	writeFile(t, r.dir, "composer.json", `{"require":{"filament/filament":"^5"}}`)
	prov := "app/Providers/Filament/AdminPanelProvider.php"
	r.exec = func(dir, name string, args ...string) error { // composer require records the package
		*ran = append(*ran, name+" "+strings.Join(args, " "))
		writeFile(t, r.dir, "composer.json", `{"require":{"filament/filament":"^5"},"require-dev":{"qalainau/loupe-filament":"^0.3"}}`)
		return nil
	}
	writeFile(t, r.dir, prov, "<?php\nreturn $panel\n    ->id('admin');\n")
	if err := r.run(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := strings.Join(*ran, "|"); got != "composer require --dev --no-interaction --no-ansi qalainau/loupe-filament|check --update-looks-baseline" {
		t.Fatalf("ran %s", got)
	}
	src, _ := os.ReadFile(filepath.Join(r.dir, prov))
	if !strings.Contains(string(src), "->plugin(\\Loupe\\Filament\\LoupePlugin::make())") {
		t.Fatalf("provider not patched:\n%s", src)
	}
	y, _ := os.ReadFile(filepath.Join(r.dir, "loupe.yaml"))
	if strings.Contains(string(y), "pw") || !strings.Contains(string(y), "password: '${LOUPE_PASSWORD}'") || !strings.Contains(string(y), "baseline: loupe-known.json") || !strings.Contains(string(y), "\nprobe: true\n") {
		t.Fatalf("loupe.yaml:\n%s", y)
	}
	env := config.ReadEnvFile(filepath.Join(r.dir, ".env.loupe"))
	if env["LOUPE_PASSWORD"] != "pw" {
		t.Fatalf("env file %v", env)
	}
	// the yaml loads and expands the credentials from .env.loupe
	t.Cleanup(func() { os.Unsetenv("LOUPE_EMAIL"); os.Unsetenv("LOUPE_PASSWORD") })
	os.Unsetenv("LOUPE_EMAIL")
	os.Unsetenv("LOUPE_PASSWORD")
	cfg, _, err := config.Load(filepath.Join(r.dir, "loupe.yaml"))
	if err != nil || cfg.Email != "a@b.c" || cfg.Password != "pw" || !cfg.All || cfg.Looks == nil || cfg.Probe == nil || !*cfg.Probe {
		t.Fatalf("config %+v err %v", cfg, err)
	}

	// second run: nothing new is written and no credentials are needed
	r.opts.Email, r.opts.Password = "", ""
	r.opts.NoRun = true
	*ran = nil
	snapA := snapshot(t, r.dir)
	out.Reset()
	if err := r.run(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := snapshot(t, r.dir); len(got) != len(snapA) {
		t.Fatal("second run created files")
	} else {
		for k, v := range snapA {
			if got[k] != v {
				t.Fatalf("second run changed %s", k)
			}
		}
	}
	if len(*ran) != 0 {
		t.Fatalf("second run executed %v", *ran)
	}
}

func TestInitStopsWhenLoginNeedsCredentials(t *testing.T) {
	srv := loginApp(true)
	defer srv.Close()
	r, out, _ := newTestRunner(t, initOpts{URL: srv.URL})
	err := r.run()
	if err == nil || !strings.Contains(out.String(), "LOUPE_EMAIL=") {
		t.Fatalf("err %v\n%s", err, out)
	}
	if _, serr := os.Stat(filepath.Join(r.dir, "loupe.yaml")); serr == nil {
		t.Fatal("loupe.yaml written before the login was settled")
	}
}

func TestInitStopsWhenAppIsDown(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	r, out, _ := newTestRunner(t, initOpts{URL: url})
	if err := r.run(); err == nil || !strings.Contains(out.String(), "Start your app") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

func TestInitGenericEndToEnd(t *testing.T) {
	if _, err := cdp.FindChrome(); err != nil {
		t.Skip(err)
	}
	t.Setenv("LOUPE_NO_INGEST", "1")
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<!doctype html><html lang="en"><title>Home</title><h1>Hello</h1><p>A plain page with enough text to count as content.</p>`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	dir := t.TempDir()
	t.Chdir(dir)
	if err := runInit([]string{"--url", srv.URL}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"loupe.yaml", ".gitignore", "AGENTS.md"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	// a plain page has no findings, so the baseline file stays absent; a second run must still pass
	rep, code, err := runCheckCode(nil)
	if err != nil || code != 0 || rep == nil || rep.Summary.Fail != 0 {
		t.Fatalf("second check: code %d err %v", code, err)
	}
}

func TestCheckWithoutConfigPointsToInit(t *testing.T) {
	t.Chdir(t.TempDir())
	_, _, err := runCheckCode(nil)
	if err == nil || !strings.Contains(err.Error(), `run "loupe init"`) {
		t.Fatalf("%v", err)
	}
}

func TestCheckLoadsEnvLoupe(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeFile(t, dir, ".env.loupe", "LOUPE_TEST_X=from-file\n")
	t.Cleanup(func() { os.Unsetenv("LOUPE_TEST_X") })
	os.Unsetenv("LOUPE_TEST_X")
	_, _, _ = runCheckCode(nil) // fails on the missing url, after loading the file
	if os.Getenv("LOUPE_TEST_X") != "from-file" {
		t.Fatal(".env.loupe was not loaded into the environment")
	}
}

func TestInitDefaultURL(t *testing.T) {
	r := &initRunner{dir: t.TempDir()}
	writeFile(t, r.dir, ".env", "APP_NAME=x\nAPP_URL=\"http://127.0.0.1:8766/\"\n")
	if got, _ := r.defaultURL("laravel"); got != "http://127.0.0.1:8766" {
		t.Fatalf("laravel: %s", got)
	}
	// a panel without ->path() is at the root; the ->default() panel wins over the first file
	writeFile(t, r.dir, "app/Providers/Filament/AdminPanelProvider.php", "<?php\nreturn $panel->default()->id('admin');\n")
	writeFile(t, r.dir, "app/Providers/Filament/AAppPanelProvider.php", "<?php\nreturn $panel->id('app')->path('app');\n")
	if got, _ := r.defaultURL("filament"); got != "http://127.0.0.1:8766" {
		t.Fatalf("filament root panel: %s", got)
	}
	writeFile(t, r.dir, "app/Providers/Filament/AdminPanelProvider.php", "<?php\nreturn $panel->default()->path('admin');\n")
	if got, _ := r.defaultURL("filament"); got != "http://127.0.0.1:8766/admin" {
		t.Fatalf("filament admin panel: %s", got)
	}
	if got, _ := r.defaultURL("django"); got != "http://127.0.0.1:8000" {
		t.Fatalf("django: %s", got)
	}
	if got, _ := r.defaultURL("nextjs"); got != "http://localhost:3000" {
		t.Fatalf("nextjs: %s", got)
	}
}
