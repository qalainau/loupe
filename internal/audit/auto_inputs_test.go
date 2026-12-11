package audit

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

func TestIsolatedInputReplay(t *testing.T) {
	if _, err := cdp.FindChrome(); err != nil {
		t.Skip(err)
	}
	var outbound atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/write" {
			outbound.Add(1)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprint(w, `<h1>Account notification preferences</h1><label>Email<input id="mail" type="email" required></label><canvas></canvas>
<script>document.oninput=()=>{fetch('/write',{method:'POST'}).catch(()=>{});new Image().src='/write'}</script>`)
		if r.URL.Path == "/live" {
			// A live search awaits its request without a catch; the offline replay makes it reject.
			fmt.Fprint(w, `<script>document.getElementById('mail').oninput=async()=>{await fetch('/search?q=a')}</script>`)
		}
		if r.URL.Path == "/broken" {
			fmt.Fprint(w, `<script>document.onkeydown=e=>{if(e.key==='Backspace')e.preventDefault()}</script>`)
		}
	}))
	defer srv.Close()
	rep, err := Run(context.Background(), Options{BaseURL: srv.URL, OutDir: t.TempDir(), Routes: []string{"/good", "/broken", "/live"}, AutoInputs: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Summary.Pass != 2 || rep.Summary.Fail != 1 || outbound.Load() != 0 {
		t.Fatalf("%+v, outbound requests %d", rep.Summary, outbound.Load())
	}
	live := rep.Shots[2]
	var note bool
	for _, c := range live.Inputs.Checks {
		note = note || c.Status == "NOTE" && strings.Contains(c.Detail, "typing made the page request the network")
	}
	if live.Status != "PASS" || !note || len(live.Inputs.Checks) < 5 {
		t.Fatalf("a blocked live search should leave a note and keep the input checks: %s %v %+v", live.Status, live.Issues, live.Inputs)
	}
	if rep.Shots[0].Inputs.Canvas != 1 || len(rep.Shots[0].Inputs.Checks) < 5 || !strings.Contains(strings.Join(rep.Shots[1].Issues, " "), "Backspace") {
		t.Fatalf("unexpected checks: %+v, %v", rep.Shots[0].Inputs, rep.Shots[1].Issues)
	}
}

func TestExplicitScenarioCount(t *testing.T) {
	var routes []manifest.Route
	for i := 0; i < 17; i++ {
		routes = append(routes, manifest.Route{Name: fmt.Sprint("flow-", i), Path: "/form"})
	}
	got := buildSpecsFromManifest("http://localhost", &manifest.Manifest{Routes: routes}, Options{RouteSpecs: routes})
	if len(got) != len(routes) {
		t.Fatalf("executing %d of %d explicit scenarios", len(got), len(routes))
	}
}
