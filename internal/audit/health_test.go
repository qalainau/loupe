package audit

import (
	"context"
	"strings"
	"testing"
)

func TestFormatTLSWarningAndTTFB(t *testing.T) {
	if CheckTLS(context.Background(), "http://localhost:8000") != nil {
		t.Fatal("http URL should return nil TLSInfo")
	}
	lvl, msg := formatTLSWarning(&TLSInfo{Host: "example.com", DaysLeft: 7, ExpiresAt: "2026-12-14T00:00:00Z"}, 14)
	if lvl != "WARN" || !strings.Contains(msg, "7 day") {
		t.Fatalf("unexpected warn: %s %q", lvl, msg)
	}
	lvl, _ = formatTLSWarning(&TLSInfo{Host: "example.com", DaysLeft: -1, ExpiresAt: "2026-12-06T00:00:00Z"}, 14)
	if lvl != "FAIL" {
		t.Fatalf("expected FAIL for expired cert, got %s", lvl)
	}
	lvl, _ = formatTLSWarning(&TLSInfo{Host: "example.com", DaysLeft: 60}, 14)
	if lvl != "" {
		t.Fatalf("expected empty for healthy cert, got %s", lvl)
	}

	st, issues := applyTTFBWarning("PASS", nil, 1200, 800)
	if st != "WARN" || len(issues) != 1 || !strings.Contains(issues[0], "1200ms") {
		t.Fatalf("unexpected TTFB warning: %s %v", st, issues)
	}
}
