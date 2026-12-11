---
name: loupe
description: Fast AI-first visual testing and browser verification using Loupe (single Go binary, zero Playwright). Use when visually verifying UI changes, checking Light/Dark/Mobile/RTL layouts, running Before/After visual diffs, or writing Go visual tests with loupetest.
---

# Loupe — AI Visual Testing Workflow

Loupe drives local Chrome/Chromium directly over CDP in parallel, runs deterministic DOM/runtime checks, and combines all screenshots into a single **Contact Sheet PNG** so you can visually inspect an entire app in one image read.

## Set up a project

Run `loupe init --install` in the project folder with the app running. It installs the adapter, writes `loupe.yaml`, records the current looks findings in `loupe-known.json` and adds a Loupe section to `AGENTS.md`.
Login apps: `LOUPE_EMAIL=… LOUPE_PASSWORD=… loupe init --install` (stored in `.env.loupe`, never in `loupe.yaml`). `--dry-run` shows the plan.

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
   - If a `loupe.yaml` exists in the project root, `loupe check` reads it automatically (`loupe init --sample` creates a starter file).
   - If the app exposes `GET {prefix}/_loupe/manifest.json` (e.g. Asaka's `panel.WithLoupe(...)`), Loupe automatically switches to **manifest mode** and verifies Inertia component names, expected columns/fields, personas, and `Server-Timing`.
4. **Inspect the output in ONE turn:**
   - Read `.loupe/after/report.json` (`loupe check` prints a short summary to stdout; add `--json` for the full report) for `FAIL` / `WARN` items (JS exceptions, HTTP >=400, horizontal overflow, broken images, clipped interactive elements, untranslated keys, missing Inertia columns/fields).
   - Open `.loupe/after/contact-sheet.png` once to visually inspect every screen at a glance. Zoom into an individual `<name>.png` only if a tile looks suspicious.
5. **Run visual diff (when comparing before/after):**
   ```bash
   loupe diff --base .loupe/before --cur .loupe/after
   ```
   Inspect `.loupe/after/diff/diff-sheet.png` to verify only intended regions changed.

## Generate form journeys

Run `loupe generate --url URL --context --intent "the user's workflow"` and read the JSON. For a Filament panel URL use `--route NAME` to focus on one form. For other apps use the actual form URL. The catalog contains the observed targets, allowed actions, synthetic samples, and existing rule scenarios.

Use the labels, field constraints, step order, and user intent to design additional journeys. Test changing a prior answer, correcting invalid input, and cancelling a modal partway through editing. End each scenario with an observable expectation. Use the exact catalog target keys and write the scenario JSON described in its instructions. Compile it with `loupe generate --url URL --ai-plan scenarios.json --out journeys.yaml`, using the same route filter. Run `loupe validate --config journeys.yaml`, then `loupe check --config journeys.yaml` on the test application. Inspect each step in report.json. Report unavailable controls and rules explicitly.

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

## Probe editable canvases and grids

`loupe check --url URL --probe` (add `--probe-commit` to also commit a typed value, move with Tab, clear with Delete, paste, click away and undo them) tests the editing rules of spreadsheet-like and scheduler-like parts, canvas-drawn ones included: Esc must cancel typing and a drag, the Enter that confirms an IME conversion must not commit the cell, a context menu must close on Esc and keep focus, a dialog opened by a double click on an item (`open and cancel`) must close on Esc and leave the item unchanged, a double click or a drag on a free spot (`create and cancel`, `drag create cancel`) must create nothing once cancelled with Esc, the arrow keys must move between cells without changing a value (`arrow keys`), undo must restore a committed, deleted or pasted value (`paste and undo`), and a click outside must close an editor (`click away`). Plain inputs that are always visible are not cells. The probe waits at most 45 s per page (`probe_budget_sec` or `--probe-budget` changes it); checks that do not fit are skipped. It needs no selectors: it finds surfaces (canvases, `grid` / `application` regions, `table`s of 3 rows and 2 columns, custom elements with a canvas), finds cells by trying a click, a click and F2, a click and Enter and a double click on real table cells or a grid of points (an edit field that was not showing before and holds the point is a cell; the gesture that opened it is reused by the other checks; shadow roots are searched), and finds items (text over a canvas, `[draggable]`, grab cursors, repeated blocks that really move when pressed and dragged 14 px), and runs last on the first desktop viewport of each route, so it changes the page; use a test account. Read `probe` in each shot of `report.json` (target, check, status, detail); a failed rule makes the shot FAIL and the summary prints `probe: N surfaces, N cells, N items, N checks (N failed, N known, N skipped)`. Some parts simply do not support a rule (no Esc during a drag, say): record such findings with `--update-looks-baseline` (same file as looks, `looks-known.json`, keys `probe|<path>|<check>|<cell/item/surface/page>|<message without quoted text and digits>`); findings up to the recorded count are `known` (`known: true` in `report.json`) and do not fail, only the ones above it do. A run that finds fewer lowers the baseline.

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
