package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/qalainau/loupe/internal/audit"
)

func TestLoadAndApplyYAML(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "loupe.yaml")
	content := `
url: http://localhost:8080/admin
out_dir: .loupe/custom
concurrency: 6
dark: false
mobile: true
headers:
  X-Test: "1"
routes:
  - name: orders-create
    path: /admin/orders/create
    expect_component: Admin/ResourceCreate
    steps:
      - action: assert_no_overflow
      - action: click
        selector: 'button[type="submit"]'
      - action: snap
        name: validation
`
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, gotPath, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if gotPath != p || cfg.URL != "http://localhost:8080/admin" {
		t.Fatalf("unexpected loaded config: %+v", cfg)
	}

	opts := audit.Options{Dark: true, Mobile: false}
	cfg.ApplyToOptions(&opts, map[string]bool{"concurrency": true})
	if opts.BaseURL != "http://localhost:8080/admin" || opts.Dark != false || opts.Mobile != true {
		t.Fatalf("unexpected applied options: %+v", opts)
	}
	if opts.Concurrency != 0 {
		t.Fatalf("explicitly set concurrency flag should not be overwritten, got %d", opts.Concurrency)
	}
	if opts.Headers["X-Test"] != "1" {
		t.Fatalf("expected header X-Test=1, got %+v", opts.Headers)
	}
	if len(opts.RouteSpecs) != 1 || opts.RouteSpecs[0].Name != "orders-create" || len(opts.RouteSpecs[0].Steps) != 3 {
		t.Fatalf("expected 1 route spec with 3 steps, got %+v", opts.RouteSpecs)
	}
}

func TestLoadLooksSectionAndViewportMedia(t *testing.T) {
	cfg, _, err := Load(filepath.Join("..", "..", "testdata", "examples", "looks.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Looks == nil || cfg.Looks.Scope != `[class*="app-"]` || cfg.Looks.LocaleParam != "lang" || len(cfg.Looks.Allow) != 2 || cfg.Looks.Allow[0].Reason == "" {
		t.Fatalf("looks section not read: %+v", cfg.Looks)
	}
	if got := cfg.Viewports[3].Media["prefers-reduced-motion"]; got != "reduce" {
		t.Fatalf("viewport media: %q", got)
	}
	var opts audit.Options
	cfg.ApplyToOptions(&opts, map[string]bool{})
	if opts.Looks != cfg.Looks || !opts.All || opts.RTLExplicit {
		t.Fatalf("%+v", opts)
	}
	cfg.ApplyToOptions(&opts, map[string]bool{"rtl": true})
	if !opts.RTLExplicit {
		t.Fatal("--rtl must mark rtl as chosen")
	}
	if _, err := Validate(filepath.Join("..", "..", "testdata", "examples", "looks.yaml")); err != nil {
		t.Fatal(err)
	}
}

func TestLoadRoutesAcceptStringAndMap(t *testing.T) {
	dir := t.TempDir()
	yml := filepath.Join(dir, "loupe.yaml")
	if err := os.WriteFile(yml, []byte("url: http://localhost:8080\nroutes:\n  - /shop/products\n  - path: /x\n    name: ex\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	js := filepath.Join(dir, "loupe.json")
	if err := os.WriteFile(js, []byte(`{"url":"http://localhost:8080","routes":["/shop/products",{"path":"/x","name":"ex"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{yml, js} {
		f, _, err := Load(p)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if len(f.Routes) != 2 || f.Routes[0].Path != "/shop/products" || f.Routes[1].Path != "/x" || f.Routes[1].Name != "ex" {
			t.Fatalf("%s: routes = %+v", p, f.Routes)
		}
	}
}
