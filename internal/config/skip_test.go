package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qalainau/loupe/internal/audit"
	"gopkg.in/yaml.v3"
)

func TestSkipValidationWarnsAndIgnoresEntriesWithoutReason(t *testing.T) {
	path := filepath.Join(t.TempDir(), "loupe.yaml")
	raw := "url: http://localhost\nskip:\n  - page: /admin/audit\n    reason: 403 for the default user\n  - page: /admin/impersonate/*\n  - reason: no page\n"
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	_, warnings, err := ValidateWithWarnings(path)
	if err != nil {
		t.Fatalf("a missing reason is a warning, not an error: %v", err)
	}
	joined := strings.Join(warnings, "|")
	if len(warnings) != 2 || !strings.Contains(joined, "skip[1]") || !strings.Contains(joined, "skip[2]") {
		t.Fatalf("warnings: %v", warnings)
	}

	var f File
	if err := yaml.Unmarshal([]byte(raw), &f); err != nil {
		t.Fatal(err)
	}
	var opts audit.Options
	f.ApplyToOptions(&opts, map[string]bool{})
	if len(opts.Skip) != 1 || opts.Skip[0].Page != "/admin/audit" || opts.Skip[0].Reason != "403 for the default user" {
		t.Fatalf("only the complete entry is applied: %v", opts.Skip)
	}
}

func TestModalsWatchWithoutNoneStateWarns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "loupe.yaml")
	raw := "url: http://localhost\nlooks:\n  modals:\n    param: action\n    scope: .m\n    watch: 'window.x = 1'\n"
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	_, warnings, err := ValidateWithWarnings(path)
	if err != nil || len(warnings) != 1 || !strings.Contains(warnings[0], "looks.modals.watch") {
		t.Fatalf("%v %v", warnings, err)
	}
}
