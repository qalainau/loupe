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
- **自動発見**：`$panel->getResources()` と `$panel->getPages()` から一覧・作成・先頭レコードの詳細/編集ルートを自動列挙
- **変更画面だけの `--affected` 実行**：各 Resource クラスと Pages クラスのファイルハッシュ＋ビルド済みアセットハッシュを自動計算
- **モーダル内の検査（looks `modals`）**：入れてある Filament に `mountedFromUrl` の守り（`vendor/filament/actions/src/Concerns/InteractsWithActions.php`）があるときだけ、`modals`（`param: action`・`table_param: tableAction`・`scope: .fi-modal-window`・`discover: filament`・`none_state`）を出します。守りが無い Filament では、モーダルの無いアクションを URL から開くと実行されてデータが変わるので、`modals` は出しません。モーダルの無いアクション（書き出し・保存など）は FAIL にならず「モーダル無し」として数えます。
- **マルチロール対応**：`LoupePlugin::make()->personas([...])` で複数権限のヘッダ/Cookie を定義可能
