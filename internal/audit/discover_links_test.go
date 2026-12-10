package audit

import "testing"

// A link to a fragment of a page (#plugins) is not another page and not a resource slug.
func TestDiscoveryIgnoresFragmentLinks(t *testing.T) {
	links := []string{"/#plugins", "#top", "https://app.test/#pricing", "/orders#list", "/orders"}
	if got := PickFirstResourceSlug("https://app.test", links); got != "orders" {
		t.Fatalf("slug from fragment links: got %q, want orders", got)
	}
	pages := DiscoverSidebarPages("https://app.test", links, 20)
	if len(pages) != 1 || pages[0] != "https://app.test/orders" {
		t.Fatalf("pages from fragment links: %v", pages)
	}
}
