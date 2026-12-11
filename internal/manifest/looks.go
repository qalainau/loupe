package manifest

import (
	"bytes"
	"encoding/json"

	"gopkg.in/yaml.v3"
)

// Looks configures the looks-level visual checks. The same shape is read from the `looks` object of a manifest
// (adapter defaults) and from the `looks:` section of loupe.yaml (overrides, field by field).
type Looks struct {
	Enabled *bool  `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	Scope   string `json:"scope,omitempty" yaml:"scope,omitempty"`
	// TextSelectors: explanatory text outside the scope that the text checks (cjk-space) also read
	// (default "p, h1, h2, h3, h4, h5, h6, li, .prose").
	TextSelectors  string       `json:"text_selectors,omitempty" yaml:"text_selectors,omitempty"`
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
	// VendorTexts lists, per locale, strings that come from the framework's own translation files. The cjk-space check
	// ignores a block whose whole text matches one of them (`:name` placeholders match any text). Lists of a manifest
	// and of loupe.yaml are joined per locale.
	VendorTexts map[string][]string `json:"vendor_texts,omitempty" yaml:"vendor_texts,omitempty"`

	Contrast *LooksContrast `json:"contrast,omitempty" yaml:"contrast,omitempty"`
	Modals   *LooksModals   `json:"modals,omitempty" yaml:"modals,omitempty"`
	SPA      *LooksSPA      `json:"spa,omitempty" yaml:"spa,omitempty"`

	// Viewports are the viewports looks runs at when loupe.yaml sets no `viewports:` (same shape as the top-level list).
	Viewports []LooksViewport `json:"viewports,omitempty" yaml:"viewports,omitempty"`
}

// LooksViewport mirrors audit.Viewport (the manifest package cannot import audit).
type LooksViewport struct {
	Name   string            `json:"name" yaml:"name"`
	Width  int               `json:"width" yaml:"width"`
	Height int               `json:"height" yaml:"height"`
	Dark   bool              `json:"dark,omitempty" yaml:"dark,omitempty"`
	Mobile bool              `json:"mobile,omitempty" yaml:"mobile,omitempty"`
	RTL    bool              `json:"rtl,omitempty" yaml:"rtl,omitempty"`
	Touch  *bool             `json:"touch,omitempty" yaml:"touch,omitempty"`
	Media  map[string]string `json:"media,omitempty" yaml:"media,omitempty"`
}

// LooksContrast configures the `contrast` check (axe-core color-contrast inside the scope).
type LooksContrast struct {
	Min         float64       `json:"min,omitempty" yaml:"min,omitempty"`                   // only ratios below this count (default 3)
	Exclude     []string      `json:"exclude,omitempty" yaml:"exclude,omitempty"`           // selectors axe does not look at
	Recolor     LooksRecolors `json:"recolor,omitempty" yaml:"recolor,omitempty"`           // extra passes with CSS custom properties overridden (one palette or a list)
	AxeBaseline string        `json:"axe_baseline,omitempty" yaml:"axe_baseline,omitempty"` // optional counts file in the {"<variant> <page>": {"color-contrast": n}} shape
}

// LooksRecolor is one extra contrast pass at the desktop variant: Vars are set on :root, the result is recorded
// under the variant name `desktop-<Name>`.
type LooksRecolor struct {
	Name string            `json:"name" yaml:"name"`
	Vars map[string]string `json:"vars" yaml:"vars"`
}

// LooksRecolors is the list of recolor palettes. It reads either one {name, vars} object or a list of them.
type LooksRecolors []LooksRecolor

func (r *LooksRecolors) UnmarshalJSON(raw []byte) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) > 0 && raw[0] == '{' {
		var one LooksRecolor
		if err := json.Unmarshal(raw, &one); err != nil {
			return err
		}
		*r = LooksRecolors{one}
		return nil
	}
	var list []LooksRecolor
	if err := json.Unmarshal(raw, &list); err != nil {
		return err
	}
	*r = list
	return nil
}

func (r *LooksRecolors) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.MappingNode {
		var one LooksRecolor
		if err := node.Decode(&one); err != nil {
			return err
		}
		*r = LooksRecolors{one}
		return nil
	}
	var list []LooksRecolor
	if err := node.Decode(&list); err != nil {
		return err
	}
	*r = list
	return nil
}

// LooksModals configures the `modals` check: routes written `path#actionName` open `path?<Param>=actionName`, routes
// written `path#table:actionName` open `path?<TableParam>=actionName`.
type LooksModals struct {
	Param             string   `json:"param,omitempty" yaml:"param,omitempty"`                           // URL query parameter that opens an action
	TableParam        string   `json:"table_param,omitempty" yaml:"table_param,omitempty"`               // URL query parameter that opens a table action (routes path#table:name)
	Scope             string   `json:"scope,omitempty" yaml:"scope,omitempty"`                           // selector of the open modal
	Locales           []string `json:"locales,omitempty" yaml:"locales,omitempty"`                       // default: ja, zh_CN, zh_TW, de (those that are looks locales)
	Discover          string   `json:"discover,omitempty" yaml:"discover,omitempty"`                     // selector of elements whose attribute names an action, or the reserved value "filament"
	DiscoverAttribute string   `json:"discover_attribute,omitempty" yaml:"discover_attribute,omitempty"` // default data-action
	// NoneState is a JS expression evaluated in the page that is true when the app dismissed the opened action
	// without showing a modal. `{kind}` is replaced by the JS string "action" or "tableAction".
	NoneState string `json:"none_state,omitempty" yaml:"none_state,omitempty"`
	// Watch is a JS source installed before the page scripts on modal shots (Page.addScriptToEvaluateOnNewDocument). It
	// lets none_state read a state that a parallel request of the app would overwrite before polling sees it.
	Watch string `json:"watch,omitempty" yaml:"watch,omitempty"`
	// Skip lists actions that are never opened, discovered or listed. Entries without a reason are ignored.
	Skip []LooksModalSkip `json:"skip,omitempty" yaml:"skip,omitempty"`
}

// LooksModalSkip is a reasoned exclusion of one modal action (the name, with or without the `table:` prefix).
type LooksModalSkip struct {
	Action string `json:"action" yaml:"action"`
	Reason string `json:"reason" yaml:"reason"`
}

// LooksSPA configures the `spa` check: Detect is a JS expression that is truthy on an SPA-navigating app, Navigate a
// JS template with {url} (a JS string literal) that navigates without a page load.
type LooksSPA struct {
	Detect   string `json:"detect,omitempty" yaml:"detect,omitempty"`
	Navigate string `json:"navigate,omitempty" yaml:"navigate,omitempty"`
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
		if l.TextSelectors != "" {
			out.TextSelectors = l.TextSelectors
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
		if l.Viewports != nil {
			out.Viewports = l.Viewports
		}
		out.Allow = append(out.Allow, l.Allow...)
		for locale, texts := range l.VendorTexts {
			if out.VendorTexts == nil {
				out.VendorTexts = map[string][]string{}
			}
			out.VendorTexts[locale] = append(out.VendorTexts[locale], texts...)
		}
		if l.Contrast != nil {
			c := LooksContrast{}
			if out.Contrast != nil {
				c = *out.Contrast
			}
			if l.Contrast.Min != 0 {
				c.Min = l.Contrast.Min
			}
			if l.Contrast.Exclude != nil {
				c.Exclude = l.Contrast.Exclude
			}
			if l.Contrast.Recolor != nil {
				c.Recolor = l.Contrast.Recolor
			}
			if l.Contrast.AxeBaseline != "" {
				c.AxeBaseline = l.Contrast.AxeBaseline
			}
			out.Contrast = &c
		}
		if l.Modals != nil {
			m := LooksModals{}
			if out.Modals != nil {
				m = *out.Modals
			}
			if l.Modals.Param != "" {
				m.Param = l.Modals.Param
			}
			if l.Modals.TableParam != "" {
				m.TableParam = l.Modals.TableParam
			}
			if l.Modals.NoneState != "" {
				m.NoneState = l.Modals.NoneState
			}
			if l.Modals.Watch != "" {
				m.Watch = l.Modals.Watch
			}
			m.Skip = append(append([]LooksModalSkip(nil), m.Skip...), l.Modals.Skip...)
			if l.Modals.Scope != "" {
				m.Scope = l.Modals.Scope
			}
			if l.Modals.Locales != nil {
				m.Locales = l.Modals.Locales
			}
			if l.Modals.Discover != "" {
				m.Discover = l.Modals.Discover
			}
			if l.Modals.DiscoverAttribute != "" {
				m.DiscoverAttribute = l.Modals.DiscoverAttribute
			}
			out.Modals = &m
		}
		if l.SPA != nil {
			s := LooksSPA{}
			if out.SPA != nil {
				s = *out.SPA
			}
			if l.SPA.Detect != "" {
				s.Detect = l.SPA.Detect
			}
			if l.SPA.Navigate != "" {
				s.Navigate = l.SPA.Navigate
			}
			out.SPA = &s
		}
	}
	return &out
}
