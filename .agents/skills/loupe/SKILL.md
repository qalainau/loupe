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

`loupe check --url URL --probe` (add `--probe-commit` to also commit a typed value, move with Tab, clear with Delete and undo them) tests the editing rules of spreadsheet-like and scheduler-like parts, canvas-drawn ones included: Esc must cancel typing and a drag, the Enter that confirms an IME conversion must not commit the cell, a context menu must close on Esc and keep focus, undo must restore a committed or deleted value. It needs no selectors: it clicks over visible canvases and `grid` / `application` regions, finds cells (click, F2, visible edit field) and items (text over a canvas, `[draggable]`, grab cursors), and runs last on the first desktop viewport of each route, so it changes the page; use a test account. Read `probe` in each shot of `report.json` (target, check, status, detail); a failed rule makes the shot FAIL and the summary prints `probe: N surfaces, N cells, N items, N checks (N failed, N skipped)`.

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

Start `loupe mcp` over stdio to expose `loupe_check`, `loupe_overview`, `loupe_inspect`, `loupe_steps`, `loupe_try`, `loupe_save` and `loupe_diff` directly to coding agents. Every reply is short text, never the whole report; images come back as file paths.

## Writing a scenario for this app (MCP, or the same from the CLI)

The built-in checks (layout, looks, editing rules) need no YAML. Write a scenario only for what is specific to this app: when this field gets this input, this happens.

1. `loupe_overview` (CLI: `loupe overview`): one line per page. Pick a page with a form or an action.
2. `loupe_inspect {route}` (CLI: `loupe inspect /route`): fields with a short stable selector, limits, buttons. `label=X` means the step key `label: X`, `text=X` means `text: X`. Pass `"section":"fields","offset":N` for the rest of a long list.
3. `loupe_steps`: the actions and the keys each needs, only when unsure.
4. `loupe_try {route, steps}`: run it without saving. A wrong action or key is reported before anything runs; a failure names the step and gives a screenshot path.
5. Fix and retry until PASS. Do not submit forms or delete data on a real app: fill, assert and cancel.
6. `loupe_save {route, name, steps, run:true}`: appends to `routes:` in loupe.yaml (comments and order stay; same route and name is replaced), only after a PASS.
7. `loupe_check` (add `detail:"failed"`): runs everything; read the summary and `report.json` only for what failed.
