---
name: loupe
description: Fast AI-first visual testing and browser verification using Loupe (single Go binary, zero Playwright). Use when visually verifying UI changes, checking Light/Dark/Mobile/RTL layouts, running Before/After visual diffs, or writing Go visual tests with loupetest.
---

# Loupe — AI Visual Testing Workflow

Loupe drives local Chrome/Chromium directly over CDP in parallel, runs deterministic DOM/runtime checks, and combines all screenshots into a single **Contact Sheet PNG** so you can visually inspect an entire app in one image read.

## Standard AI Visual Verification Loop

1. **Capture baseline before UI edits (optional, for regression diffs):**
   ```bash
   loupe check --url http://localhost:8000/admin --out .loupe/before
   ```
2. **Make your code changes.**
3. **Run Loupe after edits:**
   ```bash
   loupe check --url http://localhost:8000/admin --out .loupe/after
   ```
   - If a `loupe.yaml` exists in the project root, `loupe check` reads it automatically (`loupe init` creates a starter file).
   - If the app exposes `GET {prefix}/_loupe/manifest.json` (e.g. Asaka's `panel.WithLoupe(...)`), Loupe automatically switches to **manifest mode** and verifies Inertia component names, expected columns/fields, personas, and `Server-Timing`.
4. **Inspect the output in ONE turn:**
   - Read `.loupe/after/report.json` (or stdout JSON) for `FAIL` / `WARN` items (JS exceptions, HTTP >=400, horizontal overflow, broken images, clipped interactive elements, untranslated keys, missing Inertia columns/fields).
   - Open `.loupe/after/contact-sheet.png` once to visually inspect every screen at a glance. Zoom into an individual `<name>.png` only if a tile looks suspicious.
5. **Run visual diff (when comparing before/after):**
   ```bash
   loupe diff --base .loupe/before --cur .loupe/after
   ```
   Inspect `.loupe/after/diff/diff-sheet.png` to verify only intended regions changed.

## Config (`loupe.yaml`) with Interaction Steps

```yaml
url: http://localhost:8000/admin
cmd: "go run ."
concurrency: 8
dark: true
mobile: true
routes:
  - name: orders-create
    path: /admin/orders/create
    expect_component: Admin/ResourceCreate
    steps:
      - action: assert_no_overflow
      - action: fill
        selector: '#order_number'
        value: 'ORD-1001'
      - action: click
        selector: 'button[type="submit"]'
      - action: snap
        name: submitted
```

Supported step actions: `click`, `fill`, `select`, `scroll`, `wait_text`, `wait_selector`, `assert_text`, `assert_selector`, `assert_no_overflow`, `snap`.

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

## MCP Server

Start `loupe mcp` over stdio to expose `loupe_check` and `loupe_diff` directly to coding agents.
