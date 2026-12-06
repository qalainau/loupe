package config

import (
	"encoding/json"
	"errors"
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
	Personas    map[string]PersonaEntry  `yaml:"personas" json:"personas"`
	Routes      []RouteEntry             `yaml:"routes" json:"routes"`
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
	Name            string          `yaml:"name" json:"name"`
	Path            string          `yaml:"path" json:"path"`
	ExpectComponent string          `yaml:"expect_component" json:"expect_component"`
	Steps           []manifest.Step `yaml:"steps" json:"steps"`
}

// DefaultNames are checked in order when --config is omitted.
var DefaultNames = []string{"loupe.yaml", "loupe.yml", "loupe.json"}

// Load reads a loupe config file from explicitPath or searches DefaultNames in cwd.
// Returns (nil, "", nil) if no config file exists and explicitPath == "".
func Load(explicitPath string) (*File, string, error) {
	path := explicitPath
	if path == "" {
		for _, name := range DefaultNames {
			if _, err := os.Stat(name); err == nil {
				path = name
				break
			}
		}
		if path == "" {
			return nil, "", nil
		}
	}

	b, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}

	// Expand ${VAR} references from process env and optional local .env.loupe (never committed).
	dotEnv := loadDotEnv(filepath.Join(filepath.Dir(path), ".env.loupe"))
	expanded := os.Expand(string(b), func(key string) string {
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
	if !setFlags["read-only"] && f.ReadOnly {
		opts.ReadOnly = true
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
	if !setFlags["routes"] && len(f.Routes) > 0 && len(opts.Routes) == 0 && len(opts.RouteSpecs) == 0 {
		for _, r := range f.Routes {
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
			opts.RouteSpecs = append(opts.RouteSpecs, manifest.Route{
				Name:            name,
				Path:            r.Path,
				ExpectComponent: r.ExpectComponent,
				Steps:           r.Steps,
			})
		}
	}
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
