package audit

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qalainau/loupe/internal/manifest"
)

const filamentNoneState = `(() => { const wires = (window.Livewire?.all?.() ?? []).map((c) => c.$wire).filter(Boolean); if (wires.some((w) => Array.isArray(w.mountedActions) && w.mountedActions.length > 0)) return false; return wires.some((w) => ({kind} === 'tableAction' ? w.hasDefaultTableActionMounted : w.hasDefaultActionMounted) === true); })()`

func TestTableModalRoutesNeedTableParam(t *testing.T) {
	p := modalPlan()
	p.cfg.Modals.TableParam = "tableAction"
	specs := []ShotSpec{
		{Name: "a", URL: "http://x.test/orders#table:export", Width: 1280, Height: 800},
		{Name: "b", URL: "http://x.test/orders#create", Width: 1280, Height: 800},
		{Name: "c", URL: "http://x.test/orders#skipme", Width: 1280, Height: 800},
	}
	p.cfg.Modals.Skip = []manifest.LooksModalSkip{{Action: "skipme", Reason: "runs a job"}, {Action: "create"}}
	_, modal, notes := p.splitModalRoutes(specs)
	if len(modal) != 2 || len(notes) != 0 {
		t.Fatalf("%d modal, %v", len(modal), notes)
	}
	if modal[0].URL != "http://x.test/orders?tableAction=export" || modal[0].Modal != "table:export" {
		t.Fatalf("%+v", modal[0])
	}
	if modal[1].URL != "http://x.test/orders?action=create" {
		t.Fatalf("a skip entry without a reason is ignored: %+v", modal[1])
	}
	if !p.modalSkipped("table:skipme") || p.modalSkipped("create") {
		t.Fatal("skip matches the name with or without table:")
	}

	p.cfg.Modals.TableParam = ""
	_, modal, notes = p.splitModalRoutes(specs[:2])
	if len(modal) != 1 || len(notes) != 1 || !strings.Contains(notes[0], "table_param") {
		t.Fatalf("without table_param the table route is dropped with a note: %d %v", len(modal), notes)
	}
	if modalKind("table:x") != "tableAction" || modalKind("x") != "action" {
		t.Fatal("kind")
	}
}

func TestMergeLooksModalsKeepsTableParamNoneStateAndSkip(t *testing.T) {
	got := manifest.MergeLooks(
		&manifest.Looks{Modals: &manifest.LooksModals{Param: "action", TableParam: "tableAction", NoneState: "true", Skip: []manifest.LooksModalSkip{{Action: "a", Reason: "r"}}}},
		&manifest.Looks{Modals: &manifest.LooksModals{Scope: ".m", Skip: []manifest.LooksModalSkip{{Action: "b", Reason: "r"}}}},
	).Modals
	if got.TableParam != "tableAction" || got.NoneState != "true" || got.Scope != ".m" || len(got.Skip) != 2 {
		t.Fatalf("%+v", got)
	}
}

func TestFilamentDiscoveryNeedsNoneState(t *testing.T) {
	p := modalPlan()
	p.cfg.Modals.Discover = "filament"
	if p.discovering() || p.discoverRefusal() == "" {
		t.Fatal("the Filament scan must not run without none_state")
	}
	p.cfg.Modals.NoneState = "true"
	if !p.discovering() || p.discoverRefusal() != "" {
		t.Fatal("with none_state the scan runs")
	}
}

func livewireServer() *httptest.Server {
	mux := http.NewServeMux()
	buttons := `<button wire:click="mountAction('create')">Create</button>
<button wire:click="mountAction('save')">Save</button>
<button x-on:click="$wire.mountAction('stuck', [])">Stuck</button>
<button wire:click="mountAction('viewCode')">Code</button>
<button wire:click="mountAction('skipme')">Skip</button>
<button wire:click="mountAction('noreason')">No reason</button>
<button wire:click="mountAction('ping', {}, JSON.parse('{\u0022table\u0022:true}'))">Ping</button>
<button wire:click="mountAction('edit', {}, JSON.parse('{\u0022recordKey\u0022:1}'))">Edit</button>
<button wire:click="mountAction('bulk', [], JSON.parse('{\u0022table\u0022:true,\u0022bulk\u0022:true}'))">Bulk</button>
<button wire:click="mountAction('a'); mountAction('b')">Two</button>
<div class="fi-modal"><button wire:click="mountAction('insidemodal')">In modal</button></div>`
	const script = `<script>
const q = new URLSearchParams(location.search);
const action = q.get('action'), table = q.get('tableAction');
const wire = {mountedActions: [], hasDefaultActionMounted: false, hasDefaultTableActionMounted: false};
window.Livewire = {all: () => [{$wire: wire}]};
setTimeout(() => {
  if (action === 'create') document.body.insertAdjacentHTML('beforeend', '<div class="modal"><p>The create dialog</p></div>');
  else if (action && action !== 'stuck') wire.hasDefaultActionMounted = true;
  if (table) wire.hasDefaultTableActionMounted = true;
}, 150);
</script>`
	for _, path := range []string{"/filament", "/filament2"} {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			lang := r.URL.Query().Get("lang")
			if lang == "" {
				lang = "en"
			}
			fmt.Fprintf(w, strings.Replace(looksHead, `lang="en"`, `lang="`+lang+`"`, 1), `.modal{position:fixed;top:40px;left:40px;width:300px;background:#fff;border:1px solid #888;padding:8px}`)
			fmt.Fprint(w, buttons, script, `</body></html>`)
		})
	}
	return httptest.NewServer(mux)
}

func filamentLooks(baselineDir, noneState string) *manifest.Looks {
	return &manifest.Looks{
		Checks: []string{"modals", "clipped", "lang"}, LocaleParam: "lang", Baseline: filepath.Join(baselineDir, "none.json"),
		Modals: &manifest.LooksModals{
			Param: "action", TableParam: "tableAction", Scope: ".modal", Locales: []string{"ja"}, Discover: "filament", NoneState: noneState,
			Skip: []manifest.LooksModalSkip{{Action: "skipme", Reason: "runs a job"}, {Action: "noreason"}},
		},
	}
}

func TestFilamentDiscoveryAndNoneStateThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	srv := livewireServer()
	defer srv.Close()
	rep := runLooksPages(t, Options{
		BaseURL:    srv.URL,
		RouteSpecs: []manifest.Route{{Name: "filament", Path: "/filament"}, {Name: "filament2", Path: "/filament2"}},
		Looks:      filamentLooks(t.TempDir(), filamentNoneState),
	})
	darkOf := map[string]ShotResult{}
	count := map[string]int{}
	for _, s := range rep.Shots {
		if s.Spec.Modal != "" && s.Spec.Dark {
			darkOf[s.Spec.Modal] = s
			count[s.Spec.Modal]++
		}
	}
	for _, name := range []string{"viewCode", "skipme", "edit", "bulk", "a", "b", "insidemodal", "table:edit"} {
		if _, ok := darkOf[name]; ok {
			t.Fatalf("%s must not be opened: %v", name, darkOf)
		}
	}
	for _, name := range []string{"create", "save", "stuck", "noreason", "table:ping"} {
		if count[name] != 1 {
			t.Fatalf("%s is opened once (on the first page it is seen): %d, %v", name, count[name], darkOf)
		}
	}
	if s := darkOf["create"]; s.Status != "PASS" || !s.modalOpened || !s.looksRan || !strings.Contains(s.Spec.URL, "action=create") {
		t.Fatalf("open: %s %+v %v", s.Status, s.Spec, s.Issues)
	}
	for _, name := range []string{"save", "noreason", "table:ping"} {
		if s := darkOf[name]; s.Status != "PASS" || !s.modalNone || s.looksRan || len(s.Issues) != 0 {
			t.Fatalf("%s is a no-modal PASS: %s %v", name, s.Status, s.Issues)
		}
	}
	if u := darkOf["table:ping"].Spec.URL; !strings.Contains(u, "tableAction=ping") || strings.Contains(u, "action=ping") {
		t.Fatal(u)
	}
	if s := darkOf["stuck"]; s.Status != "FAIL" || !strings.Contains(strings.Join(s.Issues, "|"), "modal action stuck did not open") {
		t.Fatalf("a timeout without either state still fails: %s %v", s.Status, s.Issues)
	}
	if !strings.Contains(strings.Join(rep.LooksNotes, "\n"), "modals: opened 1 (/filament#create), no modal 3 (") {
		t.Fatalf("%v", rep.LooksNotes)
	}
}

func TestFilamentDiscoveryRefusedWithoutNoneStateThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	srv := livewireServer()
	defer srv.Close()
	rep := runLooksPages(t, Options{
		BaseURL:    srv.URL,
		RouteSpecs: []manifest.Route{{Name: "filament", Path: "/filament"}},
		Looks:      filamentLooks(t.TempDir(), ""),
	})
	for _, s := range rep.Shots {
		if s.Spec.Modal != "" {
			t.Fatalf("no action may be opened without none_state: %s", s.Spec.Name)
		}
	}
	if !strings.Contains(strings.Join(rep.LooksNotes, "\n"), "needs none_state") {
		t.Fatalf("%v", rep.LooksNotes)
	}
}

// A parallel request can overwrite the dismissed state a few ms after it was set. watch records it where it stays.
func TestModalWatchRecordsStateThatIsOverwritten(t *testing.T) {
	chromeOrSkip(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/flaky", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, looksHead, `.modal{position:fixed;top:40px;left:40px;width:300px;background:#fff;border:1px solid #888;padding:8px}`)
		fmt.Fprint(w, `<p>page</p><script>
setTimeout(() => {
  document.dispatchEvent(new Event('app-dismissed'));
  window.__dismissed = true;
  setTimeout(() => { window.__dismissed = false; }, 5);
}, 50);
</script></body></html>`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	run := func(watch string) ShotResult {
		rep := runLooksPages(t, Options{
			BaseURL:    srv.URL,
			RouteSpecs: []manifest.Route{{Name: "flaky", Path: "/flaky#save"}},
			Looks: &manifest.Looks{
				Checks: []string{"modals"}, Baseline: filepath.Join(t.TempDir(), "none.json"),
				Modals: &manifest.LooksModals{
					Param: "action", Scope: ".modal", Watch: watch,
					NoneState: `window.__sticky === true || window.__dismissed === true`,
				},
			},
		})
		for _, s := range rep.Shots {
			if s.Spec.Modal != "" && s.Spec.Dark {
				return s
			}
		}
		t.Fatalf("no modal shot: %+v", rep.Shots)
		return ShotResult{}
	}
	with := run(`document.addEventListener('app-dismissed', () => { window.__sticky = true; });`)
	if with.Status != "PASS" || !with.modalNone || len(with.Issues) != 0 {
		t.Fatalf("with watch the dismissed state is seen: %s %v", with.Status, with.Issues)
	}
	without := run("")
	if without.Status != "FAIL" || !strings.Contains(strings.Join(without.Issues, "|"), "modal action save did not open") {
		t.Fatalf("without watch the state is missed: %s %v", without.Status, without.Issues)
	}
}
