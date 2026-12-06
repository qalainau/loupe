package ingest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"
)

// DefaultURL is the local endpoint where the Loupe Pro desktop viewer listens.
const DefaultURL = "http://127.0.0.1:23518/ingest"

// Send posts a completed Run report to the local Loupe Pro viewer if running.
// It fails silently within a short timeout so CLI usage has zero overhead when Pro is closed.
func Send(report any, explicitURL string) bool {
	if strings.EqualFold(os.Getenv("LOUPE_NO_INGEST"), "1") || strings.EqualFold(os.Getenv("LOUPE_NO_INGEST"), "true") {
		return false
	}
	target := explicitURL
	if target == "" {
		target = strings.TrimSpace(os.Getenv("LOUPE_VIEWER_URL"))
	}
	if target == "" {
		target = DefaultURL
	}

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
