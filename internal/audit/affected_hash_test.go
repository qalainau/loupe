package audit

import (
	"path/filepath"
	"testing"

	"github.com/qalainau/loupe/internal/manifest"
)

// An adapter that cannot resolve everything a page depends on sends an empty hash (or a fresh assets hash);
// --affected must then treat the route as changed on every run, even after it passed.
func TestAffectedTreatsUnresolvedHashesAsChanged(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "hashes.json")
	m := &manifest.Manifest{AssetsHash: "assets-1", Routes: []manifest.Route{{Name: "known", Hash: "h1"}, {Name: "unresolved", Hash: ""}}}
	_, save := filterAffectedRoutes(m, cache)
	if err := save([]ShotResult{
		{Spec: ShotSpec{RouteName: "known"}, Status: "PASS"},
		{Spec: ShotSpec{RouteName: "unresolved"}, Status: "PASS"},
	}); err != nil {
		t.Fatal(err)
	}
	again, _ := filterAffectedRoutes(m, cache)
	if len(again) != 1 || again[0].Name != "unresolved" {
		t.Fatalf("expected only the unresolved route, got %+v", again)
	}

	// A changed plugin asset changes the assets hash, so every route is captured again.
	changed := &manifest.Manifest{AssetsHash: "assets-2", Routes: m.Routes}
	all, _ := filterAffectedRoutes(changed, cache)
	if len(all) != 2 {
		t.Fatalf("expected all routes after an assets change, got %+v", all)
	}
}
