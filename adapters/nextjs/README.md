# Loupe Next.js Adapter (`loupe-next`)

Zero-config `/_loupe/manifest.json` adapter for **Next.js** (App Router & Pages Router).

## Install

```bash
npm install -D loupe-next
```

## Setup (2 lines — App Router)

Create `app/%5Floupe/manifest.json/route.ts`:

```ts
import { createLoupeManifestHandler } from 'loupe-next';

export const GET = createLoupeManifestHandler();
```

Automatically returns `404` when `NODE_ENV === 'production'`. Scans `app/` (and `pages/`), ignores route groups `(group)` and dynamic `[param]` segments, and hashes page files for `loupe check --affected`.

```bash
loupe check --url http://localhost:3000 --all --dark --mobile
loupe check --url http://localhost:3000 --all --affected
```

## Form scenarios

For Next.js routes, `loupe generate --url http://localhost:8000 --route NAME` reads the manifest and visits the rendered form, working out of the box even with zero schema on framework-rendered pages. To guide input generation more closely, set `formSchemas[path]` to a JSON Schema object or `formRules[path]` to field rule strings for the route. Configured rules help choose test inputs while UI validity checks exercise the constraints rendered in the browser, and `--context` displays discovery details and skip notes.
