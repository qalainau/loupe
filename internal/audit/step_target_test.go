package audit

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

const targetFixture = `<!doctype html><title>fixture</title>
<header class="fi-topbar"><input aria-label="Search" placeholder="Search everything"></header>
<main>
<input id="table-search" type="search" placeholder="Search">
<form onsubmit="event.preventDefault();document.title='submitted'">
  <button type="submit" style="display:none">Hidden save</button>
  <label for="nm">Name</label><input id="nm">
  <label>Plan</label>
  <button type="button" id="plan" aria-haspopup="listbox" aria-controls="plan-list" aria-expanded="false">Select an option</button>
  <div id="plan-panel" hidden><input id="plan-q" aria-controls="plan-list" placeholder="Start typing"><ul id="plan-list" role="listbox"></ul></div>
  <ul id="menu"><li role="option">Alpha Group</li><li role="option">Alpha Ltd</li><li role="option">Beta</li></ul>
  <div style="height:3000px"></div>
  <button type="submit" id="save">Save</button>
</form>
<input type="checkbox" id="chk"><button id="off" disabled>Off</button><div id="gone" style="display:none"><button id="inner">Inner</button></div>
<div id="over" style="position:relative"><button id="under">under</button><span id="cover" style="position:absolute;inset:0">cover</span></div>
</main>
<script>
const names = ['Basic', 'Pro', 'Pro Max'];
const trig = document.getElementById('plan'), panel = document.getElementById('plan-panel'), q = document.getElementById('plan-q'), list = document.getElementById('plan-list');
const render = () => { list.innerHTML = ''; names.filter(n => n.toLowerCase().includes(q.value.toLowerCase())).forEach(n => { const li = document.createElement('li'); li.setAttribute('role', 'option'); li.textContent = n; li.onclick = () => { trig.textContent = n; panel.hidden = true; trig.setAttribute('aria-expanded', 'false'); }; list.append(li); }); };
trig.onclick = () => { panel.hidden = !panel.hidden; trig.setAttribute('aria-expanded', String(!panel.hidden)); if (!panel.hidden) { render(); q.focus(); } };
q.oninput = () => setTimeout(render, 80);
document.querySelectorAll('#menu li').forEach(li => li.onclick = () => document.body.dataset.picked = li.textContent);
</script>`

func runTargetSteps(t *testing.T, strict bool, steps ...manifest.Step) ShotResult {
	t.Helper()
	if _, err := cdp.FindChrome(); err != nil {
		t.Skip(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, targetFixture)
	}))
	defer srv.Close()
	rep, err := Run(context.Background(), Options{BaseURL: srv.URL, OutDir: t.TempDir(), StrictTargets: strict, Concurrency: 1,
		RouteSpecs: []manifest.Route{{Name: "t", Path: "/", Steps: steps}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Shots) == 0 {
		t.Fatal("no shot")
	}
	return rep.Shots[0]
}

func failedStep(shot ShotResult) string {
	for _, st := range shot.Steps {
		if !st.OK {
			return st.Action + ": " + st.Error
		}
	}
	return ""
}

func TestSameLabelFailsWhenStrictAndWarnsOtherwise(t *testing.T) {
	step := manifest.Step{Action: "fill", Label: "Search", Value: "x"}
	got := failedStep(runTargetSteps(t, true, step))
	if !strings.Contains(got, `label "Search" matches 2 controls: `) || !strings.Contains(got, `[aria-label="Search"] (in topbar)`) || !strings.Contains(got, "#table-search") || !strings.HasSuffix(got, "use selector, or nth to pick one (1 to 2)") {
		t.Fatalf("strict: %q", got)
	}
	shot := runTargetSteps(t, false, step)
	if failedStep(shot) != "" || shot.Status != "WARN" || shot.Steps[0].Note == "" || !strings.Contains(strings.Join(shot.Issues, "\n"), `label "Search" matches 2 controls`) {
		t.Fatalf("non-strict: status %s issues %v steps %+v", shot.Status, shot.Issues, shot.Steps)
	}
	if got := failedStep(runTargetSteps(t, true, manifest.Step{Action: "fill", Label: "Name", Value: "x"})); got != "" {
		t.Fatalf("a unique label must pass: %s", got)
	}
}

func TestSubmitScrollsAndSkipsHiddenButtons(t *testing.T) {
	shot := runTargetSteps(t, true,
		manifest.Step{Action: "submit"},
		manifest.Step{Action: "assert_eval", Value: "document.title==='submitted'"})
	if got := failedStep(shot); got != "" {
		t.Fatal(got)
	}
	got := failedStep(runTargetSteps(t, true, manifest.Step{Action: "click", Selector: "#inner"}))
	if !strings.Contains(got, "not visible (display:none on <div>)") {
		t.Fatalf("hidden: %q", got)
	}
	if got := failedStep(runTargetSteps(t, true, manifest.Step{Action: "click", Selector: "#off"})); !strings.Contains(got, "target is disabled") {
		t.Fatalf("disabled: %q", got)
	}
	if got := failedStep(runTargetSteps(t, true, manifest.Step{Action: "click", Selector: "#under"})); !strings.Contains(got, "target is covered by [id=\"cover\"]") && !strings.Contains(got, "target is covered by #cover") {
		t.Fatalf("covered: %q", got)
	}
}

func TestTextWithSelectorAndOptionText(t *testing.T) {
	shot := runTargetSteps(t, true,
		manifest.Step{Action: "click", Selector: "[role=option]", Text: "Alpha Ltd"},
		manifest.Step{Action: "assert_eval", Value: "document.body.dataset.picked==='Alpha Ltd'"},
		manifest.Step{Action: "click", Text: "Beta"},
		manifest.Step{Action: "assert_eval", Value: "document.body.dataset.picked==='Beta'"})
	if got := failedStep(shot); got != "" {
		t.Fatal(got)
	}
	got := failedStep(runTargetSteps(t, true, manifest.Step{Action: "click", Selector: "#menu [role=option]", Text: "Gamma"}))
	if got != `click: no #menu [role=option] with text "Gamma"; found: "Alpha Group", "Alpha Ltd", "Beta"` {
		t.Fatalf("%q", got)
	}
	got = failedStep(runTargetSteps(t, true, manifest.Step{Action: "click", Selector: "text=Beta"}))
	if !strings.HasPrefix(got, "click: selector is not valid CSS: text=Beta; to match by text add") {
		t.Fatalf("%q", got)
	}
	got = failedStep(runTargetSteps(t, true, manifest.Step{Action: "click", Selector: `[role="option"]:has-text("Beta")`}))
	if !strings.Contains(got, "selector is not valid CSS") {
		t.Fatalf("%q", got)
	}
}

func TestSelectOpensAListbox(t *testing.T) {
	shot := runTargetSteps(t, true,
		manifest.Step{Action: "select", Selector: "#plan", Value: "Pro Max"},
		manifest.Step{Action: "assert_eval", Value: "document.getElementById('plan').textContent==='Pro Max' && document.getElementById('plan').getAttribute('aria-expanded')==='false'"})
	if got := failedStep(shot); got != "" {
		t.Fatal(got)
	}
	got := failedStep(runTargetSteps(t, true, manifest.Step{Action: "select", Selector: "#plan", Value: "Enterprise"}))
	if !strings.Contains(got, `no option "Enterprise" in the list of #plan; no options are shown`) && !strings.Contains(got, `options: `) {
		t.Fatalf("%q", got)
	}
	got = failedStep(runTargetSteps(t, true, manifest.Step{Action: "select", Selector: "#nm", Value: "x"}))
	if !strings.Contains(got, "not a <select> or a listbox") {
		t.Fatalf("%q", got)
	}
}

func TestFailureMessagesCarryTheActualValue(t *testing.T) {
	cases := []struct {
		step manifest.Step
		want string
	}{
		{manifest.Step{Action: "assert_checked", Selector: "#chk"}, "expected checked, got unchecked"},
		{manifest.Step{Action: "assert_disabled", Selector: "#nm"}, "expected disabled, got enabled"},
		{manifest.Step{Action: "assert_required", Selector: "#nm"}, "expected required, got optional"},
		{manifest.Step{Action: "assert_order", Selector: "#menu", Value: `["#menu li:nth-child(2)","#menu li:nth-child(1)"]`}, "got #menu li:nth-child(1), #menu li:nth-child(2)"},
		{manifest.Step{Action: "assert_eval", Value: "document.title.length-7"}, "-> 0"},
		{manifest.Step{Action: "assert_text", Value: "nope"}, `text "nope" not found`},
	}
	for _, c := range cases {
		got := failedStep(runTargetSteps(t, true, c.step))
		if !strings.Contains(got, c.want) {
			t.Errorf("%s: %q does not contain %q", c.step.Action, got, c.want)
		}
	}
}

func TestUniqueValueIsTheSameWithinARun(t *testing.T) {
	shot := runTargetSteps(t, true,
		manifest.Step{Action: "fill", Selector: "#nm", Value: "probe-{{unique}}@example.com"},
		manifest.Step{Action: "assert_eval", Value: "/^probe-[a-z0-9]{6}@example\\.com$/.test(document.getElementById('nm').value)"},
		manifest.Step{Action: "fill", Selector: "#table-search", Value: "{{unique}}"},
		manifest.Step{Action: "assert_eval", Value: "document.getElementById('nm').value.includes(document.getElementById('table-search').value)"})
	if got := failedStep(shot); got != "" {
		t.Fatal(got)
	}
	if a, b := newUniqueValue(), newUniqueValue(); a == b || len(a) != 6 {
		t.Fatalf("%q %q", a, b)
	}
}
