# Loupe Laravel PHP Adapter (`qalainau/loupe-laravel`)

Zero-config `/_loupe/manifest.json` adapter for **Laravel PHP** (Inertia, Livewire, Blade).

- Auto-discovered via `LoupeServiceProvider`
- Automatically enabled only in `local` and `testing` environments (404 in production)
- Discovers GET routes automatically and hashes controller files + `public/build/manifest.json` for `loupe check --affected`

## Install

```bash
composer require --dev qalainau/loupe-laravel
```

## Usage

```bash
loupe check --url http://127.0.0.1:8000 --all --dark --mobile
loupe check --url http://127.0.0.1:8000 --all --affected
```

## Form scenarios

For Laravel routes, `loupe generate --url http://localhost:8000 --route NAME` reads the manifest and visits the rendered form, statically recognizing literal `FormRequest::rules` arrays on conventional `store` and `update` methods behind resource `create` and `edit` actions. Extracted server rules help choose test inputs while UI validity checks exercise rendered constraints in the browser; dynamic rules cannot be inferred statically and require runtime tests. Pass `--context` to inspect discovery details and rendered controls.
