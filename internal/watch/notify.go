package watch

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// NotifyConfig controls alerting during `loupe watch`.
type NotifyConfig struct {
	Webhook  string // Slack / Discord / generic JSON webhook URL
	NotifyOS bool   // Show macOS / Linux desktop notification
	NotifyOn string // "fail" (default), "warn", "always"
}

// ShouldNotify decides whether a sweep report should trigger notifications.
func ShouldNotify(sweep *SweepReport, notifyOn string) bool {
	if sweep == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(notifyOn)) {
	case "always":
		return true
	case "warn":
		return sweep.Summary.Fail > 0 || sweep.Summary.Error > 0 || sweep.Summary.Warn > 0
	default: // "fail"
		return sweep.Summary.Fail > 0 || sweep.Summary.Error > 0
	}
}

// FormatAlertText builds a compact human-readable summary of a sweep.
func FormatAlertText(sweep *SweepReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Loupe Watch: %d PASS / %d WARN / %d FAIL / %d ERROR (%dms)",
		sweep.Summary.Pass, sweep.Summary.Warn, sweep.Summary.Fail, sweep.Summary.Error, sweep.TotalDurationMs)
	for _, t := range sweep.Targets {
		if t.Event == "recovered" {
			fmt.Fprintf(&b, "\n- [RECOVERED] %s (%s): %s", t.Name, t.URL, t.Status)
			continue
		}
		if t.Status == "PASS" {
			continue
		}
		if t.Error != "" {
			fmt.Fprintf(&b, "\n- [%s] %s (%s): %s", t.Status, t.Name, t.URL, t.Error)
		} else if t.Report != nil {
			fmt.Fprintf(&b, "\n- [%s] %s (%s): %d fail, %d warn", t.Status, t.Name, t.URL, t.Report.Summary.Fail, t.Report.Summary.Warn)
		}
	}
	return b.String()
}

// SendWebhook posts a Slack/Discord/generic-compatible JSON alert payload.
func SendWebhook(ctx context.Context, webhookURL string, sweep *SweepReport) error {
	if strings.TrimSpace(webhookURL) == "" || sweep == nil {
		return nil
	}
	text := FormatAlertText(sweep)
	payload := map[string]any{
		"text":    text, // Slack & generic
		"content": text, // Discord
		"summary": sweep.Summary,
		"targets": sweep.Targets,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, webhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// SendOSNotification shows a best-effort desktop notification on macOS or Linux.
func SendOSNotification(title, body string) {
	switch runtime.GOOS {
	case "darwin":
		script := fmt.Sprintf("display notification %q with title %q", sanitizeAppleScript(body), sanitizeAppleScript(title))
		_ = exec.Command("osascript", "-e", script).Start()
	case "linux":
		_ = exec.Command("notify-send", title, body).Start()
	}
}

func sanitizeAppleScript(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 220 {
		s = s[:217] + "..."
	}
	return s
}

// changes returns the notifications and the state to remember after delivery.
// A site is identified by name and URL so two checks may share a hostname.
type incidentKey struct{ name, url string }
type incidents map[incidentKey]string

func (previous incidents) changes(sweep *SweepReport, mode string) (*SweepReport, incidents) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	next := make(incidents)
	alert := *sweep
	alert.Targets = nil
	for _, t := range sweep.Targets {
		key := incidentKey{t.Name, t.URL}
		active := t.Status == "FAIL" || t.Status == "ERROR" || (t.Status == "WARN" && (mode == "warn" || mode == "always"))
		old := previous[key]
		if active {
			next[key] = t.Status
		}
		switch {
		case active && old != t.Status:
			t.Event = "incident"
		case !active && old != "":
			t.Event = "recovered"
		case mode != "always":
			continue
		}
		alert.Targets = append(alert.Targets, t)
	}
	return &alert, next
}
