package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateNestedConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "loupe.yaml")
	raw := "targets:\n  - url: ${SITE}\n    moblie: true\n    routes:\n      - path: /\n        steps: [{action: clik}]\n    headers: {Authorization: '${LOUPE_TEST_UNSET}'}\n"
	if err := os.WriteFile(filepath.Join(dir, ".env.loupe"), []byte("SITE=http://localhost\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := Validate(path)
	for _, needle := range []string{"moblie", "targets[0].routes[0].steps[0].action", "line 7: environment variable LOUPE_TEST_UNSET"} {
		if err == nil || !strings.Contains(err.Error(), needle) {
			t.Fatalf("missing %q: %v", needle, err)
		}
	}
	good := strings.NewReplacer("moblie", "mobile", "clik", "right_click", "${LOUPE_TEST_UNSET}", "test").Replace(raw)
	if err := os.WriteFile(path, []byte(good), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Validate(path); err != nil {
		t.Fatal(err)
	}
}
