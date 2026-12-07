package audit

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
)

// TLSInfo holds SSL/TLS certificate expiration health for an HTTPS target.
type TLSInfo struct {
	Host      string `json:"host"`
	DaysLeft  int    `json:"days_left"`
	ExpiresAt string `json:"expires_at"`
	Issuer    string `json:"issuer,omitempty"`
	Error     string `json:"error,omitempty"`
}

// NetworkEntry captures a failed (4xx/5xx) or slow HTTP request for debugging and AI fix prompts.
type NetworkEntry struct {
	Method       string `json:"method,omitempty"`
	URL          string `json:"url"`
	Status       int    `json:"status"`
	DurationMs   int64  `json:"duration_ms,omitempty"`
	MimeType     string `json:"mime_type,omitempty"`
	ResponseBody string `json:"response_body,omitempty"`
	Slow         bool   `json:"slow,omitempty"`
}

// CheckTLS inspects the leaf TLS certificate for an https:// URL.
// Returns nil for non-HTTPS URLs.
func CheckTLS(ctx context.Context, rawURL string) *TLSInfo {
	u, err := url.Parse(rawURL)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Host == "" {
		return nil
	}
	host := u.Hostname()
	addr := u.Host
	if u.Port() == "" {
		addr = net.JoinHostPort(host, "443")
	}

	dialer := &net.Dialer{Timeout: 5 * time.Second}
	dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := dialer.DialContext(dctx, "tcp", addr)
	if err != nil {
		return &TLSInfo{Host: host, Error: err.Error()}
	}
	defer conn.Close()

	tlsConn := tls.Client(conn, &tls.Config{ServerName: host})
	if err := tlsConn.HandshakeContext(dctx); err != nil {
		return &TLSInfo{Host: host, Error: err.Error()}
	}
	state := tlsConn.ConnectionState()
	if len(state.PeerCertificates) == 0 {
		return &TLSInfo{Host: host, Error: "no peer certificate presented"}
	}
	leaf := state.PeerCertificates[0]
	days := int(math.Floor(time.Until(leaf.NotAfter).Hours() / 24))
	return &TLSInfo{
		Host:      host,
		DaysLeft:  days,
		ExpiresAt: leaf.NotAfter.UTC().Format(time.RFC3339),
		Issuer:    leaf.Issuer.CommonName,
	}
}

// fetchResponseBodySnippet fetches up to 1500 chars of a failed text/JSON response body via CDP.
func fetchResponseBodySnippet(ctx context.Context, cl *cdp.Client, reqID, mimeType string) string {
	mt := strings.ToLower(mimeType)
	if mt != "" && !strings.Contains(mt, "json") && !strings.Contains(mt, "text") && !strings.Contains(mt, "xml") && !strings.Contains(mt, "html") {
		return ""
	}
	bctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	raw, err := cl.Call(bctx, "Network.getResponseBody", map[string]any{"requestId": reqID})
	if err != nil {
		return ""
	}
	var out struct {
		Body          string `json:"body"`
		Base64Encoded bool   `json:"base64Encoded"`
	}
	if json.Unmarshal(raw, &out) != nil || out.Base64Encoded {
		return ""
	}
	s := strings.TrimSpace(out.Body)
	if len(s) > 1500 {
		s = s[:1500] + "... (truncated)"
	}
	return s
}

func formatTLSWarning(info *TLSInfo, warnDays int) (level, msg string) {
	if info == nil {
		return "", ""
	}
	if info.Error != "" {
		return "FAIL", fmt.Sprintf("TLS handshake failed for %s: %s", info.Host, info.Error)
	}
	if warnDays <= 0 {
		warnDays = 14
	}
	if info.DaysLeft <= 0 {
		return "FAIL", fmt.Sprintf("TLS certificate for %s EXPIRED (%s)", info.Host, info.ExpiresAt)
	}
	if info.DaysLeft <= warnDays {
		return "WARN", fmt.Sprintf("TLS certificate for %s expires in %d day(s) (%s)", info.Host, info.DaysLeft, info.ExpiresAt)
	}
	return "", ""
}

type reqTrack struct {
	method  string
	started time.Time
}

type pendingNetIssue struct {
	reqID string
	entry NetworkEntry
}

func resolveNetworkIssues(ctx context.Context, cl *cdp.Client, pending []pendingNetIssue) []NetworkEntry {
	if len(pending) == 0 {
		return nil
	}
	out := make([]NetworkEntry, 0, len(pending))
	for _, p := range pending {
		e := p.entry
		if e.Status >= 400 && p.reqID != "" {
			e.ResponseBody = fetchResponseBodySnippet(ctx, cl, p.reqID, e.MimeType)
		}
		out = append(out, e)
	}
	return out
}

func applyTTFBWarning(status string, issues []string, ttfbMs int64, maxTTFBMs int) (string, []string) {
	if maxTTFBMs > 0 && ttfbMs > int64(maxTTFBMs) {
		if status == "PASS" {
			status = "WARN"
		}
		issues = append(issues, fmt.Sprintf("slow TTFB (%dms > %dms)", ttfbMs, maxTTFBMs))
	}
	return status, issues
}
