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

# プロジェクト用の loupe.yaml とサンプルテストを生成
loupe init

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

名前付きビューポートを定義すると、既定のバリアントが置き換わります。アサーションと待機だけで構成されたシーケンスは、すべての名前付きビューポートで実行されます。それ以外のシーケンスは、最初の名前付きビューポートで 1 回だけ実行されます。コンテキストメニューを開く操作は、上記の `right_click` ステップで記述します。

保存される PNG は元のピクセルをそのまま保持し、セレクターに一致する領域がある場合は `*.png.mask.json` が PNG の隣に並びます。差分を比較するときは両方を一緒にコピーしてください。

設定の検証には `loupe validate --config loupe.yaml` を実行します。MCP から実行するときは `loupe_check` に `{"config":"loupe.yaml"}` を渡します。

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

## 自動検知する項目

- 未捕捉の JavaScript 例外・コンソールエラー
- HTTP 4xx / 5xx ネットワークエラー（レスポンス本文スニペット＋1500ms 以上の遅延 API も `network_issues` に記録）
- HTTPS の SSL/TLS 証明書有効期限（`--tls-warn-days`、既定 14 日以下で WARN・期限切れで FAIL）
- ページ TTFB / Load 時間（`--max-ttfb-ms` 超過で WARN）
- 横スクロールはみ出し（`scrollWidth > clientWidth`）
- 画像の読み込み失敗（`naturalWidth === 0`）
- ダークモードでの白抜け・コントラスト異常
- 画面外に切れたボタン・操作要素
- ローディング表示の残留・未翻訳キー（`asaka.*`, `filament.*`, `validation.*`, `auth.*` 等）
- Light / Dark / Mobile / RTL の並列チェック

## 画像・動画付き完全ガイド

実測ベンチマーク・実キャプチャ画像・1080p 解説動画つきの完全ガイドは [https://warpui.com/loupe](https://warpui.com/loupe) をご覧ください。
