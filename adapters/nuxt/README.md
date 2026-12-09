# Loupe Nuxt Adapter (`loupe-nuxt`)

Zero-config `/_loupe/manifest.json` adapter for **Nuxt 3 / 4** (Nitro server route).

## Install

```bash
npm install -D loupe-nuxt
```

## Setup (2 lines)

Create `server/routes/_loupe/manifest.json.get.ts`:

```ts
import { createLoupeNuxtHandler } from 'loupe-nuxt';

export default defineEventHandler(createLoupeNuxtHandler());
```

Automatically returns `404` when `NODE_ENV === 'production'`. Scans `pages/` and `app/pages/` and computes per-file hashes for `loupe check --affected`.

```bash
loupe check --url http://localhost:3000 --all --dark --mobile
```

## Form scenarios

For Nuxt routes, `loupe generate --url http://localhost:8000 --route NAME` reads the manifest and visits the rendered form, supporting framework-rendered pages with zero schema configuration. When you want tighter input selection, map a route path to a JSON Schema object in `formSchemas[path]` or to field rule strings in `formRules[path]`. Declared rules help choose test inputs while UI validity checks exercise rendered form constraints, and `--context` reports discovery details alongside any skip notes.
