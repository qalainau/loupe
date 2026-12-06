package audit

import "testing"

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
