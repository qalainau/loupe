package loupetest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

// TestProViewerContract_MHTMLSnapshotFilmstripAndIngest verifies the CLI->Pro viewer contract:
// run metadata, automatic MHTML DOM snapshot on failure/warning, filmstrip step thumbnails, and HTTP ingest push.
func TestProViewerContract_MHTMLSnapshotFilmstripAndIngest(t *testing.T) {
	if _, err := cdp.FindChrome(); err != nil {
		t.Skipf("chrome not available: %v", err)
	}

	// Mock Loupe Pro desktop viewer ingest server
	var (
		mu       sync.Mutex
		received *audit.Report
	)
	viewerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rep audit.Report
		if err := json.NewDecoder(r.Body).Decode(&rep); err == nil {
			mu.Lock()
			received = &rep
			mu.Unlock()
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer viewerSrv.Close()

	// Test app page that triggers a console error (WARN -> auto MHTML snapshot)
	appSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><title>Error State</title></head><body style="padding:24px;font-family:sans-serif">
			<h1>Broken Form State</h1>
			<label for="name">Name</label>
			<input id="name" type="text" />
			<button id="go" type="button">Apply</button>
			<div id="out">ready</div>
			<script>
				console.error('simulated console error for snapshot test');
				document.getElementById('go').addEventListener('click', () => {
					document.getElementById('out').textContent = 'applied:' + document.getElementById('name').value;
				});
			</script>
		</body></html>`)
	}))
	defer appSrv.Close()

	rep, err := audit.Run(context.Background(), audit.Options{
		BaseURL:   appSrv.URL,
		OutDir:    t.TempDir(),
		Filmstrip: true,
		ViewerURL: viewerSrv.URL,
		RouteSpecs: []manifest.Route{
			{
				Name: "error-state",
				Path: "/",
				Steps: []manifest.Step{
					{Action: "fill", Label: "Name", Value: "Loupe"},
					{Action: "click", Text: "Apply"},
					{Action: "assert_text", Value: "applied:Loupe"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("audit.Run: %v", err)
	}
	if rep.RunID == "" || rep.Project == "" {
		t.Fatalf("expected RunID and Project metadata, got %+v", rep)
	}
	if len(rep.Shots) != 1 || rep.Shots[0].Status != "WARN" {
		t.Fatalf("expected 1 WARN shot, got %+v", rep.Shots)
	}
	snapPath := rep.Shots[0].SnapshotPath
	if snapPath == "" {
		t.Fatalf("expected automatic MHTML snapshot on WARN shot")
	}
	if info, err := os.Stat(snapPath); err != nil || info.Size() < 100 {
		t.Fatalf("expected non-empty MHTML snapshot file at %q, err=%v", snapPath, err)
	}
	for i, st := range rep.Shots[0].Steps {
		if st.SnapPath == "" {
			t.Fatalf("expected filmstrip snap path for step %d", i)
		}
	}

	mu.Lock()
	got := received
	mu.Unlock()
	if got == nil || got.RunID != rep.RunID || got.Shots[0].SnapshotPath != snapPath {
		t.Fatalf("expected Pro viewer ingest to receive full report with RunID & SnapshotPath, got %+v", got)
	}
}
