package loupetest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestNetworkDelayBlockAndParallelSuite verifies CDP Fetch slow/block network controls
// and 8 parallel flows running inside a single shared Chrome instance.
func TestNetworkDelayBlockAndParallelSuite(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/save", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true,"saved":"done"}`)
	})
	mux.HandleFunc("/app", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><title>Suite App</title></head><body style="padding:24px;font-family:sans-serif">
			<h1>Async Save Probe</h1>
			<label for="title">Title</label>
			<input id="title" type="text" value="" />
			<button id="save" type="button">Save Item</button>
			<div id="status">idle</div>
			<script>
				document.getElementById('save').addEventListener('click', async () => {
					const st = document.getElementById('status');
					st.textContent = 'saving...';
					try {
						const res = await fetch('/api/save', { method: 'POST' });
						const data = await res.json();
						st.textContent = 'saved:' + document.getElementById('title').value + ':' + data.saved;
					} catch (e) {
						st.textContent = 'network-error';
					}
				});
			</script>
		</body></html>`)
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	suite := NewSuite(t, srv.URL).Concurrency(8)

	// Flow 1: Slow network (250ms delay) -> still resolves cleanly after waiting for network idle
	suite.Flow("slow-save", "/app").
		SlowNetwork("/api/save", 250).
		Fill("Title", "Delayed-Order").
		Click("Save Item").
		AssertText("saved:Delayed-Order:done").
		ClearNetwork()

	// Flow 2: Blocked network -> verifies offline/network-error fallback UI
	suite.Flow("offline-save", "/app").
		BlockNetwork("/api/save").
		Fill("Title", "Offline-Order").
		Click("Save Item").
		WaitText("network-error").
		AssertText("network-error").
		ClearNetwork()

	// Flows 3..8: 6 more parallel interactive flows sharing the exact same Chrome process
	for i := 3; i <= 8; i++ {
		name := fmt.Sprintf("parallel-save-%d", i)
		val := fmt.Sprintf("Item-%d", i)
		suite.Flow(name, "/app").
			Fill("Title", val).
			Click("Save Item").
			AssertText("saved:" + val + ":done")
	}

	rep := suite.Run()
	if rep.Summary.Total != 8 || rep.Summary.Pass != 8 {
		t.Fatalf("expected 8/8 PASS, got %+v", rep.Summary)
	}
	t.Logf("8 parallel flows (incl. slow_network + block_network) in 1 shared Chrome completed in %dms", rep.TotalDurationMs)
}
