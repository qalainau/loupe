package audit

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/loupe/internal/manifest"
)

// A tab whose main thread never returns (the hung renderer seen on reused tabs) must fail its group with "stopped
// responding" after one retry on a fresh tab, and must not hold up the other routes.
func TestHungPageFailsAndRunContinues(t *testing.T) {
	chromeOrSkip(t)
	oldCall, oldBase, oldItem, oldMin := callTimeout, groupBaseTimeout, groupItemTimeout, groupMinTimeout
	callTimeout, groupBaseTimeout, groupItemTimeout, groupMinTimeout = 3*time.Second, 3*time.Second, 2*time.Second, 6*time.Second
	defer func() { callTimeout, groupBaseTimeout, groupItemTimeout, groupMinTimeout = oldCall, oldBase, oldItem, oldMin }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		script := ""
		if r.URL.Path == "/hang" {
			script = `<script>addEventListener('load', () => setTimeout(() => { while (true) {} }, 100))</script>`
		}
		fmt.Fprint(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>t</title></head><body><h1>Hang test page with enough visible text</h1><p>Filler paragraph so the page is not empty.</p>`+script+`</body></html>`)
	}))
	defer srv.Close()

	started := time.Now()
	rep := runLooksPages(t, Options{
		BaseURL: srv.URL, Dark: true, Concurrency: 1,
		RouteSpecs: []manifest.Route{{Name: "hang", Path: "/hang"}, {Name: "ok", Path: "/ok"}},
	})
	if d := time.Since(started); d > 80*time.Second {
		t.Fatalf("run took %s", d)
	}
	var hung, ok int
	for _, s := range rep.Shots {
		switch {
		case strings.HasPrefix(s.Spec.Name, "hang"):
			hung++
			if s.Status != "FAIL" || !strings.Contains(strings.Join(s.Issues, " "), "page stopped responding") {
				t.Errorf("%s: want FAIL with stopped responding, got %s %v", s.Spec.Name, s.Status, s.Issues)
			}
		case strings.HasPrefix(s.Spec.Name, "ok"):
			ok++
			if s.Status == "FAIL" {
				t.Errorf("%s must not fail: %v", s.Spec.Name, s.Issues)
			}
		}
	}
	if hung == 0 || ok == 0 {
		t.Fatalf("shots missing: hung=%d ok=%d %d total", hung, ok, len(rep.Shots))
	}
}
