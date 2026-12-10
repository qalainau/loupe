package ingest

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSendCase(t *testing.T) {
	t.Setenv("LOUPE_NO_INGEST", "")
	t.Setenv("LOUPE_VIEWER_URL", "")
	var path, ctype, pro, src, method string
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, method = r.URL.Path, r.Method
		ctype, pro, src = r.Header.Get("Content-Type"), r.Header.Get("X-Loupe-Pro"), r.Header.Get("X-Loupe-Source")
		body, _ = io.ReadAll(r.Body)
	}))
	defer srv.Close()

	raw := []byte("{\"format\": \"loupe-case/1\"}\n")
	if !SendCase(raw, "a.loupe-case.json", srv.URL+"/ingest") {
		t.Fatal("expected success")
	}
	if method != http.MethodPost || path != "/api/cases/import" || ctype != "application/json" || pro != "1" || src != "a.loupe-case.json" {
		t.Fatalf("bad request: %s %s %q %q %q", method, path, ctype, pro, src)
	}
	if string(body) != string(raw) {
		t.Fatalf("body mismatch: %q", body)
	}

	// env URL is used when no explicit URL is given
	path = ""
	t.Setenv("LOUPE_VIEWER_URL", srv.URL+"/ingest")
	if !SendCase(raw, "b.json", "") || path != "/api/cases/import" {
		t.Fatalf("env URL not used: %q", path)
	}

	path = ""
	t.Setenv("LOUPE_NO_INGEST", "1")
	if SendCase(raw, "c.json", srv.URL+"/ingest") || path != "" {
		t.Fatal("LOUPE_NO_INGEST should skip")
	}
}

func TestCaseURL(t *testing.T) {
	if got := caseURL(DefaultURL); got != "http://127.0.0.1:23518/api/cases/import" {
		t.Fatal(got)
	}
	if got := caseURL("http://h:1/ingest"); got != "http://h:1/api/cases/import" {
		t.Fatal(got)
	}
}

func TestSendCaseUnreachable(t *testing.T) {
	t.Setenv("LOUPE_NO_INGEST", "")
	if SendCase([]byte("{}"), "x", "http://127.0.0.1:1/ingest") {
		t.Fatal("expected failure")
	}
}
