package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMultiTargetCheckRejectsUnsupportedFlags(t *testing.T) {
	config := filepath.Join(t.TempDir(), "loupe.yaml")
	if err := os.WriteFile(config, []byte("targets:\n  - url: http://localhost:1234\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, value string }{
		{"routes", "/orders"}, {"header", "X-Test:on"}, {"cookie", "name=value"},
		{"baseline", "previous"}, {"fail-on-diff", "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := runCheck([]string{"--config", config, "--" + tc.name, tc.value})
			if err == nil || !strings.Contains(err.Error(), "--"+tc.name+" is unsupported with targets") {
				t.Fatalf("unexpected result: %v", err)
			}
		})
	}
}
