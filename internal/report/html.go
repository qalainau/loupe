package report

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/manifest"
)

// Options configures standalone HTML acceptance report generation.
type Options struct {
	InDir   string // Loupe output directory containing report.json + PNGs
	BaseDir string // Optional baseline directory to compute and embed Before/After diff images
	OutPath string // Output HTML file path (default <in>/acceptance-report.html)
	Title   string // Custom report title
	Lang    string // "ja" (default) or "en"
	DiffPct float64
}

type shotView struct {
	Unsupported   []manifest.Unsupported
	Inputs        *audit.InputCoverage
	Validation    []manifest.FieldValidation
	Name          string
	URL           string
	Status        string
	Viewport      string
	DurationMs    int64
	TTFBMs        int64
	ImageDataURI  template.URL
	DiffDataURI   template.URL
	DiffPct       float64
	DiffChanged   bool
	Issues        []string
	ConsoleErrors []string
	HTTPFailures  []string
	NetworkIssues []audit.NetworkEntry
}

type pageData struct {
	Lang           string
	IsJA           bool
	Title          string
	GeneratedAt    string
	Report         *audit.Report
	HasBase        bool
	DiffChanged    int
	Added, Missing []string
	Shots          []shotView
}

// GenerateHTML builds a single self-contained HTML acceptance report (printable to PDF).
func GenerateHTML(opts Options) (string, error) {
	if opts.InDir == "" {
		opts.InDir = filepath.Join(".loupe", "latest")
	}
	repBytes, err := os.ReadFile(filepath.Join(opts.InDir, "report.json"))
	if err != nil {
		return "", fmt.Errorf("read report.json: %w", err)
	}
	var rep audit.Report
	if err := json.Unmarshal(repBytes, &rep); err != nil {
		return "", fmt.Errorf("parse report.json: %w", err)
	}

	var diffMap map[string]struct {
		path    string
		pct     float64
		changed bool
	}
	diffChanged := 0
	var added, missing []string
	if opts.BaseDir != "" {
		diffOut, err := os.MkdirTemp(opts.InDir, "_report_diff-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(diffOut)
		thresh := opts.DiffPct
		if thresh <= 0 {
			thresh = 0.05
		}
		drep, err := audit.DiffDirs(opts.BaseDir, opts.InDir, diffOut, thresh)
		if err != nil {
			return "", fmt.Errorf("baseline diff: %w", err)
		}
		added, missing = drep.Added, drep.Missing

		diffChanged = drep.Changed + len(added) + len(missing)
		diffMap = make(map[string]struct {
			path    string
			pct     float64
			changed bool
		}, len(drep.Results))
		for _, r := range drep.Results {
			diffMap[r.Name] = struct {
				path    string
				pct     float64
				changed bool
			}{path: r.DiffImagePath, pct: r.DiffPercent, changed: r.Changed}
		}
	}

	isJA := !strings.EqualFold(opts.Lang, "en")
	title := strings.TrimSpace(opts.Title)
	if title == "" {
		proj := rep.Project
		if proj == "" {
			proj = rep.BaseURL
		}
		if isJA {
			title = fmt.Sprintf("%s 検収・視覚テストレポート", proj)
		} else {
			title = fmt.Sprintf("%s Visual Acceptance Report", proj)
		}
	}

	shots := make([]shotView, 0, len(rep.Shots))
	for _, s := range rep.Shots {
		imgPath := s.ImagePath
		if _, err := os.Stat(imgPath); err != nil {
			imgPath = filepath.Join(opts.InDir, s.Spec.Name+".png")
		}
		variant := fmt.Sprintf("%d×%d", s.Spec.Width, s.Spec.Height)
		if s.Spec.Dark {
			variant += " · Dark"
		}
		if s.Spec.Mobile {
			variant += " · Mobile"
		}
		if s.Spec.RTL {
			variant += " · RTL"
		}
		if s.Spec.Persona != "" {
			variant += " · " + s.Spec.Persona
		}
		sv := shotView{
			Unsupported: s.Spec.Unsupported, Inputs: s.Inputs, Validation: s.Spec.FieldValidation,
			Name:          s.Spec.Name,
			URL:           s.Spec.URL,
			Status:        s.Status,
			Viewport:      variant,
			DurationMs:    s.DurationMs,
			TTFBMs:        s.Audit.TTFBMs,
			ImageDataURI:  fileToDataURI(imgPath),
			Issues:        s.Issues,
			ConsoleErrors: s.ConsoleErrors,
			HTTPFailures:  s.HTTPFailures,
			NetworkIssues: s.NetworkIssues,
		}
		if dm, ok := diffMap[s.Spec.Name]; ok {
			sv.DiffPct = dm.pct
			sv.DiffChanged = dm.changed
			if dm.path != "" {
				sv.DiffDataURI = fileToDataURI(dm.path)
			}
		}
		shots = append(shots, sv)
	}

	data := pageData{
		Lang:        map[bool]string{true: "ja", false: "en"}[isJA],
		IsJA:        isJA,
		Title:       title,
		GeneratedAt: time.Now().Format("2006-01-02 15:04:05 MST"),
		Report:      &rep,
		HasBase:     opts.BaseDir != "",
		DiffChanged: diffChanged,
		Added:       added, Missing: missing,
		Shots: shots,
	}

	tmpl, err := template.New("report").Parse(reportHTMLTemplate)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", err
	}

	outPath := opts.OutPath
	if outPath == "" {
		outPath = filepath.Join(opts.InDir, "acceptance-report.html")
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(outPath, buf.Bytes(), 0o644); err != nil {
		return "", err
	}
	abs, err := filepath.Abs(outPath)
	if err != nil {
		return outPath, nil
	}
	return abs, nil
}

func fileToDataURI(path string) template.URL {
	b, err := os.ReadFile(path)
	if err != nil || len(b) == 0 {
		return ""
	}
	return template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(b))
}

const reportHTMLTemplate = `<!doctype html>
<html lang="{{.Lang}}">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<title>{{.Title}}</title>
<style>
  :root { --bg: #f8fafc; --card: #ffffff; --border: #e2e8f0; --text: #0f172a; --muted: #64748b; --pass: #059669; --warn: #d97706; --fail: #dc2626; --accent: #0284c7; }
  * { box-sizing: border-box; }
  body { margin: 0; font-family: -apple-system, BlinkMacSystemFont, "Hiragino Sans", "Segoe UI", sans-serif; background: var(--bg); color: var(--text); line-height: 1.5; }
  .wrap { max-width: 1120px; margin: 0 auto; padding: 28px 20px 64px; }
  .hero { background: var(--card); border: 1px solid var(--border); border-radius: 14px; padding: 24px 28px; margin-bottom: 20px; }
  h1 { margin: 0 0 6px; font-size: 24px; }
  .meta { color: var(--muted); font-size: 13px; display: flex; flex-wrap: wrap; gap: 14px; }
  .stats { display: grid; grid-template-columns: repeat(auto-fit, minmax(150px, 1fr)); gap: 12px; margin-top: 18px; }
  .stat { background: #f1f5f9; border-radius: 10px; padding: 12px 14px; }
  .stat .num { font-size: 24px; font-weight: 800; }
  .stat .lbl { font-size: 12px; color: var(--muted); }
  .c-pass { color: var(--pass); } .c-warn { color: var(--warn); } .c-fail { color: var(--fail); }
  .shot { background: var(--card); border: 1px solid var(--border); border-radius: 12px; padding: 18px 20px; margin-bottom: 18px; page-break-inside: avoid; }
  .shot-head { display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; margin-bottom: 10px; }
  .shot-title { font-size: 16px; font-weight: 700; }
  .badge { font-size: 11px; font-weight: 700; padding: 3px 9px; border-radius: 999px; text-transform: uppercase; }
  .b-PASS { background: #d1fae5; color: #065f46; }
  .b-WARN { background: #fef3c7; color: #92400e; }
  .b-FAIL { background: #fee2e2; color: #991b1b; }
.b-SKIPPED { background: #e5e7eb; color: #374151; }
  .imgs { display: grid; grid-template-columns: 1fr; gap: 12px; margin-top: 12px; }
  .imgs.two { grid-template-columns: repeat(auto-fit, minmax(320px, 1fr)); }
  .img-box { border: 1px solid var(--border); border-radius: 8px; overflow: hidden; background: #0f172a; }
  .img-box img { display: block; width: 100%; height: auto; }
  .img-cap { background: #f1f5f9; color: var(--muted); font-size: 11px; padding: 5px 10px; border-bottom: 1px solid var(--border); font-weight: 600; }
  .issues { margin-top: 10px; padding: 10px 12px; border-radius: 8px; background: #fffbeb; border: 1px solid #fde68a; font-size: 12px; }
  .net-pre { margin: 6px 0 0; padding: 8px; background: #0f172a; color: #e2e8f0; border-radius: 6px; font-size: 11px; overflow-x: auto; white-space: pre-wrap; word-break: break-all; }
  .print-btn { float: right; background: var(--accent); color: #fff; border: none; border-radius: 8px; padding: 8px 14px; font-weight: 600; font-size: 12px; cursor: pointer; }
  @media print { body { background: #fff; } .print-btn { display: none; } .wrap { padding: 0; } .shot { box-shadow: none; } }
</style>
</head>
<body>
<div class="wrap">
  <div class="hero">
    <button class="print-btn" onclick="window.print()">{{if .IsJA}}PDF 保存 / 印刷{{else}}Print / Save PDF{{end}}</button>
    <h1>{{.Title}}</h1>
    <div class="meta">
      <span>URL: <strong>{{.Report.BaseURL}}</strong></span>
      <span>{{if .IsJA}}作成日時{{else}}Generated{{end}}: {{.GeneratedAt}}</span>
      {{if .Report.GitBranch}}<span>Git: {{.Report.GitBranch}} ({{.Report.GitCommit}})</span>{{end}}
      <span>{{if .IsJA}}所要時間{{else}}Duration{{end}}: {{.Report.TotalDurationMs}}ms</span>
      {{if .Report.TLS}}{{if .Report.TLS.Error}}<span class="c-fail">TLS: {{.Report.TLS.Error}}</span>{{else}}<span>TLS: {{if .IsJA}}残 {{.Report.TLS.DaysLeft}} 日{{else}}{{.Report.TLS.DaysLeft}}d left{{end}}</span>{{end}}{{end}}
    </div>
    <div class="stats">
      <div class="stat"><div class="num">{{.Report.Summary.Total}}</div><div class="lbl">{{if .IsJA}}総画面数{{else}}Total Shots{{end}}</div></div>
      <div class="stat"><div class="num c-pass">{{.Report.Summary.Pass}}</div><div class="lbl">PASS</div></div>
      <div class="stat"><div class="num c-warn">{{.Report.Summary.Warn}}</div><div class="lbl">WARN</div></div>
      <div class="stat"><div class="num c-fail">{{.Report.Summary.Fail}}</div><div class="lbl">FAIL</div></div>
      {{if .HasBase}}<div class="stat"><div class="num">{{.DiffChanged}}</div><div class="lbl">{{if .IsJA}}差分あり{{else}}Visual Diffs{{end}}</div></div>{{end}}
      {{with .Report.Summary.Looks}}<div class="stat">Looks<ul>{{range $check, $n := .}}<li>{{$check}} · {{$n.Total}}{{if $n.New}} ({{$n.New}} {{if $.IsJA}}新規{{else}}new{{end}}){{end}}</li>{{end}}</ul></div>{{end}}
      {{if .Added}}<div class="stat">{{if .IsJA}}追加{{else}}Added{{end}}<ul>{{range .Added}}<li>{{.}}</li>{{end}}</ul></div>{{end}}
      {{if .Missing}}<div class="stat">{{if .IsJA}}欠落{{else}}Missing{{end}}<ul>{{range .Missing}}<li>{{.}}</li>{{end}}</ul></div>{{end}}
    </div>
  </div>

  {{range $page,$fields := .Report.UnsupportedPages}}<details><summary>SKIP · {{$page}}</summary><ul>{{range $fields}}<li>{{.Field}} · {{.Reason}}</li>{{end}}</ul></details>{{end}}
{{with .Report.SkippedRoutes}}<ul>{{range .}}<li>SKIP · {{.Field}} · {{.Reason}}</li>{{end}}</ul>{{end}}
{{range .Shots}}
  <div class="shot">
    <div class="shot-head">
      <div>
        <div class="shot-title">{{.Name}}</div>
        <div class="meta">
          <span>{{.URL}}</span>
          <span>{{.Viewport}}</span>
          <span>{{.DurationMs}}ms{{if .TTFBMs}} · TTFB {{.TTFBMs}}ms{{end}}</span>
        </div>
      </div>
      <span class="badge b-{{.Status}}">{{.Status}}</span>
    </div>

    {{with .Inputs}}
    <details><summary>{{if $.IsJA}}入力検証{{else}}Input checks{{end}} ({{.Discovered}})</summary>
    {{if .Canvas}}<p>{{if $.IsJA}}未検証の Canvas{{else}}Untested canvases{{end}}: {{.Canvas}}</p>{{end}}
    <ul>{{range .Checks}}<li>{{.Field}} · {{.Check}} · {{.Status}} {{.Detail}}</li>{{end}}</ul></details>
    {{end}}
    {{with .Unsupported}}<details><summary>{{if $.IsJA}}未検証の項目{{else}}Untested fields and actions{{end}}</summary><ul>{{range .}}<li>{{.Field}} · {{.Reason}}</li>{{end}}</ul></details>{{end}}
    {{with .Validation}}<details><summary>Filament / Laravel</summary><ul>{{range .}}<li>{{.Field}} · {{.Status}} {{.Reason}}<ul>{{range .LaravelCases}}<li>{{.Rule}} / {{.Case}} · expected={{.Expected}}, actual={{.Actual}}</li>{{end}}{{range .SkippedRules}}<li>SKIP · {{.}}</li>{{end}}</ul></li>{{end}}</ul></details>{{end}}
    {{if .Issues}}
    <div class="issues">
      <strong>{{if $.IsJA}}検出された問題{{else}}Detected Issues{{end}}:</strong>
      <ul style="margin:4px 0 0;padding-left:18px">{{range .Issues}}<li>{{.}}</li>{{end}}</ul>
      {{range .NetworkIssues}}
      <div style="margin-top:6px">
        <strong>[{{.Status}}{{if .Slow}} SLOW{{end}}] {{.Method}} {{.URL}} ({{.DurationMs}}ms)</strong>
        {{if .ResponseBody}}<pre class="net-pre">{{.ResponseBody}}</pre>{{end}}
      </div>
      {{end}}
    </div>
    {{end}}

    <div class="imgs {{if .DiffDataURI}}two{{end}}">
      {{if .ImageDataURI}}
      <div class="img-box">
        <div class="img-cap">{{if $.IsJA}}キャプチャ画像{{else}}Captured Screenshot{{end}}</div>
        <img src="{{.ImageDataURI}}" alt="{{.Name}}" />
      </div>
      {{end}}
      {{if .DiffDataURI}}
      <div class="img-box">
        <div class="img-cap">{{if $.IsJA}}前回比 Diff ({{printf "%.2f" .DiffPct}}%){{else}}Baseline Diff ({{printf "%.2f" .DiffPct}}%){{end}}</div>
        <img src="{{.DiffDataURI}}" alt="{{.Name}} diff" />
      </div>
      {{end}}
    </div>
  </div>
  {{end}}
</div>
</body>
</html>`
