package audit

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/qalainau/loupe/internal/manifest"
)

func TestPickFirstResourceSlug(t *testing.T) {
	links := []string{
		"/admin",
		"/admin/login",
		"/admin/customers",
		"/admin/orders",
		"/admin/system/jobs",
	}
	got := PickFirstResourceSlug("https://demo.asakago.com/admin", links)
	if got != "orders" {
		t.Fatalf("expected orders, got %q", got)
	}

	got2 := PickFirstResourceSlug("http://localhost:8000/panel", []string{"/panel/invoices", "/panel/profile"})
	if got2 != "invoices" {
		t.Fatalf("expected invoices, got %q", got2)
	}
}

func TestDiscoverRecordURLs(t *testing.T) {
	links := []string{
		"/admin/orders/create",
		"/admin/orders/export.csv",
		"/admin/orders/42",
		"/admin/orders/42/edit",
	}
	viewURL, editURL := DiscoverRecordURLs("https://demo.asakago.com/admin", "orders", links)
	if viewURL != "https://demo.asakago.com/admin/orders/42" {
		t.Fatalf("unexpected viewURL: %q", viewURL)
	}
	if editURL != "https://demo.asakago.com/admin/orders/42/edit" {
		t.Fatalf("unexpected editURL: %q", editURL)
	}
}

func TestGroupSpecsInTabBatching(t *testing.T) {
	specs := []ShotSpec{
		{Name: "orders", URL: "http://x/admin/orders"},
		{Name: "orders-dark", URL: "http://x/admin/orders", Dark: true},
		{Name: "orders-mobile", URL: "http://x/admin/orders", Mobile: true},
		{Name: "orders-step", URL: "http://x/admin/orders", Steps: []manifest.Step{{Action: "click", Text: "New"}}},
	}
	groups := groupSpecs(specs)
	// The mobile (touch) variant loads the page on its own: touch emulation only reaches documents loaded after it is on.
	if len(groups) != 3 {
		t.Fatalf("expected 3 groups (desktop+dark batched, mobile alone, isolated step), got %d", len(groups))
	}
	if len(groups[0].items) != 2 || len(groups[1].items) != 1 || len(groups[2].items) != 1 {
		t.Fatalf("unexpected group sizes: %d, %d, %d", len(groups[0].items), len(groups[1].items), len(groups[2].items))
	}
}

func TestFilterAffectedRoutes(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "hashes.json")
	m1 := &manifest.Manifest{
		AssetsHash: "aaa111",
		Routes: []manifest.Route{
			{Name: "orders-index", Hash: "h1"},
			{Name: "customers-index", Hash: "h2"},
		},
	}
	// First run: all routes affected
	r1, save1 := filterAffectedRoutes(m1, cache)
	if len(r1) != 2 {
		t.Fatalf("first run expected 2 routes, got %d", len(r1))
	}
	if err := save1([]ShotResult{
		{Spec: ShotSpec{RouteName: "orders-index"}, Status: "PASS"},
		{Spec: ShotSpec{RouteName: "customers-index"}, Status: "WARN"},
	}); err != nil {
		t.Fatal(err)
	}

	// Second run unchanged: 0 routes affected
	r2, _ := filterAffectedRoutes(m1, cache)
	if len(r2) != 0 {
		t.Fatalf("unchanged run expected 0 routes, got %d", len(r2))
	}

	// Third run: only orders changed -> 1 route affected
	m3 := &manifest.Manifest{
		AssetsHash: "aaa111",
		Routes: []manifest.Route{
			{Name: "orders-index", Hash: "h1-changed"},
			{Name: "customers-index", Hash: "h2"},
		},
	}
	r3, _ := filterAffectedRoutes(m3, cache)
	if len(r3) != 1 || r3[0].Name != "orders-index" {
		t.Fatalf("expected only orders-index, got %+v", r3)
	}
}

func TestAffectedRetriesFailedVariantsAndUntestedRoutes(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "hashes.json")
	m := &manifest.Manifest{Routes: []manifest.Route{
		{Name: "orders", Hash: "one"}, {Name: "skipped", Hash: "two"},
	}}
	specs := buildSpecsFromManifest("http://example.test", m, Options{Mobile: true})
	_, save := filterAffectedRoutes(m, cache)
	if err := save([]ShotResult{
		{Spec: specs[1], Status: "FAIL"}, {Spec: specs[0], Status: "PASS"},
	}); err != nil {
		t.Fatal(err)
	}
	retry, save := filterAffectedRoutes(m, cache)
	if len(retry) != 2 {
		t.Fatalf("expected failed and untested routes, got %v", retry)
	}
	if err := save([]ShotResult{
		{Spec: specs[0], Status: "PASS"}, {Spec: specs[1], Status: "PASS"},
	}); err != nil {
		t.Fatal(err)
	}
	retry, _ = filterAffectedRoutes(m, cache)
	if len(retry) != 1 || retry[0].Name != "skipped" {
		t.Fatalf("expected only the untested route, got %v", retry)
	}
}

func TestAffectedRechecksLegacyCache(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "hashes.json")
	if err := os.WriteFile(cache, []byte(`{"assets_hash":"a","routes":{"orders":"one"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	m := &manifest.Manifest{AssetsHash: "a", Routes: []manifest.Route{{Name: "orders", Hash: "one"}}}
	affected, _ := filterAffectedRoutes(m, cache)
	if len(affected) != 1 {
		t.Fatal("legacy cache cannot confirm a successful capture")
	}
}

func TestNamedViewportsPreserveAssertionsWithoutRepeatingWrites(t *testing.T) {
	views := []Viewport{{Name: "tablet", Width: 768, Height: 1024, Dark: true}, {Name: "phone", Width: 390, Height: 844, RTL: true, Mobile: true}}
	for _, tc := range []struct {
		action    string
		secondary int
	}{{"assert_selector", 1}, {"wait_text", 1}, {"click", 0}} {
		spec := ShotSpec{Name: "orders", Steps: []manifest.Step{{Action: tc.action}}}
		variants := viewportSpecs(spec, views)
		if len(variants) != 2 || variants[0].Name != "orders-tablet" || variants[0].Width != 768 || !variants[0].Dark || variants[1].Height != 844 || !variants[1].RTL || !variants[1].Mobile || len(variants[0].Steps) != 1 || len(variants[1].Steps) != tc.secondary {
			t.Fatalf("%s: unexpected variants: %+v", tc.action, variants)
		}
	}
	if err := ValidateViewports(append(views, views[0])); err == nil {
		t.Fatal("duplicate output names accepted")
	}
}
