package audit

import (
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
	if len(groups) != 2 {
		t.Fatalf("expected 2 groups (1 batched + 1 isolated step), got %d", len(groups))
	}
	if len(groups[0].items) != 3 || len(groups[1].items) != 1 {
		t.Fatalf("unexpected group sizes: %d, %d", len(groups[0].items), len(groups[1].items))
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
	save1()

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
