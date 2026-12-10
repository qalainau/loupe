package loupetest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheckWithAsakaStyleManifest(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/admin/_loupe/manifest.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"version":       "1",
			"framework":     "asaka",
			"panel":         "Admin",
			"prefix":        "/admin",
			"rtl_supported": true,
			"routes": []map[string]any{
				{
					"name":             "dashboard",
					"path":             "/admin",
					"kind":             "dashboard",
					"expect_component": "Admin/Dashboard",
				},
				{
					"name":             "orders-index",
					"path":             "/admin/orders",
					"kind":             "resource_index",
					"resource":         "orders",
					"expect_component": "Admin/ResourceIndex",
					"expect_columns":   []string{"order_number", "amount"},
				},
			},
			"personas": []map[string]any{
				{"name": "admin", "headers": map[string]string{"X-Test-Role": "admin"}},
			},
		})
	})

	renderInertia := func(w http.ResponseWriter, title, component string, props map[string]any) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Server-Timing", "app;dur=4.2, db;dur=1.1")
		pageJSON, _ := json.Marshal(map[string]any{"component": component, "props": props})
		fmt.Fprintf(w, `<!doctype html><html><head><title>%s</title></head><body style="font-family:sans-serif;padding:24px"><div id="app" data-page='%s'><h1>%s</h1><p>Asaka visual test harness rendered cleanly with sufficient text content.</p></div></body></html>`,
			title, string(pageJSON), title)
	}

	mux.HandleFunc("/admin", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Test-Role") != "admin" {
			http.Error(w, "missing persona header", http.StatusForbidden)
			return
		}
		renderInertia(w, "Dashboard", "Admin/Dashboard", map[string]any{})
	})
	mux.HandleFunc("/admin/orders", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Test-Role") != "admin" {
			http.Error(w, "missing persona header", http.StatusForbidden)
			return
		}
		renderInertia(w, "Orders", "Admin/ResourceIndex", map[string]any{
			"columns": []map[string]string{{"name": "order_number"}, {"name": "amount"}},
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	rep := Check(t, srv.URL+"/admin", Options{
		Dark:           true,
		Mobile:         true,
		SkipIfNoChrome: true,
		FailOnWarn:     true,
	})
	if rep.Mode != "manifest" || rep.Framework != "asaka" {
		t.Fatalf("expected manifest/asaka mode, got mode=%q framework=%q", rep.Mode, rep.Framework)
	}
	// The manifest declares rtl_supported, and the options do not say otherwise, so RTL shots are taken too.
	if rep.Summary.Total != 8 || rep.Summary.Pass != 8 {
		t.Fatalf("expected 8/8 PASS (2 routes x light/dark/mobile/rtl), got %+v", rep.Summary)
	}
	if rep.Shots[0].ServerTiming == "" {
		t.Fatalf("expected Server-Timing header to be captured, got empty")
	}
}

func TestCheckWithInteractionSteps(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/admin/_loupe/manifest.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"version":   "1",
			"framework": "asaka",
			"routes": []map[string]any{
				{
					"name": "orders-create",
					"path": "/admin/orders/create",
					"kind": "resource_create",
					"steps": []map[string]any{
						{"action": "assert_no_overflow"},
						{"action": "fill", "selector": "#order_number", "value": "ORD-9001"},
						{"action": "click", "selector": "#open_modal"},
						{"action": "wait_text", "value": "Confirm Order ORD-9001"},
						{"action": "snap", "name": "modal"},
					},
				},
			},
		})
	})

	mux.HandleFunc("/admin/orders/create", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><title>Create Order</title></head><body style="font-family:sans-serif;padding:24px">
			<h1>Create Order</h1>
			<input id="order_number" type="text" placeholder="Order #" />
			<button id="open_modal" type="button">Preview</button>
			<div id="modal" style="display:none;margin-top:16px;padding:16px;border:1px solid #ccc"></div>
			<script>
				document.getElementById('open_modal').addEventListener('click', () => {
					const v = document.getElementById('order_number').value;
					const m = document.getElementById('modal');
					m.textContent = 'Confirm Order ' + v;
					m.style.display = 'block';
				});
			</script>
		</body></html>`)
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	rep := Check(t, srv.URL+"/admin", Options{
		SkipIfNoChrome: true,
		FailOnWarn:     true,
	})
	if rep.Summary.Pass != 1 || len(rep.Shots[0].Steps) != 5 {
		t.Fatalf("expected 1 PASS with 5 steps, got %+v", rep)
	}
	if rep.Shots[0].Steps[4].SnapPath == "" {
		t.Fatalf("expected step snap path to be populated")
	}
}
