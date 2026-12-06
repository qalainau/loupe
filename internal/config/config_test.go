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
