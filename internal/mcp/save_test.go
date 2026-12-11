package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qalainau/loupe/internal/config"
	"github.com/qalainau/loupe/internal/manifest"
	"gopkg.in/yaml.v3"
)

var sampleItem = routeItem{Name: "name-keeps-input", Path: "/shop/create", Steps: []manifest.Step{
	{Action: "fill", Selector: `[id="form.name"]`, Value: "Ada $5 ${X}"},
	{Action: "assert_value", Selector: `[id="form.name"]`, Value: "Ada $5 ${X}"},
}}

// onlyAdded checks that before is untouched: every line of before is still there in order, and the extra lines are
// a single run of lines (the new entry).
func onlyAdded(t *testing.T, before, after string) []string {
	t.Helper()
	b, a := strings.SplitAfter(before, "\n"), strings.SplitAfter(after, "\n")
	i, j := 0, 0
	var added []string
	for j < len(a) {
		if i < len(b) && b[i] == a[j] {
			i++
			j++
			continue
		}
		added = append(added, a[j])
		j++
	}
	if i != len(b) {
		t.Fatalf("existing lines were changed or removed (matched %d of %d):\n%s", i, len(b), after)
	}
	return added
}

func routesOf(t *testing.T, src string) []routeItem {
	t.Helper()
	var doc struct {
		Routes []routeItem `yaml:"routes"`
	}
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		t.Fatalf("%v\n%s", err, src)
	}
	return doc.Routes
}

const richConfig = `# Loupe config
url: http://localhost:8000   # the app
dark: true

routes:
  # the home page
  - name: home
    path: /
    steps:
      - action: assert_text
        value: Welcome

  - name: list
    path: /items
    steps:
      - action: snap
  # a comment inside the list, after the last item

# options below
mobile: false
looks:
  contrast: {}
`

func TestUpsertAppendsAfterTheLastEntryOnly(t *testing.T) {
	out, res, err := upsertRoute([]byte(richConfig), sampleItem)
	if err != nil {
		t.Fatal(err)
	}
	added := onlyAdded(t, richConfig, string(out))
	if len(added) != res.added || res.replaced != 0 || len(added) != 9 {
		t.Fatalf("added %d lines, result %+v:\n%s", len(added), res, out)
	}
	got := routesOf(t, string(out))
	if len(got) != 3 || got[2].Name != "name-keeps-input" || got[2].Steps[0].Value != "Ada $$5 $${X}" {
		t.Fatalf("%+v", got)
	}
	// The new entry sits before the comment that closes the list and before the next top-level key.
	if i, j := strings.Index(string(out), "name-keeps-input"), strings.Index(string(out), "# options below"); i < 0 || j < i {
		t.Fatalf("the entry is not inside routes:\n%s", out)
	}
	// Dollar signs are doubled in the file, so they read back as typed once the config is loaded.
	if !strings.Contains(string(out), "Ada $$5 $${X}") {
		t.Fatalf("dollar signs must be escaped:\n%s", out)
	}
}

func TestUpsertReplacesTheSameRouteAndName(t *testing.T) {
	first, _, err := upsertRoute([]byte(richConfig), sampleItem)
	if err != nil {
		t.Fatal(err)
	}
	next := sampleItem
	next.Steps = []manifest.Step{{Action: "snap"}}
	out, res, err := upsertRoute(first, next)
	if err != nil {
		t.Fatal(err)
	}
	if res.replaced != 9 || res.added != 4 {
		t.Fatalf("%+v\n%s", res, out)
	}
	got := routesOf(t, string(out))
	if len(got) != 3 || len(got[2].Steps) != 1 || got[2].Steps[0].Action != "snap" {
		t.Fatalf("%+v", got)
	}
	// Everything outside the replaced entry is unchanged.
	if strings.Count(string(out), "# a comment inside the list") != 1 || !strings.HasSuffix(string(out), "contrast: {}\n") {
		t.Fatalf("%s", out)
	}
	// An entry with the same name on another path is a different scenario.
	other := sampleItem
	other.Path = "/elsewhere"
	out2, res2, err := upsertRoute(first, other)
	if err != nil || res2.replaced != 0 || len(routesOf(t, string(out2))) != 4 {
		t.Fatalf("%+v %v", res2, err)
	}
}

func TestUpsertReplacesAMiddleEntry(t *testing.T) {
	item := routeItem{Name: "home", Path: "/", Steps: []manifest.Step{{Action: "snap"}}}
	out, res, err := upsertRoute([]byte(richConfig), item)
	if err != nil || res.replaced != 5 {
		t.Fatalf("%+v %v\n%s", res, err, out)
	}
	if got := routesOf(t, string(out)); len(got) != 2 || got[0].Steps[0].Action != "snap" || got[1].Name != "list" {
		t.Fatalf("%+v", got)
	}
	if !strings.Contains(string(out), "# the home page\n") || !strings.Contains(string(out), "  - name: list") {
		t.Fatalf("%s", out)
	}
}

func TestUpsertShapes(t *testing.T) {
	cases := []struct {
		name, src string
		want      func(t *testing.T, before, after string)
	}{
		{"no routes key", "url: http://x\n# end\n", func(t *testing.T, b, a string) {
			if added := onlyAdded(t, b, a); len(added) != 10 || added[0] != "routes:\n" {
				t.Fatalf("%q", added)
			}
		}},
		{"no trailing newline", "url: http://x", nil},
		{"empty flow list", "url: http://x\nroutes: []   # none yet\ndark: true\n", func(t *testing.T, b, a string) {
			if !strings.Contains(a, "routes:   # none yet\n  - name: name-keeps-input") || !strings.Contains(a, "dark: true") {
				t.Fatal(a)
			}
		}},
		{"null routes", "url: http://x\nroutes:\ndark: true\n", func(t *testing.T, b, a string) {
			if len(onlyAdded(t, b, a)) != 9 {
				t.Fatal(a)
			}
		}},
		{"dash at column 0", "url: http://x\nroutes:\n- name: a\n  path: /a\n  steps:\n  - action: snap\ndark: true\n", func(t *testing.T, b, a string) {
			onlyAdded(t, b, a)
			if !strings.Contains(a, "\n- name: name-keeps-input\n  path:") {
				t.Fatalf("the new entry should follow the file's indentation:\n%s", a)
			}
		}},
		{"routes last", "url: http://x\nroutes:\n  - name: a\n    path: /a\n    steps:\n      - action: snap\n", func(t *testing.T, b, a string) {
			if len(onlyAdded(t, b, a)) != 9 {
				t.Fatal(a)
			}
		}},
		{"crlf", "url: http://x\r\nroutes:\r\n  - name: a\r\n    path: /a\r\n    steps:\r\n      - action: snap\r\n", func(t *testing.T, b, a string) {
			if strings.Contains(strings.ReplaceAll(a, "\r\n", ""), "\n") {
				t.Fatalf("mixed line endings: %q", a)
			}
		}},
	}
	for _, c := range cases {
		out, _, err := upsertRoute([]byte(c.src), sampleItem)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := routesOf(t, string(out))
		if len(got) == 0 || got[len(got)-1].Name != "name-keeps-input" {
			t.Fatalf("%s: %+v\n%s", c.name, got, out)
		}
		if c.want != nil {
			c.want(t, c.src, string(out))
		}
	}
}

func TestUpsertRefusesWhatItCannotEditSafely(t *testing.T) {
	for _, src := range []string{
		"routes: [{name: a, path: /a}]\n",
		"routes: nope\n",
		"- just\n- a list\n",
		"url: [unclosed\n",
	} {
		if _, _, err := upsertRoute([]byte(src), sampleItem); err == nil {
			t.Errorf("%q should be refused", src)
		}
	}
}

func TestSaveTextWritesOnlyAnAppendAndCreatesFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "loupe.yaml")
	if err := os.WriteFile(path, []byte(richConfig), 0o640); err != nil {
		t.Fatal(err)
	}
	args := `{"config":` + jsonString(path) + `,"route":"/shop/create","name":"name keeps input","steps":[{"action":"fill","selector":"#n","value":"a"},{"action":"assert_value","selector":"#n","value":"a"}]}`
	text, isErr := call(t, "loupe_save", args)
	if isErr || !strings.Contains(text, "appended 9 lines") {
		t.Fatalf("%v %s", isErr, text)
	}
	after, _ := os.ReadFile(path)
	onlyAdded(t, richConfig, string(after))
	if got := routesOf(t, string(after)); got[len(got)-1].Name != "name-keeps-input" {
		t.Fatalf("the name should become a slug: %+v", got)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v", st.Mode())
	}
	if leftovers, _ := filepath.Glob(filepath.Join(dir, ".loupe-save-*")); len(leftovers) > 0 {
		t.Fatalf("temporary files left behind: %v", leftovers)
	}
	again, _ := call(t, "loupe_save", args)
	if !strings.Contains(again, "replaced 9 lines with 9") {
		t.Fatal(again)
	}

	fresh := filepath.Join(dir, "new", "loupe.yaml")
	_ = os.MkdirAll(filepath.Dir(fresh), 0o755)
	if text, isErr := call(t, "loupe_save", `{"config":`+jsonString(fresh)+`,"route":"/a","name":"x","steps":[{"action":"snap"}]}`); !isErr || !strings.Contains(text, "pass url") {
		t.Fatalf("%v %s", isErr, text)
	}
	if text, isErr := call(t, "loupe_save", `{"config":`+jsonString(fresh)+`,"url":"http://localhost:1","route":"/a","name":"x","steps":[{"action":"snap"}]}`); isErr || !strings.Contains(text, "created") {
		t.Fatalf("%v %s", isErr, text)
	}
	created, _ := os.ReadFile(fresh)
	if !strings.HasPrefix(string(created), "url: http://localhost:1\nroutes:\n  - name: x") {
		t.Fatalf("%s", created)
	}

	// A bad step is refused before the file is looked at.
	before, _ := os.ReadFile(path)
	if text, isErr := call(t, "loupe_save", `{"config":`+jsonString(path)+`,"route":"/a","name":"x","steps":[{"action":"clik","selector":"#a"}]}`); !isErr || !strings.Contains(text, `did you mean "click"`) {
		t.Fatalf("%v %s", isErr, text)
	}
	if now, _ := os.ReadFile(path); string(now) != string(before) {
		t.Fatal("the file changed although the steps were invalid")
	}
}

func jsonString(s string) string {
	b, _ := yaml.Marshal(s) // a YAML scalar is a valid JSON string for these paths
	return `"` + strings.TrimSpace(strings.Trim(strings.TrimSpace(string(b)), `"'`)) + `"`
}

func TestSavedDollarSignsReadBackAsTyped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "loupe.yaml")
	if err := os.WriteFile(path, []byte(richConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	args := `{"config":` + jsonString(path) + `,"route":"/p","name":"cash","steps":[{"action":"fill","selector":"#n","value":"cost $5 ${X}"}]}`
	if text, isErr := call(t, "loupe_save", args); isErr {
		t.Fatal(text)
	}
	cfg, _, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	last := cfg.Routes[len(cfg.Routes)-1]
	if last.Name != "cash" || last.Steps[0].Value != "cost $5 ${X}" {
		t.Fatalf("%+v", last)
	}
}
