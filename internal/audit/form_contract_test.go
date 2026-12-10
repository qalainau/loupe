package audit

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

func TestReadOnlyActionContracts(t *testing.T) {
	if _, err := cdp.FindChrome(); err != nil {
		t.Skip(err)
	}
	var visited atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mutate":
			visited.Store(true)
		case "/denied":
			w.WriteHeader(403)
			fmt.Fprint(w, "Forbidden")
		case "/poll":
			w.WriteHeader(204)
		default:
			fmt.Fprint(w, `<h1>Stable browser preferences</h1><input id="name" value="Example"><button id="cancel" onclick="fetch('/poll')">Cancel</button>`)
		}
	}))
	defer srv.Close()
	routes := []manifest.Route{
		{Name: "never-run", Path: "/mutate", SideEffects: true, Steps: []manifest.Step{{Action: "click", Selector: "#save"}}},
		{Name: "denied", Path: "/denied", ExpectStatus: 403},
		{Name: "unexpected-access", Path: "/", ExpectStatus: 403},
		{Name: "cancel", Path: "/", Steps: []manifest.Step{
			{Action: "remember_form_values"}, {Action: "mark_requests", Request: &manifest.RequestMatch{Method: "POST", Path: "/save"}},
			{Action: "click", Selector: "#cancel"}, {Action: "assert_no_request", DurationMs: 100}, {Action: "assert_form_values"},
		}},
	}
	report, err := Run(context.Background(), Options{BaseURL: srv.URL, OutDir: t.TempDir(), ReadOnly: true, RouteSpecs: routes})
	if err != nil {
		t.Fatal(err)
	}
	if visited.Load() || len(report.SkippedRoutes) != 1 || len(report.Shots) != 3 {
		t.Fatal(report)
	}
	for _, s := range report.Shots {
		wantFail := s.Spec.Name == "unexpected-access"
		if (s.Status == "FAIL") != wantFail {
			t.Errorf("%s: %s %v", s.Spec.Name, s.Status, s.Issues)
		}
	}
}
