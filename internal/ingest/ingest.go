package ingest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// DefaultURL is the local endpoint where the Loupe Pro desktop viewer listens.
const DefaultURL = "http://127.0.0.1:23518/ingest"

func disabled() bool {
	v := os.Getenv("LOUPE_NO_INGEST")
	return strings.EqualFold(v, "1") || strings.EqualFold(v, "true")
}

// resolveURL picks the explicit URL, then $LOUPE_VIEWER_URL, then DefaultURL.
func resolveURL(explicitURL string) string {
	target := explicitURL
	if target == "" {
		target = strings.TrimSpace(os.Getenv("LOUPE_VIEWER_URL"))
	}
	if target == "" {
		target = DefaultURL
	}
	return target
}

// caseURL maps an ingest URL to the viewer's case import endpoint on the same host.
func caseURL(ingestURL string) string {
	u, err := url.Parse(ingestURL)
	if err != nil {
		return strings.TrimSuffix(ingestURL, "/ingest") + "/api/cases/import"
	}
	u.Path = "/api/cases/import"
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

// Send posts a completed Run report to the local Loupe Pro viewer if running.
// It fails silently within a short timeout so CLI usage has zero overhead when Pro is closed.
func Send(report any, explicitURL string) bool {
	if disabled() {
		return false
	}
	target := resolveURL(explicitURL)

	payload, err := json.Marshal(report)
	if err != nil {
		return false
	}
	client := &http.Client{Timeout: 200 * time.Millisecond}
	resp, err := client.Post(target, "application/json", bytes.NewReader(payload))
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

// SendCase posts a portable case file (exact bytes) to the local Loupe Pro viewer.
// It fails silently and reports whether the viewer accepted it.
func SendCase(raw []byte, name, explicitURL string) bool {
	if disabled() {
		return false
	}
	req, err := http.NewRequest(http.MethodPost, caseURL(resolveURL(explicitURL)), bytes.NewReader(raw))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Loupe-Pro", "1")
	req.Header.Set("X-Loupe-Source", name)
	client := &http.Client{Timeout: 300 * time.Millisecond}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}
