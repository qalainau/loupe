package audit

import (
	"strings"

	"github.com/qalainau/loupe/internal/manifest"
)

// SkipEntry drops a page from the run on purpose (loupe.yaml `skip:`). Page is a route path without query or
// fragment; a trailing `*` matches every path with that prefix. An entry without a Reason is ignored.
type SkipEntry struct {
	Page   string `yaml:"page" json:"page"`
	Reason string `yaml:"reason" json:"reason"`
}

// ValidSkips keeps the entries that have both a page and a reason.
func ValidSkips(entries []SkipEntry) []SkipEntry {
	var out []SkipEntry
	for _, e := range entries {
		if strings.TrimSpace(e.Page) != "" && strings.TrimSpace(e.Reason) != "" {
			out = append(out, SkipEntry{Page: strings.TrimSpace(e.Page), Reason: strings.TrimSpace(e.Reason)})
		}
	}
	return out
}

func skipPath(p string) string {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	return p
}

// match reports whether the skip entry covers the route path.
func (e SkipEntry) match(routePath string) bool {
	page, path := skipPath(e.Page), skipPath(routePath)
	if prefix, ok := strings.CutSuffix(page, "*"); ok {
		return strings.HasPrefix(path, prefix)
	}
	return path == page
}

// applySkips removes the routes covered by a skip entry and reports each with its reason.
func applySkips(routes []manifest.Route, skips []SkipEntry) ([]manifest.Route, []manifest.Unsupported) {
	if len(skips) == 0 {
		return routes, nil
	}
	var kept []manifest.Route
	var skipped []manifest.Unsupported
	for _, r := range routes {
		hit := -1
		for i, e := range skips {
			if e.match(r.Path) {
				hit = i
				break
			}
		}
		if hit < 0 {
			kept = append(kept, r)
			continue
		}
		skipped = append(skipped, manifest.Unsupported{Field: r.Path, Reason: skips[hit].Reason})
	}
	return kept, skipped
}
