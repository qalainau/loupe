package mcp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/cdp"
)

// A two-step form: Next shows the second step, whose Create button is the only visible submit. A hidden user menu holds
// a sign-out form, which must never be taken for the submit button.
const wizardPage = `<!doctype html><title>Wizard</title>
<div class="fi-user-menu" style="display:none"><form action="/logout" method="post"><button type="submit">Sign out</button></form></div>
<form onsubmit="event.preventDefault();var s=document.createElement('div');s.setAttribute('role','status');s.textContent='Order saved';document.body.append(s);history.pushState({},'','/wizard/saved');document.title='Saved order'">
<div id="step1"><label for="who">Customer</label><input id="who" name="who"><button type="button" onclick="document.getElementById('step1').style.display='none';document.getElementById('step2').style.display='block'">Next</button></div>
<div id="step2" style="display:none"><label for="note">Note</label><input id="note" name="note"><button type="submit">Create</button></div>
</form>
<table><tbody><tr><td>a</td></tr><tr><td>b</td></tr></tbody></table>`

// A search box that filters its rows 300 ms after the last key.
const debouncePage = `<!doctype html><title>Posts</title>
<input id="q" type="search" placeholder="Search posts">
<table><tbody id="rows"><tr><td>Alpha post</td></tr><tr><td>Beta post</td></tr><tr><td>Gamma post</td></tr></tbody></table>
<script>
var t;document.getElementById('q').addEventListener('input',function(e){clearTimeout(t);var v=e.target.value.toLowerCase();
t=setTimeout(function(){document.querySelectorAll('#rows tr').forEach(function(r){r.style.display=r.textContent.toLowerCase().includes(v)?'':'none'})},300)});
</script>`

// Three rows with the same label and a random id each.
const repeaterPage = `<!doctype html><title>Items</title>
<form>
<div><label for="qty-8f3a91c2d4">Quantity</label><input id="qty-8f3a91c2d4" value="1"></div>
<div><label for="qty-1b7e55a0c9">Quantity</label><input id="qty-1b7e55a0c9" value="2"></div>
<div><label for="qty-c4d20f6e17">Quantity</label><input id="qty-c4d20f6e17" value="3"></div>
<button type="button">Add to order items</button>
<label><input type="checkbox" name="tags" value="laravel"> Laravel</label>
<label><input type="checkbox" name="tags" value="filament"> Filament</label>
</form>`

// Characters that look like plain text and are not: a non-breaking hyphen, a no-break space, a zero-width space.
const lookalikePage = "<!doctype html><title>Orders</title><p>OR‑649638</p><p>Total 10</p><p>Pa​id</p><table><tbody><tr><td>Shipped</td></tr><tr><td>Shipped</td></tr><tr><td>Cancelled</td></tr></tbody></table>"

// A search combobox whose list opens on click and filters as you type.
const comboPage = `<!doctype html><title>Combo</title>
<label for="c">Customer</label><input id="c" role="combobox" aria-controls="lb" aria-expanded="false" autocomplete="off">
<ul id="lb" role="listbox" hidden><li role="option">Ada</li><li role="option">Grace</li></ul>
<script>
var c=document.getElementById('c'),lb=document.getElementById('lb');
c.addEventListener('click',function(){lb.hidden=false;c.setAttribute('aria-expanded','true')});
c.addEventListener('input',function(){lb.hidden=false;c.setAttribute('aria-expanded','true');lb.querySelectorAll('li').forEach(function(li){li.hidden=!li.textContent.toLowerCase().includes(c.value.toLowerCase())})});
</script>`

func authoringServer(t *testing.T) *httptest.Server {
	t.Helper()
	if _, err := cdp.FindChrome(); err != nil {
		t.Skip(err)
	}
	mux := http.NewServeMux()
	page := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			fmt.Fprint(w, body)
		}
	}
	mux.HandleFunc("/wizard", page(wizardPage))
	mux.HandleFunc("/wizard/saved", page(wizardPage))
	mux.HandleFunc("/debounce", page(debouncePage))
	mux.HandleFunc("/repeater", page(repeaterPage))
	mux.HandleFunc("/lookalike", page(lookalikePage))
	mux.HandleFunc("/combo", page(comboPage))
	mux.HandleFunc("/form", page(formPage))
	mux.HandleFunc("/list", page(listPage))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func tryText(t *testing.T, srv *httptest.Server, route, steps string) string {
	t.Helper()
	text, isErr := call(t, "loupe_try", fmt.Sprintf(`{"url":%q,"route":%q,"steps":%s}`, srv.URL, route, steps))
	if isErr {
		t.Fatalf("%s: %s", route, text)
	}
	return text
}

func TestSubmitIgnoresHiddenSignOutAndTheSecondStepWorks(t *testing.T) {
	srv := authoringServer(t)
	inCleanDir(t)
	// On step 1 the only submit buttons are hidden: say so, and offer the visible buttons, not the sign-out button.
	first := tryText(t, srv, "/wizard", `[{"action":"submit"}]`)
	if !strings.HasPrefix(first, `FAIL at step 1 (submit): no visible submit button; visible buttons: "Next"`) || strings.Contains(strings.ToLower(first), "sign out") {
		t.Fatal(first)
	}
	// After Next the Create button is the submit; the reply says where the page ended.
	done := tryText(t, srv, "/wizard", `[{"action":"fill","label":"Customer","value":"Ada"},{"action":"click","text":"Next"},{"action":"submit"},{"action":"assert_text","value":"Order saved"}]`)
	if !strings.HasPrefix(done, "PASS (4 steps)") {
		t.Fatal(done)
	}
	for _, want := range []string{"url: /wizard/saved\n", "title: Saved order\n", `notifications: "Order saved"`, "table: 2 rows"} {
		if !strings.Contains(done, want) {
			t.Errorf("missing %q in:\n%s", want, done)
		}
	}
	if i := strings.Index(done, "url: "); len(done[i:]) > 400 {
		t.Errorf("the state is %d bytes", len(done[i:]))
	}
	// A page that stays on the route does not repeat the url.
	same := tryText(t, srv, "/wizard", `[{"action":"fill","label":"Customer","value":"Ada"}]`)
	if strings.Contains(same, "url: ") || !strings.Contains(same, "title: Wizard") {
		t.Fatal(same)
	}
}

func TestInspectAfterStepsReadsTheLaterStep(t *testing.T) {
	srv := authoringServer(t)
	inCleanDir(t)
	plain, _ := call(t, "loupe_inspect", fmt.Sprintf(`{"url":%q,"route":"/wizard"}`, srv.URL))
	if !strings.Contains(plain, "note | Note | text | no | hidden | - | #note") || strings.Contains(plain, "Create | submit") {
		t.Fatalf("the second step is hidden at first:\n%s", plain)
	}
	text, isErr := call(t, "loupe_inspect", fmt.Sprintf(`{"url":%q,"route":"/wizard","steps":[{"action":"click","text":"Next"}]}`, srv.URL))
	if isErr {
		t.Fatal(text)
	}
	for _, want := range []string{"state after 1 steps", "note | Note | text | no | - | - | #note", "Create | submit"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if len(text) > 4096 {
		t.Fatalf("%d bytes", len(text))
	}
	bad, isErr := call(t, "loupe_inspect", fmt.Sprintf(`{"url":%q,"route":"/wizard","steps":[{"action":"click","text":"Nowhere"}]}`, srv.URL))
	if isErr || !strings.Contains(bad, "FAIL at step 1 (click text:Nowhere)") || !strings.Contains(bad, "nothing was inspected") {
		t.Fatalf("%v %s", isErr, bad)
	}
}

func TestAssertAfterFillWaitsForTheDebouncedSearch(t *testing.T) {
	srv := authoringServer(t)
	inCleanDir(t)
	text := tryText(t, srv, "/debounce", `[{"action":"assert_count","selector":"tbody tr","value":"3"},{"action":"fill","selector":"#q","value":"alpha"},{"action":"assert_no_text","selector":"tbody","value":"Beta post"},{"action":"assert_count","selector":"tbody tr","value":"1"},{"action":"assert_text","selector":"tbody","value":"Alpha post"}]`)
	if !strings.HasPrefix(text, "PASS (5 steps)") {
		t.Fatal(text)
	}
}

func TestAssertCountAndScopedTextSayWhatTheyFound(t *testing.T) {
	srv := authoringServer(t)
	inCleanDir(t)
	count := tryText(t, srv, "/lookalike", `[{"action":"assert_count","selector":"tbody tr","text":"Shipped","value":"3"}]`)
	if !strings.HasPrefix(count, `FAIL at step 1 (assert_count tbody tr): expected 3 visible tbody tr containing "Shipped", got 2`) {
		t.Fatal(count)
	}
	ok := tryText(t, srv, "/lookalike", `[{"action":"assert_count","selector":"tbody tr","text":"Shipped","value":"2"},{"action":"assert_count","selector":"tbody tr","value":">=3"},{"action":"assert_count","selector":".nothing","value":"0"},{"action":"assert_no_text","selector":"tbody","value":"Paid"},{"action":"assert_text","selector":"tbody","value":"Cancelled"}]`)
	if !strings.HasPrefix(ok, "PASS (5 steps)") {
		t.Fatal(ok)
	}
	scoped := tryText(t, srv, "/lookalike", `[{"action":"assert_no_text","selector":"tbody","value":"Cancelled"}]`)
	if !strings.HasPrefix(scoped, `FAIL at step 1 (assert_no_text tbody): unexpected text still present: Cancelled in tbody`) {
		t.Fatal(scoped)
	}
	gone := tryText(t, srv, "/lookalike", `[{"action":"assert_text","selector":"#nope","value":"x"}]`)
	if !strings.Contains(gone, "selector matches nothing: #nope") {
		t.Fatal(gone)
	}
}

func TestTextComparesLookalikeCharacters(t *testing.T) {
	srv := authoringServer(t)
	inCleanDir(t)
	text := tryText(t, srv, "/lookalike", `[{"action":"assert_text","value":"OR-649638"},{"action":"assert_text","value":"Total 10"},{"action":"assert_text","value":"Paid"},{"action":"wait_text","value":"OR-6496"},{"action":"assert_no_text","value":"OR-1"}]`)
	if !strings.HasPrefix(text, "PASS (5 steps)") {
		t.Fatal(text)
	}
	read := tryText(t, srv, "/lookalike", `[{"action":"read","value":"document.querySelector('p').textContent.split('').map(c=>c.charCodeAt(0).toString(16)).join(' ')"}]`)
	if !strings.Contains(read, "read 1: \"4f 52 2011 ") {
		t.Fatal(read)
	}
}

func TestRepeatedRowsAreNamedByPlace(t *testing.T) {
	srv := authoringServer(t)
	inCleanDir(t)
	insp, _ := call(t, "loupe_inspect", fmt.Sprintf(`{"url":%q,"route":"/repeater"}`, srv.URL))
	for _, want := range []string{`Quantity (1 of 3; add "nth": 1) | text | no | - | 1 | label=Quantity nth=1`, `Quantity (3 of 3; add "nth": 3)`, "label=Quantity nth=2",
		"| [name=\"tags\"][value=\"laravel\"]", "| [name=\"tags\"][value=\"filament\"]"} {
		if !strings.Contains(insp, want) {
			t.Errorf("missing %q in:\n%s", want, insp)
		}
	}
	text := tryText(t, srv, "/repeater", `[{"action":"fill","label":"Quantity","nth":2,"value":"20"},{"action":"assert_value","label":"Quantity","nth":2,"value":"20"},{"action":"assert_value","label":"Quantity","nth":3,"value":"3"},{"action":"assert_value","selector":"input[id^=qty]","nth":1,"value":"1"}]`)
	if !strings.HasPrefix(text, "PASS (4 steps)") {
		t.Fatal(text)
	}
	out := tryText(t, srv, "/repeater", `[{"action":"fill","label":"Quantity","nth":4,"value":"1"}]`)
	if !strings.Contains(out, `nth 4 is out of range: label "Quantity" matches 3`) {
		t.Fatal(out)
	}
	many := tryText(t, srv, "/repeater", `[{"action":"fill","label":"Quantity","value":"1"}]`)
	if !strings.Contains(many, `or nth to pick one (1 to 3)`) {
		t.Fatal(many)
	}
	bad, isErr := call(t, "loupe_try", fmt.Sprintf(`{"url":%q,"route":"/repeater","steps":[{"action":"click","selector":"input >> nth=1"}]}`, srv.URL))
	if !isErr || !strings.Contains(bad, `use the "nth" key`) {
		t.Fatalf("%v %s", isErr, bad)
	}
}

func TestStateAssertionsAcceptALabel(t *testing.T) {
	srv := authoringServer(t)
	inCleanDir(t)
	text := tryText(t, srv, "/repeater", `[{"action":"assert_unchecked","label":"Laravel"},{"action":"check","label":"Laravel"},{"action":"assert_checked","label":"Laravel"},{"action":"assert_enabled","label":"Filament"},{"action":"assert_visible","label":"Filament"},{"action":"assert_hidden","label":"Nothing here"},{"action":"assert_visible","text":"Add to order items"}]`)
	if !strings.HasPrefix(text, "PASS (7 steps)") {
		t.Fatal(text)
	}
	fail := tryText(t, srv, "/repeater", `[{"action":"assert_checked","label":"Filament"}]`)
	if !strings.HasPrefix(fail, "FAIL at step 1 (assert_checked label:Filament): expected checked, got unchecked") {
		t.Fatal(fail)
	}
}

func TestMissingTargetsNameTheNearOnes(t *testing.T) {
	srv := authoringServer(t)
	inCleanDir(t)
	text := tryText(t, srv, "/repeater", `[{"action":"click","text":"Add to items"}]`)
	if !strings.HasPrefix(text, `FAIL at step 1 (click text:Add to items): no clickable element with text "Add to items"; closest: "Add to order items"`) {
		t.Fatal(text)
	}
	far := tryText(t, srv, "/repeater", `[{"action":"click","text":"Zebra"}]`)
	if !strings.Contains(far, `no clickable element with text "Zebra"; visible buttons: "Add to order items"`) {
		t.Fatal(far)
	}
	label := tryText(t, srv, "/repeater", `[{"action":"fill","label":"Amount","value":"1"}]`)
	if !strings.Contains(label, `no field with label "Amount"; visible fields: "Quantity"`) {
		t.Fatal(label)
	}
}

func TestReadReportsWithoutChecking(t *testing.T) {
	srv := authoringServer(t)
	inCleanDir(t)
	text := tryText(t, srv, "/repeater", `[{"action":"read","value":"document.querySelectorAll('input').length"},{"action":"read","selector":"input[id^=qty]"},{"action":"read","text":"Add"},{"action":"read","value":"({a:1})"}]`)
	for _, want := range []string{"PASS (4 steps)", "read 1: 5\n", `read 2: 3 matches: "1", "2", "3"`, `read 3: 1 clickable: "Add to order items"`, `read 4: {"a":1}`} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	bad, isErr := call(t, "loupe_try", fmt.Sprintf(`{"url":%q,"route":"/repeater","steps":[{"action":"read"}]}`, srv.URL))
	if !isErr || !strings.Contains(bad, "read needs value") {
		t.Fatalf("%v %s", isErr, bad)
	}
}

func TestPageProblemsOnlyAfterTheBrowserStoppedTheForm(t *testing.T) {
	srv := authoringServer(t)
	inCleanDir(t)
	pristine := tryText(t, srv, "/form", `[{"action":"assert_text","value":"nope"}]`)
	if !strings.HasPrefix(pristine, `FAIL at step 1 (assert_text nope): text "nope" not found`) || strings.Contains(pristine, "validation") {
		t.Fatal(pristine)
	}
	stopped := tryText(t, srv, "/form", `[{"action":"click","text":"Save"},{"action":"assert_text","value":"nope"}]`)
	if !strings.Contains(stopped, `browser validation stopped the submit at "Name": `) {
		t.Fatal(stopped)
	}
}

func TestSelectSaysWhetherTheListOpenedOrTheSearchFoundNothing(t *testing.T) {
	srv := authoringServer(t)
	inCleanDir(t)
	text := tryText(t, srv, "/combo", `[{"action":"select","label":"Customer","value":"Nobody Here"}]`)
	if !strings.Contains(text, `the list opened but the search for "Nobody Here" returned no options`) {
		t.Fatal(text)
	}
	closed := tryText(t, srv, "/list", `[{"action":"select","label":"Plan","value":"Pro"}]`)
	if !strings.Contains(closed, "the list did not open") {
		t.Fatal(closed)
	}
}

func TestFillOnAQuietPageWaitsLittle(t *testing.T) {
	srv := authoringServer(t)
	inCleanDir(t)
	tg, err := loadTarget("", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	steps, err := validateScenario("/form", []byte(`[{"action":"fill","selector":"#name","value":"Ada"},{"action":"check","label":"Gift"},{"action":"fill","selector":"#name","value":"Grace"}]`))
	if err != nil {
		t.Fatal(err)
	}
	rep, err := runOnce(context.Background(), tg, "/form", "timing", steps, func(*audit.Options) {})
	if err != nil {
		t.Fatal(err)
	}
	for i, st := range rep.Shots[0].Steps {
		t.Logf("step %d %s: %d ms", i+1, st.Action, st.DurationMs)
		if st.DurationMs > 450 {
			t.Errorf("step %d %s took %d ms on a page where nothing happens", i+1, st.Action, st.DurationMs)
		}
	}
}
