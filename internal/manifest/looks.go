package manifest

// Looks configures the looks-level visual checks. The same shape is read from the `looks` object of a manifest
// (adapter defaults) and from the `looks:` section of loupe.yaml (overrides, field by field).
type Looks struct {
	Enabled        *bool        `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	Scope          string       `json:"scope,omitempty" yaml:"scope,omitempty"`
	Checks         []string     `json:"checks,omitempty" yaml:"checks,omitempty"`
	KeyPatterns    []string     `json:"key_patterns,omitempty" yaml:"key_patterns,omitempty"`
	Locales        []string     `json:"locales,omitempty" yaml:"locales,omitempty"`
	LocaleParam    string       `json:"locale_param,omitempty" yaml:"locale_param,omitempty"`
	LocaleURL      string       `json:"locale_url,omitempty" yaml:"locale_url,omitempty"`
	LocaleViewport string       `json:"locale_viewport,omitempty" yaml:"locale_viewport,omitempty"`
	DesktopLocales []string     `json:"desktop_locales,omitempty" yaml:"desktop_locales,omitempty"`
	DarkClass      string       `json:"dark_class,omitempty" yaml:"dark_class,omitempty"`
	Baseline       string       `json:"baseline,omitempty" yaml:"baseline,omitempty"`
	Allow          []LooksAllow `json:"allow,omitempty" yaml:"allow,omitempty"`

	// Read by the accessibility checks (axe contrast, modals, SPA navigation); kept as raw values here.
	Contrast any `json:"contrast,omitempty" yaml:"contrast,omitempty"`
	Modals   any `json:"modals,omitempty" yaml:"modals,omitempty"`
	SPA      any `json:"spa,omitempty" yaml:"spa,omitempty"`
}

// LooksAllow is a reasoned exception. Entries without a reason are ignored.
type LooksAllow struct {
	Page     string `json:"page,omitempty" yaml:"page,omitempty"`
	Check    string `json:"check" yaml:"check"`
	Selector string `json:"selector,omitempty" yaml:"selector,omitempty"`
	Text     string `json:"text,omitempty" yaml:"text,omitempty"`
	Reason   string `json:"reason" yaml:"reason"`
}

// MergeLooks lays override over defaults field by field. Either may be nil. Allow lists are concatenated.
func MergeLooks(defaults, override *Looks) *Looks {
	if defaults == nil && override == nil {
		return nil
	}
	out := Looks{}
	for _, l := range []*Looks{defaults, override} {
		if l == nil {
			continue
		}
		if l.Enabled != nil {
			out.Enabled = l.Enabled
		}
		if l.Scope != "" {
			out.Scope = l.Scope
		}
		if l.Checks != nil {
			out.Checks = l.Checks
		}
		if l.KeyPatterns != nil {
			out.KeyPatterns = l.KeyPatterns
		}
		if l.Locales != nil {
			out.Locales = l.Locales
		}
		if l.LocaleParam != "" {
			out.LocaleParam = l.LocaleParam
		}
		if l.LocaleURL != "" {
			out.LocaleURL = l.LocaleURL
		}
		if l.LocaleViewport != "" {
			out.LocaleViewport = l.LocaleViewport
		}
		if l.DesktopLocales != nil {
			out.DesktopLocales = l.DesktopLocales
		}
		if l.DarkClass != "" {
			out.DarkClass = l.DarkClass
		}
		if l.Baseline != "" {
			out.Baseline = l.Baseline
		}
		out.Allow = append(out.Allow, l.Allow...)
		if l.Contrast != nil {
			out.Contrast = l.Contrast
		}
		if l.Modals != nil {
			out.Modals = l.Modals
		}
		if l.SPA != nil {
			out.SPA = l.SPA
		}
	}
	return &out
}
