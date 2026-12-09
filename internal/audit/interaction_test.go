package audit

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

func TestBrowserInputAndReadOnly(t *testing.T) {
	if _, err := cdp.FindChrome(); err != nil {
		t.Skip(err)
	}
	var writes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			writes.Add(1)
			return
		}
		fmt.Fprint(w, `<!doctype html><main>Pointer interaction regression fixture</main>
<div id="src" draggable="true" style="width:100px;height:50px">drag</div>
<div style="position:relative"><button id="under">under</button><span style="position:absolute;inset:0">cover</span></div>
<div style="height:1500px"></div><div id="dest" style="width:100px;height:60px">drop</div>
<script>src.ondragstart=e=>e.dataTransfer.setData('text/plain','source');
dest.ondragover=e=>e.preventDefault();dest.ondrop=e=>{e.preventDefault();dest.dataset.drop=e.dataTransfer.getData('text/plain')};
dest.oncontextmenu=e=>{e.preventDefault();dest.dataset.right=e.isTrusted && e.button===2};
</script>`)
	}))
	defer srv.Close()
	steps := []manifest.Step{
		{Action: "drag", Selector: "#src", ToSelector: "#dest"},
		{Action: "assert_eval", Value: "dest.dataset.drop==='source'"},
		{Action: "right_click", Selector: "#dest"},
		{Action: "assert_eval", Value: "dest.dataset.right==='true'"},
		{Action: "clear_network"},
		{Action: "assert_eval", Value: "fetch('/write',{method:'POST'}).then(()=>false,()=>true)"},
	}
	opts := Options{BaseURL: srv.URL, OutDir: t.TempDir(), ReadOnly: true, RouteSpecs: []manifest.Route{
		{Name: "flow", Path: "/", Steps: steps},
		{Name: "covered", Path: "/", Steps: []manifest.Step{{Action: "click", Selector: "#under"}}},
		{Name: "missing", Path: "/", Steps: []manifest.Step{{Action: "wheel", Selector: "#absent", DY: 40}}},
		{Name: "async-false", Path: "/", Steps: []manifest.Step{{Action: "assert_eval", Value: "Promise.resolve(false)"}}},
	}}
	rep, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Shots) != 4 || len(rep.Shots[0].Steps) != len(steps) || writes.Load() != 0 {
		t.Fatalf("steps=%v, writes=%d", rep.Shots[0].Steps, writes.Load())
	}
	for i, shot := range rep.Shots {
		if (i == 0 && shot.Status == "FAIL") || (i > 0 && shot.Status != "FAIL") {
			t.Errorf("%s: %s %v", shot.Spec.Name, shot.Status, shot.Issues)
		}
	}
}
