# Loupe Filament PHP v5 Adapter (`qalainau/loupe-filament`)

Filament PHP **v5** パネルに **1 行追加するだけ** で、Asaka と同等の Loupe 自動連携（`/_loupe/manifest.json` 出力・全 Resource / Page 自動発見・変更画面だけの `--affected` 差分実行・Pest / PHPUnit 1 行ヘルパー）を有効にする公式アダプタです。

## インストール

```bash
composer require --dev qalainau/loupe-filament:^0.3
```

## 導入（1 行）

`app/Providers/Filament/AdminPanelProvider.php` に `LoupePlugin::make()` を追加します（本番環境では自動で 404 無効化されます）。

```php
use Loupe\Filament\LoupePlugin;

public function panel(Panel $panel): Panel
{
    return $panel
        ->id('admin')
        ->path('admin')
        ->plugin(LoupePlugin::make());
}
```

## 実行

```bash
# 全 Resource / Page を自動発見して Light / Dark / Mobile 並列チェック
loupe check --url http://127.0.0.1:8000/admin --all --dark --mobile

# 前回から PHP コードが変わった Resource だけ差分チェック
loupe check --url http://127.0.0.1:8000/admin --all --affected
```

```bash
loupe generate --url http://127.0.0.1:8000/admin --route products-create --out products.yaml
loupe validate --config products.yaml
loupe check --config products.yaml
```

## Pest / PHPUnit テストから 1 行で呼ぶ

```php
use Loupe\Filament\Testing\Loupe;

it('passes Loupe visual audit across all admin screens', function () {
    Loupe::check(
        url: 'http://127.0.0.1:8000/admin',
        dark: true,
        mobile: true,
        affected: true,
        email: 'admin@example.com',
        password: 'password',
    );
});
```

## 主な機能
- **本番安全**：デフォルトで `local` / `testing` 環境のみ有効（`APP_ENV=production` では自動で 404）
- **自動発見**：`$panel->getPages()` のページと、`$panel->getResources()` の各 Resource が `getPages()` に登録したすべてのページ（一覧・作成・詳細・編集に加え、`/products/actions` のような独自ページ）を列挙します。`{record}` を含むページは先頭レコードで解決します（`sampleFirstRecord(false)` では解決しません）。同じパスのページは 1 回だけ載せます。
- **解決できないページは `skipped_routes` へ**：`{instance}` のようなサンプル値のないルートパラメータを持つページは、`{…}` のままのパスを出さず、マニフェストの `skipped_routes: [{path, reason}]` に理由付きで載せます。Loupe はこれらにアクセスせず、レポートに載せます。
- **テナント付きパネル**：`$panel->hasTenancy()` のパネルでは、マニフェストのリクエストがログイン済みで、そのユーザーにテナントがあるとき、ユーザーの既定テナント（なければ `getTenants()` の先頭）のルートキー（`tenantSlugAttribute` と `tenantRoutePrefix` を反映）を、パネルのパスとページの間に入れます。ゲストのリクエストやテナントがないユーザーでは、誤ったパスを出す代わりに、すべてのページを理由付きで `skipped_routes` に載せます。設定の `headers` / `cookies`（または `--cookie`）でログインした状態でマニフェストを取得してください。
- **変更画面だけの `--affected` 実行**：各 Resource クラスと Pages クラスのファイルハッシュ＋ビルド済みアセットハッシュを自動計算
- **モーダル内の検査（looks `modals`）**：入れてある Filament に `mountedFromUrl` の守り（`vendor/filament/actions/src/Concerns/InteractsWithActions.php`）があるときだけ、`modals`（`param: action`・`table_param: tableAction`・`scope: .fi-modal-window`・`discover: filament`・`none_state`・`watch`）を出します。`watch` は Livewire のコミットを見て、URL から開いたアクションがモーダル無しで閉じた状態を記録します（同時に出るほかの Livewire リクエストの応答が古い状態で上書きしても、`none_state` が読めます）。守りが無い Filament では、モーダルの無いアクションを URL から開くと実行されてデータが変わるので、`modals` は出しません。モーダルの無いアクション（書き出し・保存など）は FAIL にならず「モーダル無し」として数えます。
- **色のパレット（looks `contrast.recolor`）**：入れてある Filament の `Filament\Support\Colors\Color::Amber` と `Color::Yellow` から、各シェード（50〜950）を `--primary-<shade>` にしたパレット `amber`・`yellow` を `looks.contrast.recolor`（配列）に出します。Loupe は desktop で 1 つずつ追加で色のコントラストを測ります（`desktop-amber`・`desktop-yellow`）。薄い主色の地に主色の字のチップは Amber（2.74）、primary-600 の地に白い字は Yellow（2.94。Amber は 3.2）でいちばん薄くなるためです。クラスや定数が無い Filament では何も出しません。`looks` ステップ（`{action: looks, name: …}`）も同じパレットを使います。
- **ビューポートとロケール（looks）**：`looks.viewports` に light（1440x900）・dark・mobile（390x844）・desktop（1280x800）・a11y（`prefers-reduced-motion: reduce`）を出し、`locale_viewport` は `mobile` です（`loupe.yaml` に `viewports:` が無いときだけ使われ、RTL は `rtl_supported` のとき Loupe が足します）。desktop 1280 は色のコントラスト（recolor）と `desktop_locales` が走る幅、a11y はモーションの検査を動きを減らした状態で走らせます。`LoupePlugin::make()->localeParam('lang')` でロケールを切り替えるクエリ名を指定すると `looks.locale_param` に出ます（指定が無ければ `language-switch` プラグインがあるときだけ `lang`）。`->locales([...])` を呼ばなかったときは、ロケールのクエリ名が分かる場合に限り、アプリのロケール（`config('app.locale')`）と `lang_path()` のロケール名のディレクトリ・`<code>.json`（`vendor` を除く）からマニフェストの `locales` を作ります。明示した `locales()` が優先です。`looks.desktop_locales` は `de`・`fr` のうち有効なロケールに含まれるものです（無ければ出しません）。
- **マルチロール対応**：`LoupePlugin::make()->personas([...])` で複数権限のヘッダ/Cookie を定義可能
