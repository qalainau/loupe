import { createHash } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';

const VUE_EXT_RE = /\.(vue|tsx|ts|jsx|js)$/;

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

function scanNuxtPages(pagesDir, prefix = '') {
  const routes = [];
  if (!fs.existsSync(pagesDir)) return routes;
  for (const entry of fs.readdirSync(pagesDir, { withFileTypes: true })) {
    if (entry.name.startsWith('.') || entry.name.startsWith('[')) continue;
    const full = path.join(pagesDir, entry.name);
    if (entry.isDirectory()) {
      routes.push(...scanNuxtPages(full, prefix + '/' + entry.name));
    } else if (VUE_EXT_RE.test(entry.name)) {
      const stem = entry.name.replace(VUE_EXT_RE, '');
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
 * Build a Loupe v1 manifest JSON object from Nuxt 3/4 `pages/` (or `app/pages/`).
 */
export function buildNuxtManifest(options = {}) {
  const rootDir = options.rootDir || process.cwd();
  const candidates = [path.join(rootDir, 'app', 'pages'), path.join(rootDir, 'pages')];
  const seen = new Set();
  const routes = [];

  for (const dir of candidates) {
    for (const r of scanNuxtPages(dir)) {
      if (seen.has(r.path)) continue;
      seen.add(r.path);
      routes.push(r);
    }
  }
  if (Array.isArray(options.extraRoutes)) {
    for (const r of options.extraRoutes) {
      if (!seen.has(r.path)) {
        seen.add(r.path);
        routes.push(r);
      }
    }
  }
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

  return {
    version: '1',
    framework: 'nuxt',
    prefix: '/',
    routes,
    ...(options.personas ? { personas: options.personas } : {}),
  };
}

/**
 * Nitro route handler for `server/routes/_loupe/manifest.json.get.ts`.
 */
export function createLoupeNuxtHandler(options = {}) {
  return (event) => {
    const enabled = typeof options.enabled === 'boolean'
      ? options.enabled
      : process.env.NODE_ENV !== 'production';
    if (!enabled) {
      if (event?.node?.res) {
        event.node.res.statusCode = 404;
      }
      return { error: 'Not Found' };
    }
    return buildNuxtManifest(options);
  };
}
