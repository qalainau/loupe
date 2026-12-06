# Loupe

AI-first visual testing CLI and MCP server for web apps and admin panels (Laravel Go, Laravel Rust, Filament, Asaka, Inertia, and any HTTP app).

Single Go binary — no Node.js or Playwright install required. Loupe drives your local Chrome/Chromium directly over CDP to capture multiple routes and viewports in parallel, run deterministic DOM/layout audits, and synthesize a single **Contact Sheet PNG** so coding agents can visually inspect an entire app in one image read.

## Commands

```bash
# Capture routes (auto-discovers admin resources & record views)
loupe check --url http://localhost:8000/admin

# Start a local app automatically, log in, and capture
loupe check --url http://localhost:8000/admin \
  --cmd "go run ." \
  --email admin@example.com --password secret \
  --out .loupe/after

# Compare baseline vs current captures and render a red-highlighted diff sheet
loupe diff --base .loupe/before --cur .loupe/after

# Start stdio MCP server for Claude Code / Codex / Antigravity
loupe mcp
```

## Go Test Integration (`loupetest`)

```go
func TestAdminVisuals(t *testing.T) {
    loupetest.Check(t, srv.URL+"/admin", loupetest.Options{
        Dark:           true,
        Mobile:         true,
        SkipIfNoChrome: true,
    })
}
```

## Framework Manifest Protocol (`/_loupe/manifest.json`)

When a framework adapter (such as Asaka's `panel.WithLoupe(...)`) serves `GET {prefix}/_loupe/manifest.json`, Loupe automatically switches to manifest mode and verifies:

- Expected Inertia component names per route
- Expected resource columns & form fields
- Multi-persona (role) sweeps via headers/cookies
- HTTP `Server-Timing` telemetry alongside screenshots

## What Loupe Checks

- Uncaught JavaScript exceptions & console errors
- HTTP 4xx / 5xx network responses
- Horizontal overflow (`scrollWidth > clientWidth`)
- Broken images (`naturalWidth === 0`)
- Clipped interactive elements outside the viewport
- Exposed translation keys (`asaka.*`, `filament.*`, `validation.*`, `auth.*`)
- Light / Dark / Mobile / RTL variants in parallel
