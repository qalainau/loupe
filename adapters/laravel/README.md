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
