package mcp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qalainau/loupe/internal/cdp"
)

const homePage = `<!doctype html><title>Home</title><nav><a href="/form">Orders</a> <a href="/many">Many</a> <a href="/plain">Plain</a></nav><h1>Home</h1>`

const listPage = `<!doctype html><title>Items</title><header role="banner"><nav><a href="/">Home</a></nav><input aria-label="Search" placeholder="Search"></header>
<main><input id="q" type="search" placeholder="Search"><label for="plan">Plan</label>
<button type="button" id="plan" aria-haspopup="listbox" aria-controls="plan-list">Basic</button><ul id="plan-list" role="listbox" hidden><li role="option">Basic</li></ul>
<table><thead><tr><th>Name</th><th>Qty</th></tr></thead><tbody><tr><td>Alpha</td><td>3</td></tr><tr><td>Beta</td><td>7</td></tr></tbody></table></main>`

const formPage = `<!doctype html><title>New order</title><nav><a href="/">Home</a></nav>
<form onsubmit="return false">
<label for="name">Name *</label><input id="name" name="name" required maxlength="20">
<label>Nick<input type="text"></label>
<label>Quantity<input name="qty" type="number" min="1" max="9" value="5"></label>
<select name="kind" aria-label="Kind"><option>a</option><option>b</option></select>
<input type="text">
<input type="checkbox" id="opt-4f9a2b7c1d"><label for="opt-4f9a2b7c1d">Gift</label>
<button type="submit">Save</button>
<button type="button" id="open" aria-haspopup="dialog">Details</button>
<button type="button" id="boom" onclick="setTimeout(function(){throw new Error('kaboom')},0);fetch('/missing')">Boom</button>
<a class="fi-btn" href="/plain">Cancel</a>
</form>
<table><tbody><tr><td><input type="checkbox"></td></tr></tbody></table>
<canvas width="300" height="150"></canvas>`

func browserServer(t *testing.T) *httptest.Server {
	t.Helper()
	if _, err := cdp.FindChrome(); err != nil {
		t.Skip(err)
	}
	mux := http.NewServeMux()
	page := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Cache-Control", "no-store")
			fmt.Fprint(w, body)
		}
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		page(homePage)(w, r)
	})
	mux.HandleFunc("/form", page(formPage))
	mux.HandleFunc("/list", page(listPage))
	mux.HandleFunc("/plain", page(`<!doctype html><title>Plain</title><p>Nothing to fill in</p>`))
	var many strings.Builder
	many.WriteString(`<!doctype html><title>Many</title><form>`)
	for i := 1; i <= 120; i++ {
		fmt.Fprintf(&many, `<label for="field-number-%d">Field number %d</label><input id="field-number-%d" name="field_number_%d" maxlength="50">`, i, i, i, i)
	}
	many.WriteString(`</form>`)
	mux.HandleFunc("/many", page(many.String()))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func inCleanDir(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	old, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
}

func TestInspectOnARealPage(t *testing.T) {
	srv := browserServer(t)
	inCleanDir(t)
	text, isErr := call(t, "loupe_inspect", `{"url":"`+srv.URL+`","route":"/form"}`)
	if isErr {
		t.Fatal(text)
	}
	if len(text) > 4096 {
		t.Fatalf("%d bytes", len(text))
	}
	for _, want := range []string{
		`name | Name | text | yes | maxlength=20 | - | #name`,
		`qty | Quantity | number | no | min=1, max=9 | 5 | [name="qty"]`,
		`Nick | text | no | - | - | label=Nick`,
		`kind | Kind | select | no | options=2 | a | [name="kind"]`,
		`- | Gift | checkbox | no | - | unchecked | label=Gift`,
		`Save | submit | text=Save`,
		`Details | opens dialog | #open`,
		`Cancel | link | text=Cancel`,
		`editable surfaces: 1 canvas 300x150`,
		`scenarios on this route: none`,
		`1 controls without a stable selector were left out: input[type=text]`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "nth-child") || strings.Contains(text, "opt-4f9a2b7c1d") || strings.Contains(text, "html > body") {
		t.Errorf("a positional or generated selector leaked:\n%s", text)
	}
	if text, isErr := call(t, "loupe_inspect", `{"url":"`+srv.URL+`","route":"form"}`); !isErr || !strings.Contains(text, "must start with /") {
		t.Fatalf("%v %s", isErr, text)
	}
}

func TestInspectPagesLongListsAndKeepsTheLimit(t *testing.T) {
	srv := browserServer(t)
	inCleanDir(t)
	first, _ := call(t, "loupe_inspect", `{"url":"`+srv.URL+`","route":"/many"}`)
	if len(first) > 4096 || !strings.Contains(first, `more fields (pass "section":"fields","offset":`) {
		t.Fatalf("%d bytes:\n%s", len(first), first)
	}
	seen := strings.Count(first, "\nfield_number_") + 0
	offset := seen
	for round := 0; round < 12 && offset < 120; round++ {
		next, isErr := call(t, "loupe_inspect", fmt.Sprintf(`{"url":%q,"route":"/many","section":"fields","offset":%d}`, srv.URL, offset))
		if isErr || len(next) > 4096 {
			t.Fatalf("%v %d bytes", isErr, len(next))
		}
		if !strings.Contains(next, fmt.Sprintf("field_number_%d | Field number %d", offset+1, offset+1)) {
			t.Fatalf("offset %d did not continue the list:\n%s", offset, next)
		}
		offset += strings.Count(next, "\nfield_number_")
		if !strings.Contains(next, "more fields") {
			break
		}
	}
	if offset != 120 {
		t.Fatalf("paging reached %d of 120 fields", offset)
	}
}

func TestOverviewMapsThePages(t *testing.T) {
	srv := browserServer(t)
	inCleanDir(t)
	text, isErr := call(t, "loupe_overview", `{"url":"`+srv.URL+`"}`)
	if isErr {
		t.Fatal(text)
	}
	for _, want := range []string{"/form  form: 5 fields (1 required)  actions: 3  editable surfaces: 1", "/many  form: 120 fields (0 required)", "\n/plain\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if len(text) > 3072 {
		t.Fatalf("%d bytes", len(text))
	}
	limited, _ := call(t, "loupe_overview", `{"url":"`+srv.URL+`","limit":2}`)
	if !strings.Contains(limited, "more routes not opened (limit 2") {
		t.Fatal(limited)
	}
}

func TestTryReportsPassAndTheFailingStep(t *testing.T) {
	srv := browserServer(t)
	inCleanDir(t)
	pass, isErr := call(t, "loupe_try", `{"url":"`+srv.URL+`","route":"/form","steps":[{"action":"fill","selector":"#name","value":"Ada"},{"action":"assert_value","selector":"#name","value":"Ada"}]}`)
	if isErr || !strings.HasPrefix(pass, "PASS (2 steps)\nscreenshot: ") {
		t.Fatalf("%v %s", isErr, pass)
	}
	if path := strings.TrimSpace(strings.SplitN(strings.SplitN(pass, "screenshot: ", 2)[1], "\n", 2)[0]); !fileExists(path) {
		t.Fatalf("no screenshot at %q", path)
	}
	fail, _ := call(t, "loupe_try", `{"url":"`+srv.URL+`","route":"/form","steps":"- action: fill\n  selector: '#name'\n  value: Ada\n- action: assert_value\n  selector: '#name'\n  value: Grace\n"}`)
	if !strings.HasPrefix(fail, `FAIL at step 2 (assert_value #name): expected value "Grace", got "Ada"`) || !strings.Contains(fail, "screenshot: ") {
		t.Fatal(fail)
	}
	errs, _ := call(t, "loupe_try", `{"url":"`+srv.URL+`","route":"/form","steps":[{"action":"click","selector":"#boom"},{"action":"wait_text","value":"never shown"}]}`)
	if !strings.Contains(errs, "FAIL at step 2 (wait_text") || !strings.Contains(errs, "exception: ") || !strings.Contains(errs, "kaboom") || !strings.Contains(errs, "http: ") {
		t.Fatal(errs)
	}
	if lines := strings.Count(errs, "\n"); lines > 14 {
		t.Fatalf("%d lines", lines)
	}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func TestSaveWithRunSavesOnlyAPass(t *testing.T) {
	srv := browserServer(t)
	inCleanDir(t)
	path := filepath.Join(t.TempDir(), "loupe.yaml")
	if err := os.WriteFile(path, []byte("url: "+srv.URL+"\n# keep me\nroutes:\n  - name: home\n    path: /\n    steps:\n      - action: snap\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	bad, isErr := call(t, "loupe_save", `{"config":`+jsonString(path)+`,"route":"/form","name":"wrong","run":true,"steps":[{"action":"fill","selector":"#name","value":"Ada"},{"action":"assert_value","selector":"#name","value":"Grace"}]}`)
	if isErr || !strings.HasPrefix(bad, "NOT SAVED") || !strings.Contains(bad, "FAIL at step 2") {
		t.Fatalf("%v %s", isErr, bad)
	}
	if now, _ := os.ReadFile(path); string(now) != string(before) {
		t.Fatal("a failing scenario must not be saved")
	}
	good, isErr := call(t, "loupe_save", `{"config":`+jsonString(path)+`,"route":"/form","name":"right","run":true,"steps":[{"action":"fill","selector":"#name","value":"Ada"},{"action":"assert_value","selector":"#name","value":"Ada"}]}`)
	if isErr || !strings.HasPrefix(good, "PASS (2 steps)") || !strings.Contains(good, "appended") {
		t.Fatalf("%v %s", isErr, good)
	}
	after, _ := os.ReadFile(path)
	onlyAdded(t, string(before), string(after))
	// The saved scenario is now counted on its route.
	text, _ := call(t, "loupe_inspect", `{"config":`+jsonString(path)+`,"route":"/form"}`)
	if !strings.Contains(text, "scenarios on this route: right") {
		t.Fatal(text)
	}
	ov, _ := call(t, "loupe_overview", `{"config":`+jsonString(path)+`}`)
	if !strings.Contains(ov, "scenarios: 1") {
		t.Fatal(ov)
	}
	check, isErr := call(t, "loupe_check", `{"config":`+jsonString(path)+`,"detail":"failed","dark":false,"mobile":false}`)
	if isErr || !strings.Contains(check, "PASS 2") || !strings.Contains(check, "report: ") || len(check) > 1500 {
		t.Fatalf("%v %s", isErr, check)
	}
	_ = context.Background
}
