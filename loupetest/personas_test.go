package loupetest

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

// TestMultiPersonaIsolationAndReadOnlyGuard verifies:
// 1. admin, clerk, and guest run in parallel inside one Chrome with zero cookie leakage (isolated BrowserContexts).
// 2. ReadOnly mode blocks POST/PUT/PATCH/DELETE mutations while still allowing form login.
func TestMultiPersonaIsolationAndReadOnlyGuard(t *testing.T) {
	if _, err := cdp.FindChrome(); err != nil {
		t.Skipf("chrome not available: %v", err)
	}

	var dangerousPosts atomic.Int32

	mux := http.NewServeMux()
	mux.HandleFunc("/admin/login", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_ = r.ParseForm()
			email := r.FormValue("email")
			role := "guest"
			if strings.HasPrefix(email, "admin@") {
				role = "admin"
			} else if strings.HasPrefix(email, "clerk@") {
				role = "clerk"
			}
			http.SetCookie(w, &http.Cookie{Name: "session_role", Value: role, Path: "/"})
			http.Redirect(w, r, "/admin", http.StatusSeeOther)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><body>
			<h1>Sign In</h1>
			<form method="POST" action="/admin/login">
				<input type="email" name="email" />
				<input type="password" name="password" />
				<button type="submit">Login</button>
			</form>
		</body></html>`)
	})

	mux.HandleFunc("/api/danger", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			dangerousPosts.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/admin", func(w http.ResponseWriter, r *http.Request) {
		role := "guest"
		if ck, err := r.Cookie("session_role"); err == nil && ck.Value != "" {
			role = ck.Value
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><html><head><title>Role %s</title></head><body style="padding:24px;font-family:sans-serif">
			<h1>Welcome role:%s</h1>
			<p>Isolated session verification page for multi-tenant SaaS testing.</p>
			<button id="danger" type="button">Mutate</button>
			<div id="mut">untouched</div>
			<script>
				document.getElementById('danger').addEventListener('click', async () => {
					try {
						await fetch('/api/danger', { method: 'POST' });
						document.getElementById('mut').textContent = 'mutated';
					} catch (_) {
						document.getElementById('mut').textContent = 'blocked-by-readonly';
					}
				});
			</script>
		</body></html>`, role, role)
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	rep, err := audit.Run(context.Background(), audit.Options{
		BaseURL:  srv.URL + "/admin",
		OutDir:   t.TempDir(),
		ReadOnly: true,
		Personas: []audit.PersonaConfig{
			{Name: "admin", Email: "admin@example.com", Password: "secret"},
			{Name: "clerk", Email: "clerk@example.com", Password: "secret"},
			{Name: "guest", Anonymous: true},
		},
		RouteSpecs: []manifest.Route{
			{
				Name: "dashboard",
				Path: "/admin",
				Steps: []manifest.Step{
					{Action: "click", Selector: "#danger"},
					{Action: "wait_text", Value: "blocked-by-readonly"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("audit.Run: %v", err)
	}
	if rep.Summary.Total != 3 || rep.Summary.Pass != 3 {
		t.Fatalf("expected 3/3 PASS across isolated personas, got %+v", rep)
	}
	if dangerousPosts.Load() != 0 {
		t.Fatalf("ReadOnly guard failed: server received %d POST /api/danger calls", dangerousPosts.Load())
	}

	gotRoles := map[string]string{}
	for _, s := range rep.Shots {
		gotRoles[s.Spec.Persona] = s.Audit.H1
	}
	if gotRoles["admin"] != "Welcome role:admin" || gotRoles["clerk"] != "Welcome role:clerk" || gotRoles["guest"] != "Welcome role:guest" {
		t.Fatalf("persona cookie isolation failed: %+v", gotRoles)
	}
}
