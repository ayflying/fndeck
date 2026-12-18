import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { resolveUserHandler, createRuntimeServer } from './bootstrap.mjs';

async function runCase(t, filename, code, requestFn) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'fndeck-node-test-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  fs.writeFileSync(path.join(dir, filename), code, 'utf8');

  const resolved = await resolveUserHandler(dir, filename);
  const server = createRuntimeServer(resolved);
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => server.close());

  const { port } = server.address();
  const baseURL = `http://127.0.0.1:${port}`;
  await requestFn(baseURL, resolved.kind);
}

test('兼容 Cloudflare Workers / Web Fetch 标准：export default { fetch(req, env, ctx) }', async (t) => {
  await runCase(
    t,
    'worker.mjs',
    `export default {
      async fetch(request, env) {
        const u = new URL(request.url);
        return Response.json({ style: 'cloudflare-worker', path: u.pathname, hasEnv: Boolean(env) });
      }
    };`,
    async (baseURL, kind) => {
      assert.equal(kind, 'fetch');
      const res = await fetch(`${baseURL}/hello`);
      assert.equal(res.status, 200);
      const data = await res.json();
      assert.deepEqual(data, { style: 'cloudflare-worker', path: '/hello', hasEnv: true });
    }
  );
});

test('兼容 Vercel Functions / Express 风格：export default (req, res)', async (t) => {
  await runCase(
    t,
    'vercel.mjs',
    `export default async function handler(req, res) {
      res.status(201).json({ style: 'vercel', q: req.query.name, body: req.body });
    }`,
    async (baseURL, kind) => {
      assert.equal(kind, 'http');
      const res = await fetch(`${baseURL}/api?name=fndeck`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ score: 100 }),
      });
      assert.equal(res.status, 201);
      const data = await res.json();
      assert.deepEqual(data, { style: 'vercel', q: 'fndeck', body: { score: 100 } });
    }
  );
});

test('兼容 AWS Lambda / 阿里云 FC 标准：export const handler = async (event, context)', async (t) => {
  await runCase(
    t,
    'lambda.mjs',
    `export const handler = async (event, context) => ({
      statusCode: 200,
      headers: { 'X-Adapter': 'aws-lambda' },
      body: JSON.stringify({ method: event.httpMethod, path: event.path, q: event.queryStringParameters.id, reqId: Boolean(context.requestId) }),
    });`,
    async (baseURL, kind) => {
      assert.equal(kind, 'event');
      const res = await fetch(`${baseURL}/items?id=42`);
      assert.equal(res.status, 200);
      assert.equal(res.headers.get('x-adapter'), 'aws-lambda');
      const data = await res.json();
      assert.deepEqual(data, { method: 'GET', path: '/items', q: '42', reqId: true });
    }
  );
});

test('兼容腾讯云 SCF / 微信云开发标准：export const main_handler = async (event, context)', async (t) => {
  await runCase(
    t,
    'scf.mjs',
    `export const main_handler = async (event) => ({
      style: 'tencent-scf',
      path: event.path,
    });`,
    async (baseURL, kind) => {
      assert.equal(kind, 'event');
      const res = await fetch(`${baseURL}/scf-ping`);
      assert.equal(res.status, 200);
      const data = await res.json();
      assert.deepEqual(data, { style: 'tencent-scf', path: '/scf-ping' });
    }
  );
});
