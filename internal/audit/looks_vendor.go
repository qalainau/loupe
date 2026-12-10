package audit

import (
	"regexp"
	"strings"
)

var (
	vendorTagRE         = regexp.MustCompile(`<[^>]*>`)
	vendorSpaceRE       = regexp.MustCompile(`\s+`)
	vendorPlaceholderRE = regexp.MustCompile(`(:[a-z_]+)`)
	vendorEscapeRE      = regexp.MustCompile("[.*+?^${}()|\\[\\]\\\\]")
)

// vendorSource turns one framework string into the regular expression source looks_inspect.js tests a block's whole
// text against: tags become spaces, whitespace is collapsed, `:name` placeholders match any text. Strings without a
// space are dropped (ok=false): they cannot contain a CJK space.
func vendorSource(text string) (string, bool) {
	text = strings.TrimSpace(vendorSpaceRE.ReplaceAllString(vendorTagRE.ReplaceAllString(text, " "), " "))
	if !strings.Contains(text, " ") {
		return "", false
	}
	esc := func(part string) string { return vendorEscapeRE.ReplaceAllString(part, `\$0`) }
	out, last := "^", 0
	for _, loc := range vendorPlaceholderRE.FindAllStringIndex(text, -1) {
		out += esc(text[last:loc[0]]) + ".+?"
		last = loc[1]
	}
	out += esc(text[last:]) + "$"
	return out, true
}

// vendorSources returns the expressions for a locale (`ja`, `zh_CN`; `-` and case do not matter).
func (p *looksPlan) vendorSources(lang string) []string {
	if p == nil || len(p.cfg.VendorTexts) == 0 {
		return nil
	}
	want := normalLocale(lang)
	var out []string
	for locale, texts := range p.cfg.VendorTexts {
		if normalLocale(locale) != want {
			continue
		}
		for _, t := range texts {
			if s, ok := vendorSource(t); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func normalLocale(s string) string { return strings.ToLower(strings.ReplaceAll(s, "-", "_")) }

// vendorTextMatches is the drop rule of the cjk-space check in Go (the page runs the same test in JavaScript).
func vendorTextMatches(sources []string, text string) bool {
	text = strings.TrimSpace(vendorSpaceRE.ReplaceAllString(text, " "))
	for _, s := range sources {
		if re, err := regexp.Compile(s); err == nil && re.MatchString(text) {
			return true
		}
	}
	return false
}
