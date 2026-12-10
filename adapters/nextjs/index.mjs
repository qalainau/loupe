import { createHash } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';

const PAGE_RE = /^page\.(tsx|ts|jsx|js|mdx)$/;
const PAGES_EXT_RE = /\.(tsx|ts|jsx|js|mdx)$/;

function hashFile(filePath) {
  try {
    return createHash('sha256').update(fs.readFileSync(filePath)).digest('hex').slice(0, 16);
  } catch {
    return '';
  }
}

function pathToName(routePath) {
  const trimmed = routePath.replace(/^\/+|\/+$/g, '');
  if (!trimmed) return 'home';
  return trimmed.replace(/[^a-zA-Z0-9_-]+/g, '-').replace(/^-+|-+$/g, '') || 'page';
}

function scanAppRouter(appDir, prefix = '') {
  const routes = [];
  if (!fs.existsSync(appDir)) return routes;
  for (const entry of fs.readdirSync(appDir, { withFileTypes: true })) {
    if (entry.name.startsWith('_') || entry.name.startsWith('.')) continue;
    const full = path.join(appDir, entry.name);
    if (entry.isDirectory()) {
      // Route groups like (marketing) do not add a URL segment; dynamic [id] segments are skipped.
      if (entry.name.startsWith('[')) continue;
      if (entry.name.startsWith('@')) continue; // parallel slot
      const seg = entry.name.startsWith('(') && entry.name.endsWith(')') ? '' : '/' + entry.name;
      routes.push(...scanAppRouter(full, prefix + seg));
    } else if (PAGE_RE.test(entry.name)) {
      const routePath = prefix || '/';
      routes.push({
        name: pathToName(routePath),
        path: routePath,
        kind: routePath === '/' ? 'dashboard' : 'page',
        hash: hashFile(full),
      });
    }
  }
  return routes;
}

function scanPagesRouter(pagesDir, prefix = '') {
  const routes = [];
  if (!fs.existsSync(pagesDir)) return routes;
  for (const entry of fs.readdirSync(pagesDir, { withFileTypes: true })) {
    if (entry.name.startsWith('_') || entry.name.startsWith('.') || entry.name === 'api') continue;
    if (entry.name.startsWith('[')) continue;
    const full = path.join(pagesDir, entry.name);
    if (entry.isDirectory()) {
      routes.push(...scanPagesRouter(full, prefix + '/' + entry.name));
    } else if (PAGES_EXT_RE.test(entry.name)) {
      const stem = entry.name.replace(PAGES_EXT_RE, '');
      const routePath = stem === 'index' ? (prefix || '/') : `${prefix}/${stem}`;
      routes.push({
        name: pathToName(routePath),
        path: routePath,
        kind: routePath === '/' ? 'dashboard' : 'page',
        hash: hashFile(full),
      });
    }
  }
  return routes;
}

/**
 * Build a Loupe v1 manifest JSON object by scanning Next.js app/ and pages/ directories.
 */
export function buildNextManifest(options = {}) {
  const rootDir = options.rootDir || process.cwd();
  const appDirs = [path.join(rootDir, 'src', 'app'), path.join(rootDir, 'app')];
  const pagesDirs = [path.join(rootDir, 'src', 'pages'), path.join(rootDir, 'pages')];

  const seen = new Set();
  const routes = [];
  const pushUnique = (list) => {
    for (const r of list) {
      if (seen.has(r.path)) continue;
      seen.add(r.path);
      routes.push(r);
    }
  };

  for (const d of appDirs) pushUnique(scanAppRouter(d));
  for (const d of pagesDirs) pushUnique(scanPagesRouter(d));
  if (Array.isArray(options.extraRoutes)) pushUnique(options.extraRoutes);

  // The rendered page includes client components, imported fields and runtime conditions.
  // Keep documented server constraints separate from observed HTML attributes.
  for (let i = 0; i < routes.length; i++) {
    const route = routes[i];
    const rules = options.formRules?.[route.path] ?? route.form_rules;
    const schema = options.formSchemas?.[route.path] ?? route.form_schema;
    const contract = options.formContracts?.[route.path];
    routes[i] = { ...route, discover_form: route.discover_form ?? true };
    for (const key of ['form', 'field_validation', 'expect_status']) {
      if (contract?.[key] !== undefined) routes[i][key] = contract[key];
    }
    if (schema !== undefined) routes[i].form_schema = schema;
    if (rules) {
      routes[i].form_rules = rules;
    }
    const { form, field_validation: fields, expect_status: status } = routes[i];
    if (rules || schema !== undefined || form || fields || status !== undefined) {
      routes[i].hash = createHash('sha256').update(JSON.stringify([route.hash, rules, schema, form, fields, status])).digest('hex').slice(0, 16);
    }
  }
  routes.sort((a, b) => a.path.localeCompare(b.path));

  const buildIdPath = path.join(rootDir, '.next', 'BUILD_ID');
  return {
    version: '1',
    framework: 'nextjs',
    prefix: '/',
    assets_hash: fs.existsSync(buildIdPath) ? hashFile(buildIdPath) : '',
    routes,
    ...(options.personas ? { personas: options.personas } : {}),
  };
}

/**
 * App Router GET handler for `app/%5Floupe/manifest.json/route.ts`.
 * Returns 404 in production unless `options.enabled === true`.
 */
export function createLoupeManifestHandler(options = {}) {
  return async function GET() {
    const enabled = typeof options.enabled === 'boolean'
      ? options.enabled
      : process.env.NODE_ENV !== 'production';
    if (!enabled) {
      return new Response('Not Found', { status: 404 });
    }
    const manifest = buildNextManifest(options);
    return new Response(JSON.stringify(manifest), {
      status: 200,
      headers: { 'Content-Type': 'application/json; charset=utf-8' },
    });
  };
}
