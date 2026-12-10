package audit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/qalainau/loupe/internal/manifest"
)

func TestSkipMatching(t *testing.T) {
	routes := []manifest.Route{
		{Name: "a", Path: "/admin/orders"},
		{Name: "b", Path: "/admin/orders/1/edit"},
		{Name: "c", Path: "/admin/users?tab=x"},
		{Name: "d", Path: "/admin/users#action"},
		{Name: "e", Path: "/admin"},
	}
	skips := ValidSkips([]SkipEntry{
		{Page: "/admin/orders", Reason: "403 for the default user"},
		{Page: "/admin/orders/*", Reason: "switches user"},
		{Page: "/admin/users?x=1", Reason: "listing"},
		{Page: "/nope", Reason: ""},
		{Page: "", Reason: "no page"},
	})
	if len(skips) != 3 {
		t.Fatalf("entries without page or reason are dropped: %v", skips)
	}
	kept, skipped := applySkips(routes, skips)
	if len(kept) != 1 || kept[0].Name != "e" {
		t.Fatalf("kept %v", kept)
	}
	if len(skipped) != 4 || skipped[0].Reason != "403 for the default user" || skipped[1].Reason != "switches user" || skipped[2].Field != "/admin/users?tab=x" {
		t.Fatalf("skipped %v", skipped)
	}
	if same, none := applySkips(routes, nil); len(same) != len(routes) || none != nil {
		t.Fatal("no skips keeps every route")
	}
}

func TestRunReportsSkippedRoutes(t *testing.T) {
	var denied bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/_loupe/manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(manifest.Manifest{
				Version: "1", Framework: "test",
				Routes: []manifest.Route{{Name: "home", Path: "/"}, {Name: "denied", Path: "/denied"}},
				SkippedRoutes: []manifest.SkippedRoute{
					{Path: "/flow/{instance}", Reason: "route parameter {instance} has no sample value"},
				},
			})
		case "/denied":
			denied = true
		default:
			_, _ = w.Write([]byte("<h1>ok</h1>"))
		}
	}))
	defer srv.Close()
	rep, err := Run(context.Background(), Options{
		BaseURL: srv.URL,
		OutDir:  t.TempDir(),
		Skip:    []SkipEntry{{Page: "/denied", Reason: "403 for the default user"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if denied || len(rep.Shots) != 1 {
		t.Fatalf("a skipped page must not be captured: denied=%v shots=%d", denied, len(rep.Shots))
	}
	got := map[string]string{}
	for _, s := range rep.SkippedRoutes {
		got[s.Field] = s.Reason
	}
	if got["/denied"] != "403 for the default user" || got["/flow/{instance}"] == "" || len(got) != 2 {
		t.Fatalf("skipped routes: %v", rep.SkippedRoutes)
	}
}
