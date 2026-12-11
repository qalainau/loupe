package config

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/manifest"
	"gopkg.in/yaml.v3"
)

// File represents loupe.yaml / loupe.json project configuration.
type File struct {
	// Skip drops routes from the run on purpose; entries without a reason are ignored.
	Skip []audit.SkipEntry `yaml:"skip,omitempty" json:"skip,omitempty"`
	Peers map[string]PersonaEntry `yaml:"peers,omitempty" json:"peers,omitempty"`
	UnsupportedPages map[string][]manifest.Unsupported `yaml:"unsupported_pages,omitempty" json:"unsupported_pages,omitempty"`
	AutoInputs      *bool                   `yaml:"auto_inputs" json:"auto_inputs"`
	Probe           *bool                   `yaml:"probe" json:"probe"`
	ProbeCommit     *bool                   `yaml:"probe_commit" json:"probe_commit"`
	ProbeBudgetSec  int                     `yaml:"probe_budget_sec" json:"probe_budget_sec"`
	Viewports []audit.Viewport `yaml:"viewports" json:"viewports"`
	Looks     *manifest.Looks  `yaml:"looks,omitempty" json:"looks,omitempty"`
	IgnoreSelectors []string `yaml:"ignore_selectors" json:"ignore_selectors"`
	URL         string            `yaml:"url" json:"url"`
	OutDir      string            `yaml:"out_dir" json:"out_dir"`
	Cmd         string            `yaml:"cmd" json:"cmd"`
	ManifestURL string            `yaml:"manifest_url" json:"manifest_url"`
	Resource    string            `yaml:"resource" json:"resource"`
	All         bool              `yaml:"all" json:"all"`
	Persona     string            `yaml:"persona" json:"persona"`
	Concurrency int               `yaml:"concurrency" json:"concurrency"`
	Dark        *bool             `yaml:"dark" json:"dark"`
	Mobile      *bool             `yaml:"mobile" json:"mobile"`
	RTL         *bool             `yaml:"rtl" json:"rtl"`
	WaitMs      int               `yaml:"wait_ms" json:"wait_ms"`
	TimeoutSec  int               `yaml:"timeout_sec" json:"timeout_sec"`
	LoginURL    string            `yaml:"login_url" json:"login_url"`
	Email       string            `yaml:"email" json:"email"`
	Password    string            `yaml:"password" json:"password"`
	Headers     map[string]string        `yaml:"headers" json:"headers"`
	Cookies     []Cookie                 `yaml:"cookies" json:"cookies"`
	ReadOnly    bool                     `yaml:"read_only" json:"read_only"`
	TLSWarnDays int                      `yaml:"tls_warn_days" json:"tls_warn_days"`
	MaxTTFBMs   int                      `yaml:"max_ttfb_ms" json:"max_ttfb_ms"`
	Personas    map[string]PersonaEntry  `yaml:"personas" json:"personas"`
	Routes      []RouteEntry             `yaml:"routes" json:"routes"`
	Targets     []TargetEntry            `yaml:"targets" json:"targets"`
	Watch       WatchConfig              `yaml:"watch" json:"watch"`
}

// TargetEntry configures one site/server in a multi-target sweep (`targets:`).
type TargetEntry struct {
	AutoInputs      *bool             `yaml:"auto_inputs" json:"auto_inputs"`
	Probe           *bool             `yaml:"probe" json:"probe"`
	ProbeCommit     *bool             `yaml:"probe_commit" json:"probe_commit"`
	ProbeBudgetSec  int               `yaml:"probe_budget_sec" json:"probe_budget_sec"`
	Viewports []audit.Viewport `yaml:"viewports" json:"viewports"`
	IgnoreSelectors []string `yaml:"ignore_selectors" json:"ignore_selectors"`
	Name        string            `yaml:"name" json:"name"`
	URL         string            `yaml:"url" json:"url"`
	OutDir      string            `yaml:"out_dir" json:"out_dir"`
	Cmd         string            `yaml:"cmd" json:"cmd"`
	ManifestURL string            `yaml:"manifest_url" json:"manifest_url"`
	Resource    string            `yaml:"resource" json:"resource"`
	All         bool              `yaml:"all" json:"all"`
	Dark        *bool             `yaml:"dark" json:"dark"`
	Mobile      *bool             `yaml:"mobile" json:"mobile"`
	RTL         *bool             `yaml:"rtl" json:"rtl"`
	WaitMs      int               `yaml:"wait_ms" json:"wait_ms"`
	TimeoutSec  int               `yaml:"timeout_sec" json:"timeout_sec"`
	LoginURL    string            `yaml:"login_url" json:"login_url"`
	Email       string            `yaml:"email" json:"email"`
	Password    string            `yaml:"password" json:"password"`
	Headers     map[string]string `yaml:"headers" json:"headers"`
	Cookies     []Cookie          `yaml:"cookies" json:"cookies"`
	ReadOnly    *bool             `yaml:"read_only" json:"read_only"`
	Routes      []RouteEntry      `yaml:"routes" json:"routes"`
}

// WatchConfig configures defaults for `loupe watch`.
type WatchConfig struct {
	Interval    string `yaml:"interval" json:"interval"`
	Webhook     string `yaml:"webhook" json:"webhook"`
	NotifyOS    *bool  `yaml:"notify_os" json:"notify_os"`
	NotifyOn    string `yaml:"notify_on" json:"notify_on"`
	Concurrency int    `yaml:"concurrency" json:"concurrency"`
}

// ResolvedTarget pairs a target display name with its fully merged audit.Options.
type ResolvedTarget struct {
	Name    string
	Options audit.Options
}

// PersonaEntry defines an isolated role or SaaS tenant account in loupe.yaml.
type PersonaEntry struct {
	Email     string            `yaml:"email" json:"email"`
	Password  string            `yaml:"password" json:"password"`
	LoginURL  string            `yaml:"login_url" json:"login_url"`
	Anonymous bool              `yaml:"anonymous" json:"anonymous"`
	Headers   map[string]string `yaml:"headers" json:"headers"`
	Cookies   []Cookie          `yaml:"cookies" json:"cookies"`
}

// Cookie is a cookie entry in loupe.yaml.
type Cookie struct {
	Name  string `yaml:"name" json:"name"`
	Value string `yaml:"value" json:"value"`
}

// RouteEntry defines either a plain route path or a rich route with steps/assertions.
type RouteEntry struct {
	ExpectStatus    int                    `yaml:"expect_status" json:"expect_status,omitempty"`
	SideEffects     bool                   `yaml:"side_effects" json:"side_effects,omitempty"`
	Unsupported     []manifest.Unsupported `yaml:"unsupported" json:"unsupported,omitempty"`
	Name            string          `yaml:"name" json:"name"`
	Path            string          `yaml:"path" json:"path"`
	ExpectComponent string          `yaml:"expect_component" json:"expect_component"`
	Steps           []manifest.Step `yaml:"steps" json:"steps"`
}

// UnmarshalYAML accepts a bare string (the path) or a full mapping.
func (r *RouteEntry) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		var path string
		if err := n.Decode(&path); err != nil {
			return err
		}
		*r = RouteEntry{Path: path}
		return nil
	}
	type plain RouteEntry
	var p plain
	if err := n.Decode(&p); err != nil {
		return err
	}
	*r = RouteEntry(p)
	return nil
}

// UnmarshalJSON accepts a bare string (the path) or a full object.
func (r *RouteEntry) UnmarshalJSON(b []byte) error {
	var path string
	if err := json.Unmarshal(b, &path); err == nil {
		*r = RouteEntry{Path: path}
		return nil
	}
	type plain RouteEntry
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*r = RouteEntry(p)
	return nil
}

// DefaultNames are checked in order when --config is omitted.
var DefaultNames = []string{"loupe.yaml", "loupe.yml", "loupe.json"}

// Load reads a loupe config file from explicitPath or searches DefaultNames in cwd.
// Returns (nil, "", nil) if no config file exists and explicitPath == "".
func Load(explicitPath string) (*File, string, error) {
	path := configPath(explicitPath)
	if path == "" {
		return nil, "", nil
	}

	b, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}

	// Expand ${VAR} references from process env and optional local .env.loupe (never committed). A bare $name is left alone.
	dotEnv := loadDotEnv(filepath.Join(filepath.Dir(path), ".env.loupe"))
	expanded := expandEnv(string(b), func(key string) string {
		if v, ok := os.LookupEnv(key); ok {
			return v
		}
		return dotEnv[key]
	})

	var cfg File
	if strings.EqualFold(filepath.Ext(path), ".json") {
		if err := json.Unmarshal([]byte(expanded), &cfg); err != nil {
			return nil, "", err
		}
	} else {
		if err := yaml.Unmarshal([]byte(expanded), &cfg); err != nil {
			return nil, "", err
		}
	}
	return &cfg, path, nil
}

func configPath(explicit string) string {
	if explicit != "" {
		return explicit
	}
	for _, name := range DefaultNames {
		if _, err := os.Stat(name); err == nil {
			return name
		}
	}
	return ""
}

// ReadEnvFile reads a dotenv-style file (KEY=value lines). A missing file gives an empty map.
func ReadEnvFile(path string) map[string]string { return loadDotEnv(path) }

// LoadEnvFile puts the variables of a dotenv-style file into the process environment. Variables that are already set
// are left alone.
func LoadEnvFile(path string) {
	for k, v := range loadDotEnv(path) {
		if _, ok := os.LookupEnv(k); !ok {
			os.Setenv(k, v)
		}
	}
}

func loadDotEnv(path string) map[string]string {
	out := make(map[string]string)
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			k = strings.TrimSpace(k)
			v = strings.Trim(strings.TrimSpace(v), `"'`)
			out[k] = v
		}
	}
	return out
}

// ApplyToOptions merges config values into opts without clobbering explicitly set CLI flags.
func (f *File) ApplyToOptions(opts *audit.Options, setFlags map[string]bool) {
	if f == nil {
		return
	}
	if len(f.Peers)>0{
        opts.Peers=make(map[string]audit.PersonaConfig,len(f.Peers))
        for name,entry:=range f.Peers {
            peer:=audit.PersonaConfig{Name:name,Email:entry.Email,Password:entry.Password,LoginURL:entry.LoginURL,Headers:entry.Headers,Anonymous:entry.Anonymous}
            for _,c:=range entry.Cookies{peer.Cookies=append(peer.Cookies,audit.CookieSpec{Name:c.Name,Value:c.Value})};opts.Peers[name]=peer
        }
    }
    if f.Viewports != nil {
		opts.Viewports = f.Viewports
	}
	if f.IgnoreSelectors != nil {
		opts.IgnoreSelectors = f.IgnoreSelectors
	}
	if f.Looks != nil {
		opts.Looks = f.Looks
	}
	if setFlags["rtl"] || f.RTL != nil {
		opts.RTLExplicit = true
	}
	if !setFlags["url"] && f.URL != "" {
		opts.BaseURL = f.URL
	}
	if !setFlags["out"] && f.OutDir != "" {
		opts.OutDir = f.OutDir
	}
	if !setFlags["cmd"] && f.Cmd != "" {
		opts.Cmd = f.Cmd
	}
	if !setFlags["manifest"] && f.ManifestURL != "" {
		opts.ManifestURL = f.ManifestURL
	}
	if !setFlags["resource"] && f.Resource != "" {
		opts.Resource = f.Resource
	}
	if !setFlags["all"] && f.All {
		opts.All = true
	}
	if !setFlags["persona"] && f.Persona != "" {
		opts.Persona = f.Persona
	}
	if !setFlags["concurrency"] && f.Concurrency > 0 {
		opts.Concurrency = f.Concurrency
	}
	if !setFlags["dark"] && f.Dark != nil {
		opts.Dark = *f.Dark
	}
	if !setFlags["mobile"] && f.Mobile != nil {
		opts.Mobile = *f.Mobile
	}
	if !setFlags["rtl"] && f.RTL != nil {
		opts.RTL = *f.RTL
	}
	if !setFlags["wait-ms"] && f.WaitMs > 0 {
		opts.WaitMs = f.WaitMs
	}
	if !setFlags["timeout"] && f.TimeoutSec > 0 {
		opts.TimeoutSec = f.TimeoutSec
		opts.TimeoutExplicit = true
	}
	if !setFlags["login-url"] && f.LoginURL != "" {
		opts.LoginURL = f.LoginURL
	}
	if !setFlags["email"] && f.Email != "" {
		opts.Email = f.Email
	}
	if !setFlags["password"] && f.Password != "" {
		opts.Password = f.Password
	}
	if len(f.Headers) > 0 && len(opts.Headers) == 0 {
		opts.Headers = make(map[string]string, len(f.Headers))
		for k, v := range f.Headers {
			opts.Headers[k] = v
		}
	}
	if len(f.Cookies) > 0 && len(opts.Cookies) == 0 {
		for _, ck := range f.Cookies {
			opts.Cookies = append(opts.Cookies, audit.CookieSpec{Name: ck.Name, Value: ck.Value})
		}
	}
	if !setFlags["auto-inputs"] && !setFlags["auto_inputs"] && f.AutoInputs != nil {
		opts.AutoInputs = *f.AutoInputs
	}
	if !setFlags["probe"] && f.Probe != nil {
		opts.Probe = *f.Probe
	}
	if !setFlags["probe-commit"] && f.ProbeCommit != nil {
		opts.ProbeCommit = *f.ProbeCommit
	}
	if !setFlags["probe-budget"] && f.ProbeBudgetSec > 0 {
		opts.ProbeBudgetSec = f.ProbeBudgetSec
	}
	if !setFlags["read-only"] && f.ReadOnly {
		opts.ReadOnly = true
	}
	if !setFlags["tls-warn-days"] && f.TLSWarnDays > 0 {
		opts.TLSWarnDays = f.TLSWarnDays
	}
	if !setFlags["max-ttfb-ms"] && f.MaxTTFBMs > 0 {
		opts.MaxTTFBMs = f.MaxTTFBMs
	}
	if len(f.Personas) > 0 && len(opts.Personas) == 0 {
		names := make([]string, 0, len(f.Personas))
		for name := range f.Personas {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			pe := f.Personas[name]
			var ck []audit.CookieSpec
			for _, c := range pe.Cookies {
				ck = append(ck, audit.CookieSpec{Name: c.Name, Value: c.Value})
			}
			opts.Personas = append(opts.Personas, audit.PersonaConfig{
				Name:      name,
				Email:     pe.Email,
				Password:  pe.Password,
				LoginURL:  pe.LoginURL,
				Anonymous: pe.Anonymous,
				Headers:   pe.Headers,
				Cookies:   ck,
			})
		}
	}
	opts.Skip = audit.ValidSkips(f.Skip)
	if !setFlags["routes"] && len(f.Routes) > 0 && len(opts.Routes) == 0 && len(opts.RouteSpecs) == 0 {
		opts.RouteSpecs = routeEntriesToSpecs(f.Routes)
		opts.UnsupportedPages = f.UnsupportedPages
	}
}

// BuildTargets resolves `targets:` into per-site audit.Options inheriting shared defaults.
func (f *File) BuildTargets(base audit.Options, setFlags map[string]bool) []ResolvedTarget {
	if f == nil || len(f.Targets) == 0 {
		return nil
	}
	out := make([]ResolvedTarget, 0, len(f.Targets))
	for i, te := range f.Targets {
		if strings.TrimSpace(te.URL) == "" {
			continue
		}
		name := strings.TrimSpace(te.Name)
		if name == "" {
			if u, err := url.Parse(te.URL); err == nil && u.Host != "" {
				name = u.Host
			} else {
				name = "target-" + string(rune('1'+i))
			}
		}
		o := base
		if te.Viewports != nil {
			o.Viewports = te.Viewports
		}
		if te.IgnoreSelectors != nil {
			o.IgnoreSelectors = te.IgnoreSelectors
		}
		o.Project = name
		o.BaseURL = te.URL
		o.Routes = nil
		o.RouteSpecs = nil
		if te.OutDir != "" {
			o.OutDir = te.OutDir
		} else {
			baseOut := base.OutDir
			if baseOut == "" {
				baseOut = ".loupe/latest"
			}
			o.OutDir = filepath.Join(baseOut, sanitizeTargetDir(name))
		}
		if te.Cmd != "" {
			o.Cmd = te.Cmd
		}
		if te.ManifestURL != "" {
			o.ManifestURL = te.ManifestURL
		}
		if te.Resource != "" {
			o.Resource = te.Resource
		}
		if te.All {
			o.All = true
		}
		if !setFlags["dark"] && te.Dark != nil {
			o.Dark = *te.Dark
		}
		if !setFlags["mobile"] && te.Mobile != nil {
			o.Mobile = *te.Mobile
		}
		if !setFlags["rtl"] && te.RTL != nil {
			o.RTL = *te.RTL
		}
		if te.WaitMs > 0 {
			o.WaitMs = te.WaitMs
		}
		if te.TimeoutSec > 0 {
			o.TimeoutSec = te.TimeoutSec
			o.TimeoutExplicit = true
		}
		if te.LoginURL != "" {
			o.LoginURL = te.LoginURL
		}
		if te.Email != "" {
			o.Email = te.Email
		}
		if te.Password != "" {
			o.Password = te.Password
		}
		if len(te.Headers) > 0 {
			o.Headers = make(map[string]string, len(te.Headers))
			for k, v := range te.Headers {
				o.Headers[k] = v
			}
		}
		if len(te.Cookies) > 0 {
			o.Cookies = nil
			for _, ck := range te.Cookies {
				o.Cookies = append(o.Cookies, audit.CookieSpec{Name: ck.Name, Value: ck.Value})
			}
		}
		if !setFlags["auto-inputs"] && !setFlags["auto_inputs"] && te.AutoInputs != nil {
			o.AutoInputs = *te.AutoInputs
		}
		if !setFlags["probe"] && te.Probe != nil {
			o.Probe = *te.Probe
		}
		if !setFlags["probe-commit"] && te.ProbeCommit != nil {
			o.ProbeCommit = *te.ProbeCommit
		}
		if !setFlags["probe-budget"] && te.ProbeBudgetSec > 0 {
			o.ProbeBudgetSec = te.ProbeBudgetSec
		}
		if !setFlags["read-only"] && te.ReadOnly != nil {
			o.ReadOnly = *te.ReadOnly
		}
		if len(te.Routes) > 0 {
			o.RouteSpecs = routeEntriesToSpecs(te.Routes)
		}
		out = append(out, ResolvedTarget{Name: name, Options: o})
	}
	return out
}

func routeEntriesToSpecs(entries []RouteEntry) []manifest.Route {
	var specs []manifest.Route
	for _, r := range entries {
		if r.Path == "" {
			continue
		}
		name := r.Name
		if name == "" {
			name = strings.Trim(r.Path, "/")
			if name == "" {
				name = "home"
			}
			name = strings.NewReplacer("/", "-", "?", "-", "=", "-").Replace(name)
		}
		specs = append(specs, manifest.Route{
			Name:            name,
			Path:            r.Path,
			ExpectComponent: r.ExpectComponent,
			ExpectStatus:    r.ExpectStatus,
			SideEffects:     r.SideEffects,
			Unsupported:     r.Unsupported,
			Steps:           r.Steps,
		})
	}
	return specs
}

func sanitizeTargetDir(name string) string {
	r := strings.NewReplacer("/", "-", "\\", "-", ":", "-", " ", "-", "?", "-", "*", "-")
	s := strings.Trim(r.Replace(name), "-")
	if s == "" {
		return "target"
	}
	return s
}

// WriteSample creates a starter loupe.yaml file.
func WriteSample(path string, force bool) error {
	if path == "" {
		path = "loupe.yaml"
	}
	if !force {
		if _, err := os.Stat(path); err == nil {
			return errors.New(path + " already exists (use --force to overwrite)")
		}
	}
	sample := `# Loupe visual testing configuration
url: http://localhost:8000/admin
out_dir: .loupe/latest
# cmd: "go run ."
concurrency: 8
dark: true
mobile: true
rtl: false

# Optional login credentials (or use panel.WithLoupe personas)
# login_url: http://localhost:8000/admin/login
# email: admin@example.com
# password: secret
`
	return os.WriteFile(path, []byte(sample), 0o644)
}
