import assert from 'node:assert/strict';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { buildNextManifest, createLoupeManifestHandler } from './index.mjs';

test('buildNextManifest scans App Router + Pages Router and hashes files', () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'loupe-next-test-'));
  try {
    fs.mkdirSync(path.join(tmp, 'app', '(marketing)', 'pricing'), { recursive: true });
    fs.mkdirSync(path.join(tmp, 'app', 'posts', '[id]'), { recursive: true });
    fs.mkdirSync(path.join(tmp, 'app', '@modal'), { recursive: true });
    fs.writeFileSync(path.join(tmp, 'app', 'page.tsx'), 'export default () => "Home";');
    fs.writeFileSync(path.join(tmp, 'app', '(marketing)', 'pricing', 'page.tsx'), 'export default () => "Pricing";');
    fs.writeFileSync(path.join(tmp, 'app', 'posts', '[id]', 'page.tsx'), 'export default () => "Post";');
    fs.writeFileSync(path.join(tmp, 'app', '@modal', 'page.tsx'), 'export default () => "Modal";');

    const m1 = buildNextManifest({ rootDir: tmp });
    assert.equal(m1.version, '1');
    assert.equal(m1.framework, 'nextjs');
    assert.deepEqual(m1.routes.map((r) => r.path), ['/', '/pricing']);
    assert.equal(m1.routes[0].hash.length, 16);

    // Editing a page file must change its route hash (for --affected).
    fs.writeFileSync(path.join(tmp, 'app', '(marketing)', 'pricing', 'page.tsx'), 'export default () => "Pricing v2";');
    const m2 = buildNextManifest({ rootDir: tmp });
    assert.equal(m2.routes[0].hash, m1.routes[0].hash);
    assert.notEqual(m2.routes[1].hash, m1.routes[1].hash);
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});

test('createLoupeManifestHandler serves 200 JSON in dev and 404 in production', async () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'loupe-next-http-'));
  const prevEnv = process.env.NODE_ENV;
  try {
    fs.mkdirSync(path.join(tmp, 'app', 'about'), { recursive: true });
    fs.writeFileSync(path.join(tmp, 'app', 'page.tsx'), 'export default () => "Home";');
    fs.writeFileSync(path.join(tmp, 'app', 'about', 'page.tsx'), 'export default () => "About";');

    process.env.NODE_ENV = 'development';
    const handler = createLoupeManifestHandler({ rootDir: tmp });
    const res = await handler();
    assert.equal(res.status, 200);
    const body = await res.json();
    assert.equal(body.framework, 'nextjs');
    assert.deepEqual(body.routes.map((r) => r.path), ['/', '/about']);

    // Verify HTTP serving works cleanly.
    const srv = http.createServer(async (req, r) => {
      if (req.url === '/_loupe/manifest.json') {
        const out = await handler();
        r.writeHead(out.status, { 'Content-Type': 'application/json' });
        r.end(await out.text());
        return;
      }
      r.writeHead(200, { 'Content-Type': 'text/html' });
      r.end(`<html><body><h1>${req.url}</h1><p>Next.js route content</p></body></html>`);
    });
    await new Promise((resolve) => srv.listen(0, '127.0.0.1', resolve));
    const { port } = srv.address();
    const fetched = await fetch(`http://127.0.0.1:${port}/_loupe/manifest.json`).then((x) => x.json());
    assert.equal(fetched.routes.length, 2);
    srv.close();

    process.env.NODE_ENV = 'production';
    const prodRes = await handler();
    assert.equal(prodRes.status, 404);
  } finally {
    process.env.NODE_ENV = prevEnv;
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});

test('offers rendered discovery and invalidates the form hash when its schema changes', () => {
  const rootDir = fs.mkdtempSync(path.join(os.tmpdir(), 'loupe-form-'));
  try {
    const file = path.join(rootDir, 'app/page.tsx');
    fs.mkdirSync(path.dirname(file), { recursive: true });
    fs.writeFileSync(file, '<form></form>');
    const build = (maxLength) => buildNextManifest({ rootDir, formSchemas: { '/': { type: 'object', properties: { code: { type: 'string', maxLength } } } } }).routes[0];
    assert.equal(build(5).discover_form, true);
    assert.equal(build(5).form_schema.properties.code.maxLength, 5);
    assert.notEqual(build(5).hash, build(6).hash);
  } finally {
    fs.rmSync(rootDir, { recursive: true, force: true });
  }
});

test('honors explicit route discovery options', () => {
  const manifest = buildNextManifest({ extraRoutes: [{ name: 'excluded', path: '/excluded', discover_form: false }] });
  assert.equal(manifest.routes.find(route => route.name === 'excluded').discover_form, false);
});

test('hashes declared form interactions and permission expectations', () => {
  const build = (op) => buildNextManifest({
    extraRoutes: [{ name: 'order', path: '/order' }],
    formContracts: { '/order': { field_validation: [{ field: 'note', visible_when: { field: 'plan', op, value: 'paid' } }], expect_status: 200 } },
  }).routes.find(route => route.name === 'order');
  assert.equal(build('==').expect_status, 200);
  assert.equal(build('==').field_validation[0].visible_when.field, 'plan');
  assert.notEqual(build('==').hash, build('!=').hash);
});
