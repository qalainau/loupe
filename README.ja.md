# Loupe（ルーペ）

[English README](README.md) | [動画・図解ガイド ＆ Loupe Pro 事前登録 (warpui.com/loupe)](https://warpui.com/loupe)

Web アプリや管理画面（Laravel Go / Asaka / Filament / Inertia / React など、あらゆる HTTP アプリ）向けの、**AI ファースト超高速ブラウザ視覚・操作テスト CLI & MCP サーバー**です。

**Go 単一バイナリ**で動作し、Node.js や Playwright のインストールは不要です。ローカルの Chrome / Chromium を CDP（Chrome DevTools Protocol）で直接制御し、複数ルート・Light / Dark / Mobile / RTL を並列撮影、DOM 異常を自動検知し、1 枚の **Contact Sheet PNG** にまとめて出力します。

## 対象ユーザー・対応する FE / BE

**ブラウザで開ける Web アプリ（HTTP / HTTPS）なら、フロントエンド・バックエンドを問わずそのまま使えます。** アプリ側へのライブラリ導入は不要です。

- **対応フロントエンド（FE）**：React / Next.js / Vue / Nuxt / Svelte / Astro / Inertia / Livewire / Blade / HTMX / 素の HTML+CSS / WASM・Canvas
- **対応バックエンド（BE）**：Laravel（PHP / Go / Rust）/ Rails / Django / FastAPI / Express・Node.js / Go / Rust / 静的サイト（Vercel・Cloudflare・S3 等）
- **さらに深い自動連携**：`/_loupe/manifest.json` は言語非依存の HTTP JSON プロトコルなので、**Laravel PHP / Filament PHP・Asaka・Laravel Go・Rails などどの BE でも** 1 エンドポイント返すだけで全ルート自動発見・ロール別検証・`--affected` 差分実行に対応します（マニフェスト無しでもサイドバー自動巡回＋`filament.*` 未翻訳キー検知が標準動作。Go プロジェクトは `loupetest` でも直接呼び出し可能）
- **特におすすめ**：AI エージェント（Claude Code / Codex / Antigravity）で UI を直す開発者、管理画面・業務アプリ・LP を Light/Dark/Mobile で一括検品したい方、複数本番サーバを定期監視＋検収 HTML レポートを出したい方

## フォームの点検とシナリオ生成

check を --url 付きで実行すると、Chrome で表示可能なテキスト入力を見つけ、隔離されたオフライン再生で入力・一文字削除・再入力と標準の制約を確かめます。入力検証の結果は report.json の shots[].inputs に記録されます。

```bash
go install github.com/qalainau/loupe/cmd/loupe@v0.3.0
loupe check --url http://localhost:8000/application
```

generate コマンドは、Filament アダプターのフォーム定義または表示時の HTML から再実行可能な YAML 手順を生成します。生成される手順には、Wizard の往復と入力値の保持、モーダル Action を開いて閉じる操作が含まれます。

```bash
loupe generate --url http://localhost:8000/application --out loupe.yaml
loupe validate --config loupe.yaml
loupe check --config loupe.yaml
```

汎用フォームURLでは、generate が隔離したブラウザ上でチェックボックス・ラジオ・選択肢、タブや折り畳み、コンテキストメニュー、IDを持つHTMLドラッグ項目の並べ替えなどを探索し、観測した状態の変化を次回の期待結果としてYAML化します。現状の挙動を基にするため、製品の意図と照合してから利用してください。標準の探索はページごとに32操作、深さ3で、--max-transitions と --max-depth で調整できます。観測不能な結果や予算上限への到達は --context の notes に記録されます。AIに仕様やハンドラを伝えるには、--source で対象ファイルを明示してください。

generate に --context を付けて実行すると、フォームの構造とエージェント用指示が標準出力へ出ます。エージェントに実際の業務目的を伝えて JSON シナリオを生成させ、--ai-plan で YAML に取り込みます。通常の check 実行に AI 呼び出しは不要です。

```bash
loupe generate --url http://localhost:8000/application --context \
  --intent "Revise an earlier answer and verify that the price is retained" > form-context.json
```

> form-context.json を読み、価格を入力したあと前のステップに戻って SKU を修正しても価格が保持されるシナリオを、指定の JSON 形式で scenarios.json に保存してください。

```bash
loupe generate --url http://localhost:8000/application --ai-plan scenarios.json --out journeys.yaml
loupe validate --config journeys.yaml
loupe check --config journeys.yaml
```

生成した YAML は本物のアプリを操作するため、テスト環境で validate と check を実行してください。サーバー内部固有のルールや Canvas ジェスチャーには別途テストを用意してください。

自動化時は --ai-command に実行ファイルのパスを指定できます。標準入力からコンテキスト JSON を受け取り、標準出力へシナリオ JSON を出力します。

フィールド定義を使うには、ローカル開発環境の Filament v5 アプリにアダプターの 0.2 系 を入れ、PanelProvider に LoupePlugin を登録したうえで、generate にパネル URL と --route を指定します。すでに登録済みでも古いリリースにはフォームメタデータが含まれません。

```bash
composer require --dev qalainau/loupe-filament:^0.3
```

```php
->plugin(\Loupe\Filament\LoupePlugin::make())
```

```bash
loupe generate --url http://localhost:8000/admin --route products-create --out products.yaml
```

`loupe generate --url http://localhost:8000 --route NAME` を実行すると、マニフェストを読み取り、ブラウザ探索の対象ルートでは描画済みのフォームにアクセスし、各アダプタの静的解析とブラウザ探索を組み合わせてテストを生成します。Next.js・Nuxt の `formSchemas`／`formRules`（スキーマ未指定ページにも対応）、Laravel のリテラルな `FormRequest::rules` 配列、Filament のスキーマ・ウィザード・モーダルアクション、Rails の無条件な Active Model 制約、Django の `FormView.form_class` フィールドを自動で読み取れます。取得したサーバ側のルールはテスト入力の選定に役立ち、UI の妥当性チェックはブラウザ上の描画制約を検証するため、動的ルールや未対応パターンの扱いを含めた探索詳細とスキップメモは `--context` で確認してください。

### フォーム定義から生成するテスト

これらのオプションは `0.3.0` から使えます。Loupe は任意の manifest v1 にある `field_validation` の `visible_when` / `required_when` / `disabled_when` 条件と `form.paths` のナビゲーション手順を読み込み、`form.unsupported` エントリはコンテキスト、生成される YAML、check レポートにフィールド名と理由を示します。

アクションのキャンセルテストでは、ダイアログが閉じること、入力値の保持、HTTP リクエスト、flash を確認できます（例: `cancel.request` にリクエストマッチャー `{"method":"POST","path":"/orders/preview"}` を指定し、`sends_request:false` と組み合わせる）。オプトインするには `loupe generate --include-action-success` を使います。読み取り専用の `check` では `side_effects` シナリオがスキップとして一覧表示され、Chrome をウォーム状態のままにしてもブラウザストレージは実行ごとに分離されます。

## 主なコマンド

```bash
# 画面をまとめて撮影・監査（管理画面のルートや詳細ページを自動発見）
loupe check --url http://localhost:8000/admin

# ローカルサーバーの自動起動・ログイン・撮影を一括実行
loupe check --url http://localhost:8000/admin \
  --cmd "go run ." \
  --email admin@example.com --password secret \
  --out .loupe/after

# 変更前後のスクリーンショットを比較し、差分を赤枠ハイライト（1% 以上変化で exit 2）
loupe diff --base .loupe/before --cur .loupe/after --fail-on-diff 1.0

# 撮影と同時に前回基準と自動 Diff ゲート（デプロイ直後チェック向け）
loupe check --url https://example.com --read-only --baseline .loupe/before --fail-on-diff 1.0 --max-ttfb-ms 800

# クライアント提出用の単一 HTML 検収レポートを生成（PDF 印刷対応・--base で差分画像も同梱）
loupe report --in .loupe/latest --base .loupe/before --out acceptance-report.html

# プロジェクト用の loupe.yaml だけを生成（アダプタ導入・初回実行まで行うときは `loupe init --install`）
loupe init --sample

# AI エージェント（Claude Code / Codex / Antigravity）向け stdio MCP サーバーを起動
loupe mcp

# 前回からスキーマハッシュが変わったルートだけを差分実行
loupe check --url http://localhost:8000/admin --affected

# 本番 URL 向けの安全な読み取り専用チェック（POST/PUT/DELETE 等の破壊操作をブロック）
loupe check --url https://example.com --read-only

# 複数サーバを一括チェック（servers.yaml に targets: を列挙）
loupe check --config servers.yaml

# 定期巡回パトロール＆異常時のみ Slack / Discord Webhook・OS 通知
loupe watch --config servers.yaml --interval 10m --webhook https://hooks.slack.com/services/...

# 常駐している Chrome デーモンを停止
loupe stop
```

## 撮影設定

`loupe.yaml` に対象 URL、マスク対象セレクター、名前付きビューポート、操作ステップを記述します。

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

名前付きビューポートを定義すると、既定のバリアントが置き換わります。アサーション・待機・`looks` ステップだけで構成されたシーケンスは、すべての名前付きビューポートで実行されます。それ以外のシーケンスは、最初の名前付きビューポートで 1 回だけ実行されます。コンテキストメニューを開く操作は、上記の `right_click` ステップで記述します。

`mobile: true` のビューポートはタッチ端末としても動きます。ページを読み込む前にタッチエミュレーションを有効にするので、`(pointer: coarse)`・`(hover: none)`・`ontouchstart`・`navigator.maxTouchPoints` がスマートフォンと同じ値になり、デスクトップで読んだページを切り替えるのではなく、モバイル用に読み直します。幅の狭い非モバイルのビューポートでタッチだけ使いたいときは `touch: true` を付けます（`mobile: true` と `touch: false` の組み合わせは検証で弾きます）。

ブラウザのロケールは固定です。日付や `Intl` の出力が OS の言語に左右されないよう、既定は `en-US`、looks のロケール別バリアントではそのロケール（`pt_BR` は `pt-BR`）を使い、`headers:` に指定がなければ同じ `Accept-Language` ヘッダーも送ります。Chrome はソフトウェア WebGL（SwiftShader）で動くので、WebGL 2 を使う地図ページも描画されます。ログインページではないページがログインページに飛ばされた場合（例: `/secret` が `/login` へ転送）は `redirected to the login page (/login)` で FAIL にします。意図した転送のルートには `expect_status`（302・401・403）を書いてください。HTML 以外のレスポンス（JSON・Web マニフェスト）はページとして検査せず、スクリーンショットと HTTP のチェックだけを行い、looks と DOM のチェックは流しません。

保存される PNG は元のピクセルをそのまま保持し、セレクターに一致する領域がある場合は `*.png.mask.json` が PNG の隣に並びます。差分を比較するときは両方を一緒にコピーしてください。

設定の検証には `loupe validate --config loupe.yaml` を実行します。MCP から実行するときは `loupe_check` に `{"config":"loupe.yaml"}` を渡します。

### 意図してページを除外する（`skip:`）

マニフェストのルートのうち、撮影したくないものがあります（たとえば既定ユーザーでは 403 になるページや、ログイン中のユーザーを切り替えてしまうリンク）。理由を付けて列挙します。

```yaml
skip:
  - page: /admin/audit-log
    reason: 既定ユーザーでは 403 になる
  - page: /admin/impersonate/*
    reason: ログイン中のユーザーを切り替えるリンク
```

`page` はクエリ文字列とフラグメントを除いたルートのパスと照合します（`/admin/users?tab=a` や `/admin/users#action` は `/admin/users` に一致します）。末尾の `*` は、その前置きで始まるすべてのパスに一致します。`reason` が空のエントリは無視され、`loupe validate` が警告を出します。除外したページは撮影されません。レポートの `skipped_routes` に、各ページ（ルートと理由）が載ります。マニフェストが解決できなかったページ（下記）も同じ欄に載ります。

ウォッチ実行では、`fail` モードと `warn` モードが状態変化と復旧時に通知を送ります。`always` モードはすべてのスイープで通知を送ります。

## 複数サーバ一括チェック＆定期監視（`targets:` + `loupe watch`）

```yaml
# servers.yaml
read_only: true
dark: false
mobile: true
watch:
  interval: 10m
  webhook: ${SLACK_WEBHOOK_URL} # .env.loupe または環境変数から展開
  notify_on: fail               # fail / warn / always
  notify_os: true               # macOS / Linux デスクトップ通知
  concurrency: 4
targets:
  - name: prod-lp
    url: https://example.com
    routes:
      - path: /
      - path: /pricing
  - name: prod-app
    url: https://app.example.com
    dark: true
```

- `loupe check --config servers.yaml`：全サーバを並列一括チェックし、1 台が落ちていても残りのサーバ結果をすべて返します
- `loupe watch --config servers.yaml`：一定間隔で自動巡回し、異常時だけ通知＆Loupe Pro へ送信します

## 見た目チェック（`looks:`）

見た目チェックは、各バリアントで描画が落ち着いたあとのページを読み、スクリーンショットだけでは数えられない問題を報告します。文字切れ、スマートフォンの画面外に出たボタン、ほかの要素の下に隠れた文字、背景のないポップアップ、CJK 文字の間の余計な空白、重なった canvas の文字、ダークモードに残った明るい箱、ロケールに追従しない `<html lang>`、未翻訳のキーが対象です。`transparent` は画面に出ている文字（ビューポート内で、隠れておらず、ほかの要素に覆われていないもの）だけを数え、`light-box` は画像・フレーム・canvas を除きます。`looks:` セクションを書く（またはマニフェストの既定値を使う）と有効になります。`loupe check --all` で流します。設定例は [`testdata/examples/looks.yaml`](testdata/examples/looks.yaml) です。

```yaml
looks:
  scope: '[class*="app-"]'   # このセレクターの中だけを数える（既定は body）
  checks: [errors, lang, keys, clipped, offscreen, transparent, covered, cjk-space, text-overlap, light-box]
  key_patterns: ['^[a-z][a-z0-9_-]*(\.[a-z0-9_-]+)+$', '(?<![A-Za-z0-9_\\@-]|<\/?)[a-z][a-z0-9-]*::[a-z0-9_-]']   # 既定値。文中に書いたタグ（`<x-shop::footer />`）や code・kbd・samp・pre の中の `name::` はキーとみなさない
  locales: [ja, de, fr]        # 既定はマニフェストの locales から先頭を除いたもの
  locale_param: lang           # または locale_url: '{url}?lang={locale}'
  locale_viewport: narrow      # 既定は最も狭いビューポート
  desktop_locales: [de, fr]    # "desktop" という名前のビューポートでも流す
  dark_class: dark             # 任意。ダークのバリアントで <html> に付くクラス
  baseline: looks-known.json
  viewports:                   # トップレベルの `viewports:` と同じ形。loupe.yaml に `viewports:` がないときだけ使う（Filament アダプターが出す）
    - {name: desktop, width: 1440, height: 900}
    - {name: narrow, width: 390, height: 844, mobile: true}
  vendor_texts:                # フレームワーク自身の訳。cjk-space はこの文と全体が一致するブロックを見ない
    ja: [':label 作成']        # `:name` の形のプレースホルダーは何にでも一致する
  allow:
    - {page: /reports/print, check: light-box, selector: .app-paper, reason: "紙は白でよい"}
  contrast:                    # スコープの中の axe-core color-contrast（dark・narrow・desktop、既定の言語）
    min: 3                     # 比がこれより小さいものだけ数える（既定 3）
    exclude: ['.app-placeholder']
    recolor:                   # {name, vars} 1 つか、その配列。1 つずつが desktop での追加の 1 回で、記録は desktop-<name>
      - {name: amber, vars: {'--primary-600': '#d97706'}}
      - {name: yellow, vars: {'--primary-600': '#ca8a04'}}
  modals:                      # /orders#create というルートは /orders?action=create を開く
    param: action
    table_param: tableAction   # 任意：/orders#table:export は /orders?tableAction=export を開く
    scope: '.app-modal'
    locales: [ja, de]          # ダークに加えて流す言語（既定は locales のうち ja・zh_CN・zh_TW・de）
    discover: 'button[data-action]'   # 任意。この属性が示すアクションも開く（属性の既定は data-action）。`filament` は mountAction() のボタンを探す
    none_state: 'window.appDismissed === true'   # 任意：モーダル無しでアプリがアクションを閉じたとき true になる JS 式（{kind} は "action" か "tableAction"）
    watch: 'document.addEventListener("app:dismissed", () => { window.appDismissed = true })'   # 任意：モーダルの撮影でだけ、ページのスクリプトより先に入れる JS。閉じた状態が次の確認までに消えても none_state が読めるようにする
    skip: [{action: save, reason: "ジョブを走らせる"}]   # 開かない（書いたものも見つけたものも）。reason が無い項目は無視
  spa: {detect: 'typeof window.go === "function"', navigate: 'go({url})'}   # 1 つのタブで全ページを移る
viewports:
  - {name: reduced-motion, width: 1366, height: 900, media: {prefers-reduced-motion: reduce}}   # motion を流す
  - {name: forced, width: 1366, height: 900, media: {forced-colors: active}}                    # forced-focus・forced-selected を流す
```

- すべてのページを、有効なすべてのバリアント（ライト・ダーク・モバイル・RTL、または名前付きビューポート）で流します。ロケールごとに別の URL になるため、複数のタブで並列に流れます。`--all` は全ページを全バリアントで撮るようになりました。以前の動き（ダッシュボードとリソース一覧だけで dark / mobile / RTL）に戻すには `--key-screens-only` を付けます。
- 指摘は `検査|ページ|言語|幅|種類` の鍵ごとに数えます。`baseline` ファイルの数を超えるとそのショットは FAIL、少ないときは注記だけです。baseline ファイルがなければ、すべての指摘が FAIL です。通った実行は、見つかった数より多い baseline の項目を自動で下げます（流さなかったバリアントの鍵はそのまま）。`--keep-looks-baseline` で止められます。`--update-looks-baseline` は、流したバリアントの数だけを書き直し、ほかは残します。`reason` のない `allow` は無視されます。
- レポートには、ショットごとの `looks` と、`summary.looks` の検査ごとの合計が入ります。window の `error` イベント（`ResizeObserver loop` を含む）と、処理されなかった Promise の reject も、コンソールエラーと同じ扱いで報告します。
- ビューポートには `media:` を書けます（例：`prefers-reduced-motion: reduce`）。ページを読み込む前にエミュレートします。
- `contrast` は、スコープがページにあるときだけ組み込みの axe-core（MPL-2.0。`THIRD_PARTY_NOTICES.md` 参照）を差し込み、比が 0 より大きく `min` より小さい `color-contrast` のノードを数えます。ロケールのバリアントと `media:` のあるバリアントは測りません。`recolor`（`{name, vars}` 1 つか、その配列）は `:root` の CSS カスタムプロパティを書き換え、transition の終わりを待って、`desktop` バリアントでパレットごとに 1 回ずつ追加で流します。記録は `desktop-<name>`（kind は `color-contrast@<name>`）です。いちばん薄くなる色が主色によって変わるときは複数のパレットを使います。薄い主色の地に主色の字のチップは Amber でいちばん薄く（2.74）、primary-600 の地に白い字は Yellow でいちばん薄くなります（2.94。Amber は 3.2）。Filament アダプターは、入れてある Filament の `Color::Amber` と `Color::Yellow` から `amber` と `yellow` を出します。塗り替えの検査は `looks.scope` を指定したときだけ行います。ほかの色に替えたときの自分の部品を調べるためのもので、ページ全体にかけると Filament 自体の primary のボタンまで数えてしまうからです。統一の baseline の代わりに、`contrast.axe_baseline` に `{"<variant> <page>": {"color-contrast": n}}` 形式のファイルを指定できます。その場合、contrast の鍵は幅の代わりにバリアント名（`dark`、`desktop-amber`）を持ち、`--update-looks-baseline` は統一の baseline ファイルへ書きます。
- `modals`：ルートを `path#actionName` と書くと（`--routes`・マニフェスト・`routes:` のどれでも）`path?<param>=actionName` を開き、`scope` が見えるまで待って、モーダルの中だけを、ダークとモーダル用の言語で検査します。鍵のページは `path#actionName` です。開かないモーダルは `modal action X did not open` で FAIL です。`discover` を指定すると、各ページで見つけたアクションも 2 回目のまとまりで開きます。
  - `table_param`：`path#table:name` というルートは `path?<table_param>=name` を開きます（Filament の表のアクション）。`table_param` が無いとこのルートは捨てて、実行の注記に書きます。
  - `discover: filament` は予約された値で、セレクタではありません。`.fi-modal` の外にある `[wire:click]`・`[x-on:click]` の要素から、`mountAction('name')` の呼び出しがちょうど 1 つのものを探します。引数が無ければページのアクション（`?<param>=name`）、コンテキストが `{table: true}` だけなら表のアクション（`?<table_param>=name`）です。レコード・ほかの引数・一括のものと `viewCode` は飛ばします。同じアクションは、最初に見つけたページで 1 回だけ開きます。
  - `none_state` はページの中で評価する JS 式です。Filament などは、URL から開いたアクションにモーダルが無い（書き出し・保存のボタンなど）と、アクションを閉じてしまいます。`none_state` があると、`scope` が見える（モーダルが開いた）、`none_state` が true（モーダル無し：PASS で、検査はしない）、5 秒経つ（これは今までどおり FAIL）のどれかまで待ちます。実行の注記に `modals: opened N (...), no modal M (...)` と出ます。`none_state` が無いときは今までどおり、開かないモーダルは FAIL です。`watch` はモーダルの撮影でだけ、ページのスクリプトより先に入れる JS です。アプリが並行して出したリクエストが数ミリ秒で閉じた状態を上書きし、確認（ポーリング）が見逃すときに使います。`watch` で状態を消えない変数に記録し、`none_state` でそれを読みます。`none_state` が必要です（無いと警告）。
  - `skip` は、書いたものも見つけたものも、開かないアクション（`name` か `table:name`）の一覧です。`reason` が無い項目は無視します。
  - 安全：アプリが守っていないと、URL からアクションを開くとそのアクションが実行されます。そのため `discover: filament` は `none_state` が無いと何もせず（実行の注記に書きます）、読み取り専用の守り（`--read-only`）はモーダルの撮影でも書き込みリクエストを止め、Filament アダプターは、入れてある Filament に `mountedFromUrl` の守りがあるときだけ `modals` を出します。
- `looks` ステップ（操作したあとの状態）：上の検査は読み込みが落ち着いたページを見るので、掘り下げたチャートの道すじ・畳んだ領域のダークでの名前・絞り込みのチップのように、操作のあとにだけ出る問題は測れません。その状態ができたところに `looks` ステップを置きます。

  ```yaml
  routes:
    - path: /reports
      steps:
        - {action: click, selector: '.drill-down'}
        - {action: looks, name: drilled-down}                    # 状態の名前。ルートの中で重ならない
        - {action: looks, name: filter-chip, selector: '.filters', colors: [as-is, dark], covered: false}
  ```

  `name` は状態の名前です。`selector` はスコープで、省略すると、開いているモーダル（`.fi-modal-window`、または `looks.modals.scope`）が見えていればその中、なければ `looks.scope` です。`colors` は色のモードで、省略すると `as-is`・`dark` と、`contrast.recolor` の名前すべてです。ステップは CSS の transition を終わらせ（`document.getAnimations()` の有限のもの）、字と配置の検査（`clipped`・`offscreen`・`transparent`・`cjk-space`・`text-overlap`、モーダルの外、または `covered: true` なら `covered` も）を今の色で 1 回、そのあと axe の `color-contrast` を各モードで流し（`dark` は `<html>` に `dark_class` を付け、recolor の名前はその変数を入れる）、終わったら元に戻します。`allow`・`vendor_texts`・`contrast.min`・`contrast.exclude` は落ち着いたページと同じものを使い、`looks.checks` で有効な検査だけを流します。見つかったものはそのショットのもので、鍵は `check|<page>@<name>|lang|width|kind` です。contrast の kind はモードを含み（`color-contrast`・`color-contrast@dark`・`color-contrast@amber`、バリアントは `step-<mode>`）、ほかの findings と同じ統一の baseline と `--update-looks-baseline` で扱い、baseline を超えたらそのショットは FAIL です。読むだけのステップなので、これとアサーション・待機だけのシーケンスはすべてのビューポートで、それ以外のシーケンスは最初のバリアントだけで実行されます。`loupe validate` は `name` の無い `looks` ステップと、名前の重なりを弾きます。
- `spa`：最初のページで `detect` が真なら、1 つのタブで `navigate`（`{url}` は JS の文字列になります）を使って全ページを移り、最初のページへ戻ります。移るたびに、新しい JS エラーがないこと、スコープの要素が失われていないこと（0 個になる、または 2 割を超えて減ると指摘。時間で少し揺れる数は見ない）、canvas が全読み込みより減っていないこと、id が重複していないことを確かめます。真でなければレポートに `spa skipped` と注記します。
- `motion`（10ms まで・smooth スクロール・`element.animate()`）、`forced-focus`、`forced-selected` は、`media:` が `prefers-reduced-motion: reduce` または `forced-colors: active` のバリアントだけで流れます。動きを減らすバリアントには `finishMotion` を入れません。
- `vendor_texts`（`{ロケール: [文字列]}`。マニフェストの一覧と結合）は、フレームワーク自身が訳した、アプリ側では直せない文を書きます。たとえば Filament の日本語の「Create :label」（`:label 作成`。画面では「会議室 作成」）です。`cjk-space` は、タグを除き空白を 1 つにまとめたブロックの文全体が、そのショットのロケールの文字列のどれかと一致するとき、そのブロックを見ません。`:name` の形のプレースホルダーは何にでも一致します。Filament アダプターは、入っている `vendor/filament/*/resources/lang/{ja,zh_CN,zh_TW}` と、`file-upload.js` にある FilePond のラベルから、CJK 文字が空白に接する文字列だけを選んで書きます。アダプターを使わないときは `php adapters/filament/bin/vendor-texts.php --vendor ./vendor --locales ja,zh_CN,zh_TW` で一覧を出し、`looks:` の下に貼ります。
- 全体の `--timeout` に達すると、流せなかったショットは `SKIPPED` になり、レポートに `not run: --timeout N s reached` と出て、終了コードは 0 になりません。`--timeout` を指定しないときの既定は `ショット数 × 3 秒 ÷ 並列数`（最低 60 秒）まで伸び、値を表示します。検査は完全に読み込まれた http(s) の文書を待ち、準備できないときは looks の指摘ではなく `capture timing` の問題としてショットを FAIL にします。
- `--looks` / `--looks=false` で検査をオン・オフします。マニフェストに `locales` があればロケールの一覧に使い、`rtl_supported` があれば、`--rtl=false` を渡さない限り RTL のショットも撮ります。

## Go テスト連携（`loupetest`）

```go
// 1 行で全画面の見た目チェック
loupetest.Check(t, srv.URL+"/admin", loupetest.Options{
    Dark:           true,
    Mobile:         true,
    SkipIfNoChrome: true,
})

// 1 つの Chrome プロセスを共有して CRUD / D&D 操作フローを並列実行
suite := loupetest.NewSuite(t, srv.URL)
suite.Flow("orders-crud", "/admin/orders").
    Click("New Order").
    Fill("Order Number", "ORD-2026").
    Select("Status", "Processing").
    Click("Create Order").
    AssertText("ORD-2026")
suite.Run()
```

## フレームワーク連携マニフェスト（`/_loupe/manifest.json`）＆公式アダプタ

各フレームワーク向けアダプタが `GET {prefix}/_loupe/manifest.json` を返すと、Loupe は自動でマニフェストモードに切り替わり、全ルート自動発見・`--affected` 差分実行・契約検証を行います（いずれも本番環境では自動で 404 無効化）：

| フレームワーク | インストール | 導入（1〜2 行） |
|---|---|---|
| **Filament PHP v5** | `composer require --dev qalainau/loupe-filament`（[Packagist](https://packagist.org/packages/qalainau/loupe-filament)） | `$panel->plugin(LoupePlugin::make())` |
| **Laravel PHP**（Inertia / Livewire / Blade） | `composer require --dev qalainau/loupe-laravel`（[Packagist](https://packagist.org/packages/qalainau/loupe-laravel)） | `LoupeServiceProvider` 自動登録 |
| **Next.js**（App / Pages Router） | `npm install -D loupe-next`（[npm](https://www.npmjs.com/package/loupe-next)） | `export const GET = createLoupeManifestHandler()` |
| **Nuxt 3 / 4** | `npm install -D loupe-nuxt`（[npm](https://www.npmjs.com/package/loupe-nuxt)） | `export default defineEventHandler(createLoupeNuxtHandler())` |
| **Ruby on Rails 7 / 8** | `gem "loupe-rails", group: [:development, :test]`（[RubyGems](https://rubygems.org/gems/loupe-rails)） | `mount Loupe::Rails::Engine => "/_loupe"` |
| **Django 4 / 5** | `pip install loupe-django`（[PyPI](https://pypi.org/project/loupe-django/)） | `path("_loupe/", include("loupe_django.urls"))` |
| **Asaka / Laravel Go** | 本体内蔵（`panel.WithLoupe(...)`）＋[`loupetest`](loupetest/) | `panel.WithLoupe(...)` 1 行 |

マニフェストモードでは以下を追加検証します：

- 各ルートの想定 Inertia コンポーネント名
- リソースの想定カラム・フォーム項目
- 複数ロール（権限）別の `BrowserContext` 隔離テスト
- HTTP `Server-Timing` とスキーマハッシュによる差分実行（`--affected`）
- `skipped_routes: [{path, reason}]`：アダプタが見つけたが、Loupe がアクセスできるパスにできなかったページ（たとえばサンプル値のないルートパラメータ）。リクエストはせず、レポートの `skipped_routes` に、`skip:` で除外したページと並べて載せます。

## 自動検知する項目

- 未捕捉の JavaScript 例外・コンソールエラー
- HTTP 4xx / 5xx ネットワークエラー（レスポンス本文スニペット＋1500ms 以上の遅延 API も `network_issues` に記録）
- HTTPS の SSL/TLS 証明書有効期限（`--tls-warn-days`、既定 14 日以下で WARN・期限切れで FAIL）
- ページ TTFB / Load 時間（`--max-ttfb-ms` 超過で WARN）
- 横スクロールはみ出し（`scrollWidth > clientWidth`）
- 画像の読み込み失敗（アドレスがあり、表示されている `<img>` が読み込み後に画素ゼロのもの。空の `src=""` の置き場所・非表示の画像・まだ要求されていない lazy 画像は数えません）
- ダークモードでの白抜け（`looks:` が有効で `light-box` チェックが入っているときは、そちらが正で、`looks.scope`・`looks.allow` が効きます。それ以外のときは `ignore_selectors` に一致する要素を除きます）・コントラスト異常
- 画面外に切れたボタン・操作要素（スクリーンリーダー専用の層など、祖先に切り取られて見えないもの、`.sr-only`・`aria-hidden`・1px の clip で隠したものは数えません）
- ローディング表示の残留・未翻訳キー（`asaka.*`, `filament.*`, `validation.*`, `auth.*` 等）
- Light / Dark / Mobile / RTL の並列チェック
- MHTML スナップショットは、FAIL のショットすべてと、1 回の実行で最初の 20 件の WARN のショットで保存します（WARN が何百件あっても遅くなりません）。すべてのショットで保存するには `--snapshots` を付けます

## 画像・動画付き完全ガイド

実測ベンチマーク・実キャプチャ画像・1080p 解説動画つきの完全ガイドは [https://warpui.com/loupe](https://warpui.com/loupe) をご覧ください。

## ワークフロー検査・ミューテーション・最小化（0.3.0）

同梱デモを起動し、別端末で生成と検査を実行します。

```bash
go run ./testdata/workflows
```

```bash
loupe generate --url http://127.0.0.1:8419 --include-action-success --out journeys.yaml
loupe check --config journeys.yaml
```

不具合版をポート `8420` で別起動し、`--url` を上書きして検証できます。

```bash
go run ./testdata/workflows --broken --listen 127.0.0.1:8420
loupe check --config journeys.yaml --url http://127.0.0.1:8420
```

生成される検査は、`output for` または `form.order_checks` による編集順の結果比較、`search_races` による古い検索応答の保留と解放、`actions[].single_request` の二重クリック、`persistence`（`save`・`saved` 確認・`reopen`・値や任意の順序の検証と `cleanup`/`cleaned`）、IME・貼り付け、`tab_order`・`restore_focus` を扱います。Chrome の変換中 Enter は OS の辞書候補を操作しません。

保存確認と二重送信はテスト用データ限定のオプトインで、`--read-only` ではスキップされます。`--context`/`--source` と `--ai-plan` または `--ai-command` を使えば、AI に順序比較を提案させることもできます。

既定で読み取り専用のミューテーション（`clear-on-click`、`context-click`、`drop-noop`。結果は `detected`/`survived`/`not_applied`/`inconclusive`）を実行できます。

```bash
loupe mutate --config journeys.yaml --out .loupe/mutations
```

`broken.yaml` の `url` を `8420` に変えて次を実行すると、元の手順とエラーを再現して短縮します。

```bash
loupe minimize --config broken.yaml --route order-input-order-1 --control-url http://127.0.0.1:8419 --out minimal.yaml
```

設定の詳細は [testdata/workflows/server.go](testdata/workflows/server.go) の contract 実例を参照してください。

### 探索ウォーク（`loupe explore`）

2 つのターミナルで正常版と故障版のデモを起動します。

```sh
go run ./testdata/journeys --listen 127.0.0.1:8423
```

```sh
go run ./testdata/journeys --listen 127.0.0.1:8424 --broken
```

両方の URL を指定して探索を実行します。

```sh
loupe explore --url http://127.0.0.1:8424/toggles --control-url http://127.0.0.1:8423/toggles --seed 7 --depth 5 --trials 3 --out walks
```

`loupe explore` は画面上の操作を連続して選び、失敗を保存したときは終了コード `2` で終了します。失敗した項目名は `walks/explore.json` で確認します。代わりに `loupe explore --config` を使うと、書き込みを伴わないシナリオ断片を組み合わせて実行できます。

### ミューテーションカバレッジ（`loupe coverage`）

```sh
loupe coverage --report .loupe/mutations/baseline/report.json --mutations .loupe/mutations/mutations.json
```

業務上の影響を自動で推論できない場合は、操作（operations）とアサーション（assertions）に一致する `outcome:` ラベルを付けてください。

### ブラウザ履歴・保存リトライ・同時編集チェック

- `form.history_checks`: ブラウザ履歴チェック。
- `retry_saves`: 最初の保存成功レスポンスを横取りしてから再試行し、件数を確認します。
- `concurrent_edits`: 古い状態の 1 件を 2 つのタブで編集します。任意の `open_tab` 識別子にはローカルの `peers` 設定を使います。

後ろ 2 つ（`retry_saves`・`concurrent_edits`）は、使い捨てデータ上で `loupe generate --include-action-success` を使って生成する必要があります。契約の詳細は [testdata/journeys/manifest.json](testdata/journeys/manifest.json) を参照してください。

### 生成スペックの同期（`loupe sync`）

```sh
loupe generate --url URL --out fresh.yaml
loupe sync --config loupe.yaml --generated fresh.yaml --out proposal.yaml
```

CI では `--check` を、以前の生成結果の指定には `--base` を使います。入力には完全なファイルを渡してください。手編集は保持され、競合がある場合は 0 以外の終了コードで終了します。

### 再現ケースのパックと再生（`loupe pack` / `loupe replay`）

```sh
loupe pack --config minimal.yaml --route NAME --report report.json --expected "..." --fixture seed.json --out issue.json
```

`loupe pack` は、選択した生のルート・エラー・任意のデータを含むケースをローカルに出力します（自動アップロードは行いません）。共有前にケースの中身を確認し、合成データ（synthetic fixtures）のみを含めてください。

```sh
loupe replay --case issue.json --url URL
loupe replay --case issue.json --url URL --expect pass
```

ローカル実行向けの任意オプション `--prepare EXE --allow-writes` を使うと、標準入力にフィクスチャ JSON、環境変数に `LOUPE_CASE_URL` が渡されます。信頼できるケースと準備スクリプトのみを、使い捨てアプリ上で実行してください。

### レコード操作チェック（`form.record_checks` / `main`）

`form.record_checks` は状態を持つ 6 種類のレコード操作を検証します。行単位の更新（`row_edits`）、ドラッグ中止時の復元（`drag_cancels`）、別操作でも同じ結果になることの確認（`equivalent_actions`）、バリデーション失敗からの復帰（`validation_recoveries`）、自動保存中の行切り替え（`autosave_switches`）、競合アップロード（`upload_races`）です。実行には行の安定 ID に加え、[testdata/recordflows/manifest.json](testdata/recordflows/manifest.json) のような宣言か根拠付きの AI プランが必要で、合否は常に CLI が判定します。`upload_races` では CLI が合成画像 `loupe-a.png` と `loupe-b.png` を自動生成するため、任意のローカル画像は不要です。

使い捨てのデモサーバーを起動します。

```sh
go run ./testdata/recordflows --listen 127.0.0.1:8425
```

別の端末で生成・検証・カバレッジ確認を実行します。

```sh
loupe generate --url http://127.0.0.1:8425 --include-action-success --out records.yaml
loupe check --config records.yaml --out .loupe/records
loupe coverage --report .loupe/records/report.json
```

状態を引き継がないよう通常実行ごとに新しいサーバーを起動し、失敗検知を確かめるときは別の新しいサーバーに `--broken` を付けて使い分けます。宣言がないアプリではソースの文脈を出力し、エージェントが `record_plans` の `evidence` に引用を入れたプランを渡します。

```sh
loupe generate --url URL --include-action-success --source app.js --context
loupe generate --url URL --include-action-success --source app.js --ai-plan plan.json --out records.yaml
```
