package loupetest

import (
	"context"
	"strings"
	"testing"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/cdp"
)

// Options configures an in-process Go visual test via loupetest.Check.
type Options struct {
	OutDir         string
	Resource       string
	All            bool
	Persona        string
	Routes         []string
	Dark           bool
	Mobile         bool
	RTL            bool
	Headers        map[string]string
	SkipIfNoChrome bool
	FailOnWarn     bool
}

// Check runs Loupe against targetURL inside `go test ./...` and fails t on visual/runtime errors.
func Check(t testing.TB, targetURL string, opts Options) *audit.Report {
	t.Helper()
	if opts.SkipIfNoChrome {
		if _, err := cdp.FindChrome(); err != nil {
			t.Skipf("loupetest skipped: %v", err)
		}
	}
	outDir := opts.OutDir
	if outDir == "" {
		outDir = t.TempDir()
	}
	rep, err := audit.Run(context.Background(), audit.Options{
		BaseURL:  targetURL,
		OutDir:   outDir,
		Resource: opts.Resource,
		All:      opts.All,
		Persona:  opts.Persona,
		Routes:   opts.Routes,
		Dark:     opts.Dark,
		Mobile:   opts.Mobile,
		RTL:      opts.RTL,
		Headers:  opts.Headers,
	})
	if err != nil {
		t.Fatalf("loupetest: %v", err)
	}
	for _, s := range rep.Shots {
		if s.Status == "FAIL" || (opts.FailOnWarn && s.Status == "WARN") {
			t.Errorf("loupe [%s] %s (%s): %s\n  contact sheet: %s\n  screenshot: %s",
				s.Status, s.Spec.Name, s.Spec.URL, strings.Join(s.Issues, "; "), rep.ContactSheet, s.ImagePath)
		}
	}
	return rep
}
