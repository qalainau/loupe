import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { buildNuxtManifest, createLoupeNuxtHandler } from './index.mjs';

test('buildNuxtManifest scans Nuxt pages/ and tracks per-file hashes', () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'loupe-nuxt-test-'));
  try {
    fs.mkdirSync(path.join(tmp, 'pages', 'orders'), { recursive: true });
    fs.writeFileSync(path.join(tmp, 'pages', 'index.vue'), '<template><h1>Home</h1></template>');
    fs.writeFileSync(path.join(tmp, 'pages', 'orders', 'index.vue'), '<template><h1>Orders</h1></template>');
    fs.writeFileSync(path.join(tmp, 'pages', 'orders', '[id].vue'), '<template><h1>Order</h1></template>');

    const m1 = buildNuxtManifest({ rootDir: tmp });
    assert.equal(m1.version, '1');
    assert.equal(m1.framework, 'nuxt');
    assert.deepEqual(m1.routes.map((r) => r.path), ['/', '/orders']);
    assert.equal(m1.routes[1].hash.length, 16);

    fs.writeFileSync(path.join(tmp, 'pages', 'orders', 'index.vue'), '<template><h1>Orders v2</h1></template>');
    const m2 = buildNuxtManifest({ rootDir: tmp });
    assert.equal(m2.routes[0].hash, m1.routes[0].hash);
    assert.notEqual(m2.routes[1].hash, m1.routes[1].hash);
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});

test('createLoupeNuxtHandler returns manifest in dev and 404 in production', () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'loupe-nuxt-prod-'));
  const prevEnv = process.env.NODE_ENV;
  try {
    fs.mkdirSync(path.join(tmp, 'pages'), { recursive: true });
    fs.writeFileSync(path.join(tmp, 'pages', 'index.vue'), '<template>Home</template>');

    process.env.NODE_ENV = 'development';
    const handler = createLoupeNuxtHandler({ rootDir: tmp });
    const devRes = handler({});
    assert.equal(devRes.framework, 'nuxt');
    assert.equal(devRes.routes.length, 1);

    process.env.NODE_ENV = 'production';
    const fakeEvent = { node: { res: { statusCode: 200 } } };
    const prodRes = handler(fakeEvent);
    assert.equal(fakeEvent.node.res.statusCode, 404);
    assert.equal(prodRes.error, 'Not Found');
  } finally {
    process.env.NODE_ENV = prevEnv;
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});

test('offers rendered discovery and invalidates the form hash when its schema changes', () => {
  const rootDir = fs.mkdtempSync(path.join(os.tmpdir(), 'loupe-form-'));
  try {
    const file = path.join(rootDir, 'pages/index.vue');
    fs.mkdirSync(path.dirname(file), { recursive: true });
    fs.writeFileSync(file, '<form></form>');
    const build = (maxLength) => buildNuxtManifest({ rootDir, formSchemas: { '/': { type: 'object', properties: { code: { type: 'string', maxLength } } } } }).routes[0];
    assert.equal(build(5).discover_form, true);
    assert.equal(build(5).form_schema.properties.code.maxLength, 5);
    assert.notEqual(build(5).hash, build(6).hash);
  } finally {
    fs.rmSync(rootDir, { recursive: true, force: true });
  }
});

test('honors explicit route discovery options', () => {
  const manifest = buildNuxtManifest({ extraRoutes: [{ name: 'excluded', path: '/excluded', discover_form: false }] });
  assert.equal(manifest.routes.find(route => route.name === 'excluded').discover_form, false);
});

test('hashes declared form interactions and permission expectations', () => {
  const build = (op) => buildNuxtManifest({
    extraRoutes: [{ name: 'order', path: '/order' }],
    formContracts: { '/order': { field_validation: [{ field: 'note', visible_when: { field: 'plan', op, value: 'paid' } }], expect_status: 200 } },
  }).routes.find(route => route.name === 'order');
  assert.equal(build('==').expect_status, 200);
  assert.equal(build('==').field_validation[0].visible_when.field, 'plan');
  assert.notEqual(build('==').hash, build('!=').hash);
});
