# Loupe Next.js Adapter (`loupe-next`)

Zero-config `/_loupe/manifest.json` adapter for **Next.js** (App Router & Pages Router).

## Install

```bash
npm install -D loupe-next
```

## Setup (2 lines — App Router)

Create `app/_loupe/manifest.json/route.ts`:

```ts
import { createLoupeManifestHandler } from 'loupe-next';

export const GET = createLoupeManifestHandler();
```

Automatically returns `404` when `NODE_ENV === 'production'`. Scans `app/` (and `pages/`), ignores route groups `(group)` and dynamic `[param]` segments, and hashes page files for `loupe check --affected`.

```bash
loupe check --url http://localhost:3000 --all --dark --mobile
loupe check --url http://localhost:3000 --all --affected
```
