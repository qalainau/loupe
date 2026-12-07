package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/qalainau/loupe/internal/audit"
)

func TestLoadTargetsAndWatchConfig(t *testing.T) {
	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "servers.yaml")
	content := `
read_only: true
dark: false
mobile: true
watch:
  interval: 10m
  webhook: https://hooks.example.com/test
  notify_on: warn
  concurrency: 3
targets:
  - name: prod-lp
    url: https://lp.example.com
    routes:
      - path: /
      - path: /pricing
  - name: prod-admin
    url: https://admin.example.com
    dark: true
    read_only: false
`
	if err := os.WriteFile(yamlPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := Load(yamlPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Watch.Interval != "10m" || cfg.Watch.NotifyOn != "warn" || cfg.Watch.Concurrency != 3 {
		t.Fatalf("unexpected watch config: %+v", cfg.Watch)
	}

	base := audit.Options{OutDir: ".loupe/watch", Dark: true, Mobile: true}
	setFlags := map[string]bool{}
	cfg.ApplyToOptions(&base, setFlags)
	resolved := cfg.BuildTargets(base, setFlags)
	if len(resolved) != 2 {
		t.Fatalf("expected 2 targets, got %d", len(resolved))
	}
	if resolved[0].Name != "prod-lp" || resolved[0].Options.Project != "prod-lp" || !resolved[0].Options.ReadOnly || resolved[0].Options.Dark {
		t.Fatalf("unexpected target[0]: %+v", resolved[0])
	}
	if len(resolved[0].Options.RouteSpecs) != 2 {
		t.Fatalf("expected 2 routes on target[0], got %d", len(resolved[0].Options.RouteSpecs))
	}
	if resolved[1].Name != "prod-admin" || resolved[1].Options.ReadOnly || !resolved[1].Options.Dark {
		t.Fatalf("unexpected target[1]: %+v", resolved[1])
	}
}
