package report

import (
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qalainau/loupe/internal/audit"
)

func TestGenerateHTMLAcceptanceReport(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "home.png")
	img := image.NewRGBA(image.Rect(0, 0, 20, 20))
	img.Set(0, 0, color.RGBA{R: 56, G: 189, B: 248, A: 255})
	f, err := os.Create(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = png.Encode(f, img)
	_ = f.Close()

	rep := audit.Report{
		RunID:           "20261207-150000-0001",
		Project:         "demo-app",
		BaseURL:         "https://example.com",
		StartedAt:       "2026-12-07T15:00:00+09:00",
		TotalDurationMs: 420,
		Summary:         audit.Summary{Total: 1, Pass: 0, Warn: 1, Looks: map[string]audit.LooksTotal{"clipped": {Total: 3, New: 1}}},
		TLS:             &audit.TLSInfo{Host: "example.com", DaysLeft: 45, ExpiresAt: "2027-01-21T00:00:00Z"},
		Shots: []audit.ShotResult{
			{
				Spec:       audit.ShotSpec{Name: "home", URL: "https://example.com", Width: 1440, Height: 900},
				Status:     "WARN",
				Issues:     []string{"slow TTFB (950ms > 500ms)"},
				DurationMs: 420,
				ImagePath:  imgPath,
				Audit:      audit.DOMAudit{TTFBMs: 950},
				NetworkIssues: []audit.NetworkEntry{
					{Method: "GET", URL: "https://example.com/api/orders", Status: 500, DurationMs: 210, ResponseBody: `{"error":"db timeout"}`},
				},
			},
		},
	}
	raw, _ := json.Marshal(rep)
	if err := os.WriteFile(filepath.Join(dir, "report.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}

	outPath, err := GenerateHTML(Options{InDir: dir, Lang: "ja"})
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	htmlBytes, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlBytes)
	for _, want := range []string{
		"demo-app 検収・視覚テストレポート",
		"data:image/png;base64,",
		"残 45 日",
		"TTFB 950ms",
		"db timeout",
		"clipped · 3 (1 新規)",
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("expected %q in generated HTML", want)
		}
	}
}
