# Loupe

[日本語 README](README.ja.md) | [Full Guide, Video & Loupe Pro Waitlist (warpui.com/loupe)](https://warpui.com/loupe)

AI-first visual testing CLI and MCP server for web apps and admin panels (Laravel Go, Laravel Rust, Filament, Asaka, Inertia, and any HTTP app).

Single Go binary — no Node.js or Playwright install required. Loupe drives your local Chrome/Chromium directly over CDP to capture multiple routes and viewports in parallel, run deterministic DOM/layout audits, and synthesize a single **Contact Sheet PNG** so coding agents can visually inspect an entire app in one image read.

## Quick start

```bash
curl -fsSL https://raw.githubusercontent.com/qalainau/loupe/main/install.sh | sh
cd your-app          # start the app in another terminal first
loupe init --install
```

`loupe init` detects the framework, installs the adapter (`--install`; Filament and Laravel), writes `loupe.yaml` and `.gitignore` entries, then runs every page once:

- Login credentials go to `.env.loupe` (mode 0600, git-ignored), never into `loupe.yaml`: `LOUPE_EMAIL=… LOUPE_PASSWORD=… loupe init --install`.
- Existing looks findings are recorded in `loupe-known.json`; from then on `loupe check` fails only on new ones.
- A short Loupe section is added to `AGENTS.md` / `CLAUDE.md`, so your AI agent runs `loupe check` after UI changes.
- It is safe to run again; `--dry-run` shows the plan, `--ci` also writes a GitHub Actions workflow. `loupe init --sample` only writes a starter `loupe.yaml`.

## Who Is It For? (Supported FE / BE)

**Works with any web app served over HTTP / HTTPS — no SDK or framework lock-in.**

- **Frontend (FE)**: React, Next.js, Vue, Nuxt, Svelte, Astro, Inertia, Livewire, Blade, HTMX, plain HTML/CSS, WASM / Canvas apps
- **Backend (BE)**: Laravel (PHP / Go / Rust), Rails, Django, FastAPI, Express / Node.js, Go, Rust, or any static site / CDN (Vercel, Cloudflare, S3)
- **Deeper Framework Integration (Optional)**: `/_loupe/manifest.json` is a plain HTTP JSON contract — **Laravel PHP / Filament PHP, Asaka, Laravel Go, Rails, or any backend** can expose it to unlock automatic route discovery, contract checks, and `--affected` diff runs (even without a manifest, sidebar auto-discovery and `filament.*` / `asaka.*` untranslated-key checks work out of the box; Go apps can also embed `loupetest` directly in `go test`)
- **Best fit**: Developers iterating on UI with AI coding agents (Claude Code, Codex, Antigravity), teams auditing multi-screen admin panels / LPs across Light/Dark/Mobile, and agencies monitoring client servers + generating HTML/PDF acceptance reports

## Checking forms and generating scenarios

Running check with --url discovers visible text inputs in Chrome, then verifies typing, deleting one character, retyping, and standard constraints in an isolated offline replay. Input verification results are written to shots[].inputs in report.json.

```bash
go install github.com/qalainau/loupe/cmd/loupe@v0.3.0
loupe check --url http://localhost:8000/application
```

The generate command writes replayable YAML steps from Filament adapter form definitions or the rendered HTML. Generated steps cover moving back and forth across Wizard steps while preserving values, as well as opening and closing modal Actions.

```bash
loupe generate --url http://localhost:8000/application --out loupe.yaml
loupe validate --config loupe.yaml
loupe check --config loupe.yaml
```

On generic form URLs, generate explores the page in an isolated browser—interacting with controls such as checkboxes, radio buttons, select options, tabs, collapsible sections, context menus, and reordering of HTML draggable items with IDs—and writes observed state changes to YAML as expectations for subsequent runs. Because these expectations reflect current behavior, verify them against your product intent before use. Exploration defaults to 32 transitions per page and a depth of 3, configurable via --max-transitions and --max-depth. Unobservable outcomes and reached budget limits are recorded in notes under --context. To pass specifications or handlers to the AI, specify the target files explicitly with --source.

Running generate with --context prints the form structure and agent instructions to standard output. Give an agent your actual business goal to create JSON scenarios, then import them into YAML with --ai-plan. Regular check runs do not require any AI calls.

```bash
loupe generate --url http://localhost:8000/application --context \
  --intent "Revise an earlier answer and verify that the price is retained" > form-context.json
```

> Read form-context.json and write a scenario to scenarios.json in the specified JSON format where you enter a price, go back to the previous step to edit the SKU, and verify that the price is preserved.

```bash
loupe generate --url http://localhost:8000/application --ai-plan scenarios.json --out journeys.yaml
loupe validate --config journeys.yaml
loupe check --config journeys.yaml
```

Generated YAML drives the real application, so run validate and check in a test environment. Keep separate tests for internal server-side rules and Canvas gestures.

For automation, pass an executable path to --ai-command. It receives the context JSON on stdin and writes the scenario JSON to stdout.

To use field definitions, install the adapter's 0.2 release in your local Filament v5 app, register LoupePlugin in your PanelProvider, and pass the panel URL and --route to generate. Earlier releases do not include form metadata even if the plugin is already registered.

```bash
composer require --dev qalainau/loupe-filament:^0.3
```

```php
->plugin(\Loupe\Filament\LoupePlugin::make())
```

```bash
loupe generate --url http://localhost:8000/admin --route products-create --out products.yaml
```

Running `loupe generate --url http://localhost:8000 --route NAME` reads the manifest and, for routes marked for browser discovery, visits the rendered form, combining static adapter discovery with browser inspection. Adapters extract static metadata where available—Next.js and Nuxt `formSchemas`/`formRules` (or zero-schema pages), Laravel literal `FormRequest::rules` arrays, Filament schemas, wizards, and modal actions, Rails unconditional Active Model validations, and Django `FormView.form_class` fields. Discovered server rules help choose test inputs while UI validity checks exercise rendered form constraints, and `--context` prints discovery details and skip notes for dynamic or unsupported patterns.

### Declared form workflows

These options are available since `0.3.0`. Loupe reads optional manifest v1 `field_validation` conditions (`visible_when`, `required_when`, `disabled_when`) and `form.paths` navigation steps, and `form.unsupported` entries name fields and reasons in context, generated YAML, and check reports.

Action cancel tests can check dialog closure, preserved inputs, HTTP requests, and flash (for example, `{"method":"POST","path":"/orders/preview"}` as a request matcher in `cancel.request` paired with `sends_request:false`). Opt in with `loupe generate --include-action-success`; read-only `check` lists `side_effects` scenarios as skipped, and browser storage is isolated for each run even when Chrome stays warm.

## Commands

```bash
# Capture routes (auto-discovers admin resources & record views)
loupe check --url http://localhost:8000/admin

# Start a local app automatically, log in, and capture
loupe check --url http://localhost:8000/admin \
  --cmd "go run ." \
  --email admin@example.com --password secret \
  --out .loupe/after

# Compare baseline vs current captures and fail CI if any shot differs by >= 1%
loupe diff --base .loupe/before --cur .loupe/after --fail-on-diff 1.0

# Capture + inline visual diff gate + TLS expiry & TTFB threshold
loupe check --url https://example.com --read-only --baseline .loupe/before --fail-on-diff 1.0 --max-ttfb-ms 800

# Generate a single self-contained HTML acceptance report (printable to PDF)
loupe report --in .loupe/latest --base .loupe/before --out acceptance-report.html

# Start stdio MCP server for Claude Code / Codex / Antigravity
loupe mcp

# Only capture manifest routes whose schema hash changed since the last run
loupe check --url http://localhost:8000/admin --affected

# Check multiple remote/local servers in parallel using `targets:` in servers.yaml
loupe check --config servers.yaml

# Periodically patrol servers and alert via Slack/Discord webhook & OS notification on issues
loupe watch --config servers.yaml --interval 10m --webhook https://hooks.slack.com/services/...

# Stop the warm background Chrome daemon (reused automatically across runs)
loupe stop
```

## Capture settings

Configure targets, masked regions, named viewports, and interaction steps in `loupe.yaml`.

```yaml
url: http://localhost:8000
ignore_selectors: [".clock"]
viewports:
  - name: tablet-dark
    width: 768
    height: 1024
    dark: true
  - name: phone-rtl
    width: 390
    height: 844
    mobile: true
    rtl: true
routes:
  - path: /
    steps:
      - action: right_click
        selector: ".menu-trigger"
```

Defining named viewports replaces the default variants. Sequences made entirely of assertions, waits and `looks` steps run on every named viewport. All other sequences run once on the first named viewport. Interactive flows can trigger context menus with the `right_click` step shown above.

A viewport with `mobile: true` is also a touch device: Loupe turns on touch emulation before the page loads, so `(pointer: coarse)`, `(hover: none)`, `ontouchstart` and `navigator.maxTouchPoints` behave as on a phone, and the page is loaded again for it instead of being resized. Set `touch: true` on a narrow non-mobile viewport to get touch alone (`touch: false` together with `mobile: true` is rejected by validation).

Every tab uses a fixed browser locale, so dates and `Intl` output do not depend on the operating system: `en-US`, or the locale of a looks locale variant (`pt_BR` becomes `pt-BR`). Loupe sends a matching `Accept-Language` header unless you set one in `headers:`. Chrome runs with software WebGL (SwiftShader), so map pages that need WebGL 2 render. A page that was not a login page but ended up on one (for example `/secret` redirecting to `/login`) fails with `redirected to the login page (/login)`; set `expect_status` (302, 401 or 403) on routes that should do this. Responses that are not HTML (JSON, web manifests) are not inspected as pages: they keep their screenshot and HTTP checks, and no looks or DOM checks run.

Captured PNGs retain their original pixels, and when a selector matches, Loupe saves its bounds in a `*.png.mask.json` file beside the image. Keep these files with the PNGs for `loupe diff`.

Check the file locally with `loupe validate --config loupe.yaml`, or call the MCP `loupe_check` tool with `{"config":"loupe.yaml"}`.

### Skipping pages on purpose (`skip:`)

Some manifest routes should not be captured: a page that is a 403 for the default user, or a link that switches the signed-in user. List them with a reason:

```yaml
skip:
  - page: /admin/audit-log
    reason: 403 for the default user
  - page: /admin/impersonate/*
    reason: switches the signed-in user
```

`page` is matched against the route path without query string or fragment (`/admin/users?tab=a` and `/admin/users#action` both match `/admin/users`). A trailing `*` matches every path with that prefix. An entry without a non-empty `reason` is ignored, and `loupe validate` prints a warning for it. Skipped pages are not captured. The report lists each one (route and reason) in `skipped_routes`, together with the pages a manifest could not resolve (see below).

In watch mode, `fail` and `warn` send notifications on status changes and recovery. The `always` mode sends a notification on every sweep.

## Edit probe (`--probe`)

`loupe check --probe` (or `probe: true` in `loupe.yaml`) tests the editing rules of things you can edit or drag, including ones drawn on a `<canvas>`, without a test script. On each route, in the first desktop viewport and after the other checks, Loupe finds editing surfaces and draggable items by what they look like in the browser, not by a library: it never needs a selector.

- **Surfaces**: visible canvases (200x80 or more), `grid` / `treegrid` / `application` regions, `table` and `[role=table]` that are 200x80 or more with 3 rows and 2 columns, and custom elements that hold a canvas (shadow roots are searched too; at most 3 surfaces, the biggest ones).
- **Cells**: on a DOM table the probe clicks the centres of up to 12 real cells (`td`, `[role=gridcell]`, `[role=cell]`; rows and columns spread, header cells last; links and buttons are not clicked), on a canvas it clicks a grid of points. On each point it tries, in turn, a click, a click and F2, a click and Enter, and a double click (the one that worked on the surface before first). An edit field (input, textarea, select, contenteditable, in a shadow root too) that was not showing before the gesture and whose rectangle holds the point (8 px of slack) is the editor of a cell, and the gesture that opened it is the one the other checks use to open that cell. A typed key is never used to find a cell, because it changes a value. Up to 8 cells per page.
- **Items**: text laid over a canvas, `[draggable]`, elements with a grab or move cursor, and blocks that repeat (3 or more elements with the same first class, or the same tag and role, among siblings and cousins; SVG elements too). A candidate is only an item once it is pressed and moved 14 px and something changed: it or an ancestor changed class or style, a ghost element showed up, or the pixels around it changed. A press that moves the whole group together is a pan, not a grab (it is tried once more after a click, for parts that move an item only once it is selected). A DOM item is described by its group: order, text and place (relative to the group's common ancestor, in 2 px steps), compared before and after like the layer of a canvas item. Up to 8 items per page.

The checks:

- Esc cancels typing: a cell read before and after typing and pressing Esc must hold the same value.
- `ime confirm` (up to 3 cells): an IME conversion is typed and confirmed with Enter. That Enter must not commit the cell, the converted text must stay in the editor, and Esc must still cancel.
- Esc cancels a drag: the layer an item lives in (`data-*`, `aria-*`, transform and size, text) must look the same after a drag cancelled with Esc. That the drag began is shown by the layer changing or by the surface's pixels changing (pixels are never used to say that something was restored). After the release Loupe waits for pending non-GET requests (up to 3 s), so a part that applies the drop when the server answers is caught too. With no sign that the drag began the check is skipped.
- A context menu opens, closes on Esc, and does not leave focus on `<body>` or change the item.
- `open and cancel` (up to 4 items): a double click on an item may open a dialog (`[role=dialog]`, `dialog[open]`) or an editor; Esc must close it (Loupe then tries Esc again and the dialog's close or cancel button) and the item's layer must look the same afterwards.
- `create and cancel` (once per surface that has items): a double click on a free spot of the surface (no item there) may open a "new item" dialog or editor; after Esc no item may have been created and the layer must not have changed.
- `drag create cancel` (once per surface that has items): a drag over a free spot (mouse down, 120 px to the right, Esc, mouse up) must not create an item. With no sign that the drag drew anything the check is skipped.
- `arrow keys` (up to 2 cells): ArrowRight then ArrowLeft, each followed by the key that opens the cell (F2, or Enter), must show the editor on the next cell and then on the first again (a warning when not), and the first cell's value must not change. Cells that open on a click or a double click cannot be checked this way and are skipped.
- Items that are off screen are scrolled into view before a check (`scrollIntoView`, or the scrollable elements around the surface when the item's layer does not follow it); one that still is not inside the visible part of its surface is skipped.
- Only temporary edit fields count as cells: a field that is already showing under the point (a plain input in a form table) and a field inside a dialog are not cells. A field that appears on a gesture and that Esc does not take away is a cell (a selection box that is always on the cell, or an editor that ignores Esc); the surface is then marked, `cancel typing` shows the Esc that does nothing, and the checks that need the editor to go away (`click away`, `arrow keys`, the Esc at the end of `ime confirm`, the final state) are skipped on it.
- `cancel typing` and the checks after it type into the selected cell; when typing opens no editor, the cell is opened with its gesture, everything is selected and the text is typed over it. In `ime confirm` the Enter is what Chrome sends for the key that confirms a conversion: `key: Enter`, `keyCode: 229`, `isComposing: true`. A part that tests `keyCode === 13` ignores it, as it should; one that tests only `e.key === "Enter"` commits the cell.
- No script exception while probing, no edit field left open, and non-GET requests made while checking are listed as notes.
- `--probe-commit` (`probe_commit: true`) also types a value, commits it with Enter and undoes it with Cmd/Ctrl+Z (`commit and undo`); checks that Tab moves to another cell without changing the value (`tab moves`); and clears a cell with Delete and undoes that (`delete and undo`). It also types into a cell and clicks an empty part of the page outside the surface: the editor must close (`click away`; a part that commits the text on the way is fine, and a note says when undo did not take it back); and pastes text into a cell and undoes it (`paste and undo`, up to 2 cells each).
- The fixed waiting time of one page is limited to 45 seconds (finding cells may use 12 of them, and pressing DOM items 6 more); checks that no longer fit are skipped with the reason. `probe_budget_sec` in `loupe.yaml` or `--probe-budget` (seconds) changes it.

### Known findings (the baseline)

Some parts do not support Esc during a drag, or lose focus when a menu closes, and that is how the library works. A finding of the probe (FAIL or WARN) is therefore counted in the same baseline file as `looks` (`looks.baseline`, `looks-known.json` by default), under the key `probe|<path>|<check>|<cell, item, surface or page>|<the message with quoted text and digits taken out>`, with how many times it was found. The cell's value, the item's name and numbers are not part of the key, because they change from run to run.

- With a baseline, findings up to the recorded count are **known**: they do not fail the shot, and the summary counts them (`probe: ... (0 failed, 2 known, 5 skipped)`). Only the findings above the count fail.
- Without one, every finding fails. `loupe check --probe --update-looks-baseline` records what this run found for the pages it probed (it also works with `--looks=false`); the summary says so when there are findings that are not known yet. A run that finds fewer than recorded lowers the baseline (`--keep-looks-baseline` stops that), as for `looks`.
- Every check in `report.json` has `key` and `known` (FAIL and WARN only carry a key).

The probe changes the page (and with `--probe-commit` the data it shows), so use a test account and database. It is skipped on routes with steps and on modal or `#anchor` variants. Alerts, confirms and prompts that a click opens are cancelled. Findings are in each shot's `probe` in `report.json`; a rule that failed and is not known fails the shot.

## Looks checks (`looks:`)

Looks checks read the settled page in every variant and report problems a screenshot alone does not count: clipped text, buttons pushed off a phone screen, text hidden under another element, transparent popovers, CJK text with stray spaces, canvas text that overlaps, light boxes left in dark mode, an `<html lang>` that did not follow the locale, and untranslated keys. `transparent` counts only text that is on screen (inside the viewport, not hidden, not covered by another element), and `light-box` ignores images, frames and canvases. Add a `looks:` section (or let a manifest provide defaults) and run `loupe check --all`; see [`testdata/examples/looks.yaml`](testdata/examples/looks.yaml).

```yaml
looks:
  scope: '[class*="app-"]'   # only elements inside this selector count (default: body)
  checks: [errors, lang, keys, clipped, offscreen, transparent, covered, cjk-space, text-overlap, light-box]
  key_patterns: ['^[a-z][a-z0-9_-]*(\.[a-z0-9_-]+)+$', '(?<![A-Za-z0-9_\\@-]|<\/?)[a-z][a-z0-9-]*::[a-z0-9_-]']   # the default; a `name::` in a tag written in text (`<x-shop::footer />`) or in code, kbd, samp, pre is not a key
  locales: [ja, de, fr]        # default: the manifest's locales minus the first
  locale_param: lang           # or locale_url: '{url}?lang={locale}'
  locale_viewport: narrow      # default: the narrowest viewport
  desktop_locales: [de, fr]    # also run at the viewport named "desktop"
  dark_class: dark             # optional: class <html> must carry in dark variants
  baseline: looks-known.json
  viewports:                   # same shape as the top-level `viewports:`; used only when loupe.yaml sets none (the Filament adapter emits them)
    - {name: desktop, width: 1440, height: 900}
    - {name: narrow, width: 390, height: 844, mobile: true}
  vendor_texts:                # the framework's own translations; cjk-space ignores a block with exactly this text
    ja: [':label 作成']        # `:name` placeholders match any text
  allow:
    - {page: /reports/print, check: light-box, selector: .app-paper, reason: "paper is white on purpose"}
  contrast:                    # axe-core color-contrast inside the scope (dark, narrow, desktop; default locale)
    min: 3                     # only ratios below this count (default 3)
    exclude: ['.app-placeholder']
    recolor:                   # one {name, vars} object or a list; each is its own extra pass at desktop, recorded as desktop-<name>
      - {name: amber, vars: {'--primary-600': '#d97706'}}
      - {name: yellow, vars: {'--primary-600': '#ca8a04'}}
  modals:                      # routes written /orders#create open /orders?action=create
    param: action
    table_param: tableAction   # optional: /orders#table:export opens /orders?tableAction=export
    scope: '.app-modal'
    locales: [ja, de]          # besides the dark variant (default: ja, zh_CN, zh_TW, de among the locales)
    discover: 'button[data-action]'   # optional: also open the actions named by this attribute (default data-action); `filament` scans mountAction() buttons
    none_state: 'window.appDismissed === true'   # optional: JS expression, true when the app dismissed the action without a modal ({kind} is "action" or "tableAction")
    watch: 'document.addEventListener("app:dismissed", () => { window.appDismissed = true })'   # optional: JS installed before the page scripts on modal shots, so none_state can read a state that is gone by the next poll
    skip: [{action: save, reason: "runs a job"}]   # never opened, listed or discovered; entries without a reason are ignored
  spa: {detect: 'typeof window.go === "function"', navigate: 'go({url})'}   # walk the pages in one tab
viewports:
  - {name: reduced-motion, width: 1366, height: 900, media: {prefers-reduced-motion: reduce}}   # runs motion
  - {name: forced, width: 1366, height: 900, media: {forced-colors: active}}                    # runs forced-focus, forced-selected
```

- Every page runs in every enabled variant (light, dark, mobile, RTL or your named viewports). Each locale runs as its own URL, so locales run in parallel tabs. `--all` now shoots every page in every enabled variant; `--key-screens-only` restores the old rule (dark/mobile/RTL only on the dashboard and resource indexes).
- Findings are counted per `check|page|lang|width|kind` key. A count above the `baseline` file fails the shot; a lower count only adds a note. Without a baseline file every finding fails. A passing run lowers the entries that are above what it found (keys of variants that did not run are kept); `--keep-looks-baseline` turns that off. `--update-looks-baseline` rewrites the counts of the variants that ran and keeps the rest. An `allow` entry without a `reason` is ignored.
- The report adds `looks` findings to each shot and per-check totals to `summary.looks`. Window `error` events (including `ResizeObserver loop`) and unhandled promise rejections are reported with the console errors.
- A viewport can set `media:` features (for example `prefers-reduced-motion: reduce`); they are emulated before the page loads.
- `vendor_texts` (`{locale: [strings]}`, joined with the manifest's lists) names text that the framework itself translated and the app cannot change, such as Filament's "Create :label" in Japanese (`:label 作成`, shown as "会議室 作成"). The `cjk-space` check skips a block when its whole text, with tags removed and whitespace collapsed, equals one of the strings of the shot's locale; `:name` placeholders match any text. The Filament adapter fills it from the installed `vendor/filament/*/resources/lang/{ja,zh_CN,zh_TW}` files and from FilePond's labels in `file-upload.js`, keeping only strings where a CJK character touches a space. Without the adapter, print the list with `php adapters/filament/bin/vendor-texts.php --vendor ./vendor --locales ja,zh_CN,zh_TW` and paste it under `looks:`.
- `contrast` injects the embedded axe-core (MPL-2.0, see `THIRD_PARTY_NOTICES.md`) only when the scope exists on the page and counts the `color-contrast` nodes with a ratio above 0 and below `min`. Locale variants and variants with `media:` are not measured. `recolor` (one `{name, vars}` object or a list of them) sets the CSS custom properties on `:root`, waits for transitions, and runs one extra pass per palette at the `desktop` variant, each recorded as `desktop-<name>` (kind `color-contrast@<name>`). Use several palettes when the palest case depends on the colour: a chip with primary text on a light primary background is palest with Amber (2.74), white text on `primary-600` is palest with Yellow (2.94; Amber gives 3.2). The Filament adapter emits `amber` and `yellow` from the installed Filament's `Color::Amber` and `Color::Yellow`. Recolor passes run only when `looks.scope` is set: they check your own elements under other palettes, and over the whole page they would count the framework's own primary buttons. Instead of the unified baseline you can point `contrast.axe_baseline` at a `{"<variant> <page>": {"color-contrast": n}}` file; contrast keys then carry the variant name (`dark`, `desktop-amber`) in place of the width, and `--update-looks-baseline` writes them to the unified baseline file.
- `modals`: a route entry `path#actionName` (from `--routes`, a manifest or `routes:`) opens `path?<param>=actionName`, waits for `scope` to be visible and inspects only the modal, in the dark variant and in the modal locales. The key page is `path#actionName`. A modal that never opens fails with `modal action X did not open`. `discover` adds the actions found on each page; they run in a second batch.
  - `table_param`: a route `path#table:name` opens `path?<table_param>=name` (Filament table actions). Without `table_param` such routes are dropped with a run note.
  - `discover: filament` is a reserved value, not a selector. It scans `[wire:click]` and `[x-on:click]` elements outside `.fi-modal` for exactly one `mountAction('name')` call. No arguments means a page action (`?<param>=name`); the context `{table: true}` alone means a table action (`?<table_param>=name`). Actions with records, other arguments or bulk context, and `viewCode`, are skipped. Each action is opened once, on the first page it is seen on.
  - `none_state` is a JS expression evaluated in the page. Some apps (Filament) dismiss an action opened from the URL when it has no modal, such as an export or a save button. With `none_state`, Loupe polls until the scope is visible (modal opened), `none_state` is true (no modal: the shot passes, nothing is inspected) or 5 s pass (still a FAIL). The run note says `modals: opened N (...), no modal M (...)`. Without `none_state` a modal that does not appear fails as before. `watch` is a JS source installed before the page scripts on modal shots only; use it when a parallel request of the app can overwrite the dismissed state within milliseconds, so polling would miss it: let `watch` record the state in a sticky variable and have `none_state` read that. It needs `none_state` (a warning otherwise).
  - `skip` lists actions (`name` or `table:name`) that are never opened, whether listed or discovered. Entries without a `reason` are ignored.
  - Safety: opening an action from the URL runs it if the app does not guard against that. `discover: filament` therefore does nothing without `none_state` (a run note says so), the read-only guard (`--read-only`) still blocks every write request on modal shots, and the Filament adapter emits `modals` only when the installed Filament has the `mountedFromUrl` guard.
- `looks` step (state after an interaction): the checks above read the settled page, so a drilled-down chart's breadcrumb, a collapsed panel's label in dark mode or a filter chip is never measured. Put a `looks` step where the state exists:

  ```yaml
  routes:
    - path: /reports
      steps:
        - {action: click, selector: '.drill-down'}
        - {action: looks, name: drilled-down}                    # label; unique per route
        - {action: looks, name: filter-chip, selector: '.filters', colors: [as-is, dark], covered: false}
  ```

  `name` is the label of the state. `selector` is the scope (default: the open modal if one is visible, `.fi-modal-window` or `looks.modals.scope`, else `looks.scope`). `colors` lists the modes (default: `as-is`, `dark` and every `contrast.recolor` name). The step finishes CSS transitions (`document.getAnimations()`, finite ones), runs the text and layout checks (`clipped`, `offscreen`, `transparent`, `cjk-space`, `text-overlap`, and `covered` unless inside a modal or `covered: false`) once with the colours as they are, then axe `color-contrast` in each mode (`dark` adds the `dark_class` to `<html>`, a recolor name sets its variables), restoring the page afterwards. It uses the same `allow` list, `vendor_texts`, `contrast.min` and `contrast.exclude` as the settled page, and only the checks enabled in `looks.checks`. Findings belong to the shot and are keyed `check|<page>@<name>|lang|width|kind`; contrast kinds carry the mode (`color-contrast`, `color-contrast@dark`, `color-contrast@amber`; the variant is `step-<mode>`). They use the unified baseline and `--update-looks-baseline` like other findings, and a count above the baseline fails the shot. The step is read-only, so a sequence made of it, assertions and waits runs on every viewport variant; any other sequence runs on the first variant only. `loupe validate` rejects a `looks` step without a `name` or with a repeated one.
- `spa`: when `detect` is truthy on the first page, one tab walks all pages with `navigate` (`{url}` becomes a JS string) and back to the first. Each arrival must show no new JS errors, no loss of scope elements (none left, or more than a fifth gone) and no fewer canvases than the full load, and no duplicate ids. Otherwise the report notes `spa skipped`.
- `motion` (10 ms limit, smooth scroll, `element.animate()`), `forced-focus` and `forced-selected` run only on variants whose `media:` has `prefers-reduced-motion: reduce` or `forced-colors: active`. The `finishMotion` helper is not installed on reduced-motion variants.
- If the overall `--timeout` is reached the shots that were not run are `SKIPPED`, the report says `not run: --timeout N s reached`, and the exit code is non-zero. Without an explicit `--timeout` the default grows to `shots x 3 s / concurrency` (at least 60 s) and is printed. Inspection waits for a complete http(s) document; if it is not ready the shot fails with a `capture timing` issue instead of a looks finding.
- `--looks` / `--looks=false` turns the checks on or off. A manifest that lists `locales` provides the locale list, and a manifest with `rtl_supported` adds RTL shots unless you pass `--rtl=false`.

## Go Test Integration (`loupetest`)

```go
// Single-line visual check
loupetest.Check(t, srv.URL+"/admin", loupetest.Options{
    Dark:           true,
    Mobile:         true,
    SkipIfNoChrome: true,
})

// Parallel interactive CRUD & D&D flows sharing one Chrome process
suite := loupetest.NewSuite(t, srv.URL)
suite.Flow("orders-crud", "/admin/orders").
    Click("New Order").
    Fill("Order Number", "ORD-2026").
    Select("Status", "Processing").
    Click("Create Order").
    AssertText("ORD-2026")
suite.Run()
```

## Framework Manifest Protocol (`/_loupe/manifest.json`) & Official Adapters

When a framework adapter serves `GET {prefix}/_loupe/manifest.json`, Loupe automatically switches to manifest mode for route discovery, contract checks, and `--affected` incremental runs:

| Framework | Install | Setup |
|---|---|---|
| **Filament PHP v5** | `composer require --dev qalainau/loupe-filament` ([Packagist](https://packagist.org/packages/qalainau/loupe-filament)) | `$panel->plugin(LoupePlugin::make())` |
| **Laravel PHP** (Inertia / Livewire / Blade) | `composer require --dev qalainau/loupe-laravel` ([Packagist](https://packagist.org/packages/qalainau/loupe-laravel)) | Auto-discovered `LoupeServiceProvider` |
| **Next.js** (App & Pages Router) | `npm install -D loupe-next` ([npm](https://www.npmjs.com/package/loupe-next)) | `export const GET = createLoupeManifestHandler()` |
| **Nuxt 3 / 4** | `npm install -D loupe-nuxt` ([npm](https://www.npmjs.com/package/loupe-nuxt)) | `export default defineEventHandler(createLoupeNuxtHandler())` |
| **Ruby on Rails 7 / 8** | `gem "loupe-rails", group: [:development, :test]` ([RubyGems](https://rubygems.org/gems/loupe-rails)) | `mount Loupe::Rails::Engine => "/_loupe"` |
| **Django 4 / 5** | `pip install loupe-django` ([PyPI](https://pypi.org/project/loupe-django/)) | `path("_loupe/", include("loupe_django.urls"))` |
| **Asaka / Laravel Go** | Built-in (`panel.WithLoupe(...)`) + [`loupetest`](loupetest/) | 1-line `panel.WithLoupe(...)` |

- Expected Inertia component names per route
- Expected resource columns & form fields
- Multi-persona (role) sweeps via headers/cookies
- HTTP `Server-Timing` telemetry alongside screenshots
- `skipped_routes: [{path, reason}]`: pages the adapter found but could not turn into a path Loupe can visit (for example a route parameter with no sample value). They are not requested; the report copies them into its own `skipped_routes`, next to the pages dropped by `skip:`.

## What Loupe Checks

- Uncaught JavaScript exceptions & console errors
- HTTP 4xx / 5xx network responses (with response body snippets & slow API >1500ms capture in `network_issues`)
- HTTPS TLS certificate expiry (`--tls-warn-days`, default 14d) & page TTFB (`--max-ttfb-ms`)
- Horizontal overflow (`scrollWidth > clientWidth`)
- Broken images: a visible `<img>` with a real address that finished loading with no pixels (empty `src=""` placeholders, hidden images and lazy images that were never requested do not count)
- Clipped interactive elements outside the viewport (buttons cut off by a clipping ancestor, such as a screen-reader-only layer, or hidden with `.sr-only`, `aria-hidden` or a 1px clip do not count)
- White background leaks in dark mode (when `looks:` is on with its `light-box` check, that check replaces this one and honors `looks.scope` and `looks.allow`; otherwise `ignore_selectors` excuses an element)
- Exposed translation keys (`asaka.*`, `filament.*`, `validation.*`, `auth.*`)
- MHTML snapshots are saved for every FAIL shot and for the first 20 WARN shots of a run (a run with hundreds of warnings stays fast); pass `--snapshots` to save one for every shot
- Light / Dark / Mobile / RTL variants in parallel

## Workflow checks, mutation, and minimization (0.3.0)

Start the workflow demo, then generate and run checks from another terminal:

```bash
go run ./testdata/workflows
```

```bash
loupe generate --url http://127.0.0.1:8419 --include-action-success --out journeys.yaml
loupe check --config journeys.yaml
```

Run the broken build on port `8420` and override `--url`:

```bash
go run ./testdata/workflows --broken --listen 127.0.0.1:8420
loupe check --config journeys.yaml --url http://127.0.0.1:8420
```

Generated checks cover edit-order comparisons (`output for` or `form.order_checks`), stale search races (`search_races` holds and releases older responses), double-clicks (`actions[].single_request`), `persistence` (save, `saved` confirmation, reopen, value/optional order, and `cleanup`/`cleaned`), IME and paste, and `tab_order`/`restore_focus`. Enter during Chrome IME composition does not drive OS dictionary candidates.

Persistence and double-submit checks are opt-in for test data only (`--read-only` skips them). AI can suggest edit-order comparisons via `--context`/`--source` with `--ai-plan` or `--ai-command`.

Run read-only-by-default mutations (`clear-on-click`, `context-click`, `drop-noop`; results: `detected`, `survived`, `not_applied`, `inconclusive`):

```bash
loupe mutate --config journeys.yaml --out .loupe/mutations
```

To reproduce the original steps and error and shrink them, change `url` to port `8420` in `broken.yaml` and run:

```bash
loupe minimize --config broken.yaml --route order-input-order-1 --control-url http://127.0.0.1:8419 --out minimal.yaml
```

See the contract example in [testdata/workflows/server.go](testdata/workflows/server.go) for config details.

### Explore stateful flows (`loupe explore`)

Start the reference and broken demo apps in two terminals:

```sh
go run ./testdata/journeys --listen 127.0.0.1:8423
```

```sh
go run ./testdata/journeys --listen 127.0.0.1:8424 --broken
```

Run an exploration walk against both instances:

```sh
loupe explore --url http://127.0.0.1:8424/toggles --control-url http://127.0.0.1:8423/toggles --seed 7 --depth 5 --trials 3 --out walks
```

`loupe explore` picks successive visible operations and exits `2` on saved failures; inspect `walks/explore.json` for the failing name. Use `loupe explore --config` instead to compose non-writing scenario fragments.

### Mutation coverage (`loupe coverage`)

```sh
loupe coverage --report .loupe/mutations/baseline/report.json --mutations .loupe/mutations/mutations.json
```

When business effects cannot be inferred automatically, add matching `outcome:` labels on operations and assertions.

### Browser history, retry saves, and concurrent edits

- `form.history_checks`: browser history checks.
- `retry_saves`: intercepts the first successful save response, then retries and checks the count.
- `concurrent_edits`: edits one stale record in two tabs; optional `open_tab` identity uses local `peers` config.

`retry_saves` and `concurrent_edits` require `loupe generate --include-action-success` on disposable data. See the contract in [testdata/journeys/manifest.json](testdata/journeys/manifest.json).

### Sync generated specs (`loupe sync`)

```sh
loupe generate --url URL --out fresh.yaml
loupe sync --config loupe.yaml --generated fresh.yaml --out proposal.yaml
```

Pass `--check` for CI and `--base` for an older generated output. Provide full inputs; hand edits are kept, and conflicts exit nonzero.

### Pack and replay repro cases (`loupe pack`, `loupe replay`)

```sh
loupe pack --config minimal.yaml --route NAME --report report.json --expected "..." --fixture seed.json --out issue.json
```

`loupe pack` exports a local case containing the selected raw route, error, and optional data with no automatic upload. Review the case contents before sharing and include only synthetic fixtures.

```sh
loupe replay --case issue.json --url URL
loupe replay --case issue.json --url URL --expect pass
```

An optional local `--prepare EXE --allow-writes` hook receives the fixture JSON on stdin and `LOUPE_CASE_URL` in the environment. Run only a trusted case and setup on a disposable app.

### Record Flow Checks (`form.record_checks`, on `main`)

`form.record_checks` verifies six stateful record flows: `row_edits` (scoped row updates), `drag_cancels` (aborted drag resets), `equivalent_actions` (matching outcomes across alternate UI paths), `validation_recoveries` (recovering from rejected input), `autosave_switches` (switching rows mid-autosave), and `upload_races` (competing uploads). Each check requires stable row IDs plus either explicit declarations—as in [testdata/recordflows/manifest.json](testdata/recordflows/manifest.json)—or an AI plan backed by source evidence, while pass/fail verdicts are always decided by the CLI. For `upload_races`, the CLI synthesizes `loupe-a.png` and `loupe-b.png` automatically, so no arbitrary local image files are needed.

Start the disposable demo server:

```sh
go run ./testdata/recordflows --listen 127.0.0.1:8425
```

In another terminal, generate, check, and inspect coverage:

```sh
loupe generate --url http://127.0.0.1:8425 --include-action-success --out records.yaml
loupe check --config records.yaml --out .loupe/records
loupe coverage --report .loupe/records/report.json
```

Start a fresh server for each clean run, and pass `--broken` to a separate fresh server to verify failure detection. Without a manifest, export source context for your agent, have it put source quotes in `record_plans` `evidence`, and run with the plan:

```sh
loupe generate --url URL --include-action-success --source app.js --context
loupe generate --url URL --include-action-success --source app.js --ai-plan plan.json --out records.yaml
```
