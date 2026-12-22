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

test('原生支持 WebSocket（Bun/Node 统一 { fetch, websocket } 协议与房间广播）', async (t) => {
  await runCase(
    t,
    'ws-app.mjs',
    `export default {
      fetch(req, server) {
        const u = new URL(req.url);
        if (u.pathname === '/ws') {
          const room = u.searchParams.get('room') || 'lobby';
          if (server.upgrade(req, { data: { room } })) return;
          return new Response('Upgrade failed', { status: 400 });
        }
        if (u.pathname === '/ws-denied') {
          return new Response('forbidden', { status: 403 });
        }
        return Response.json({ ok: true });
      },
      websocket: {
        open(ws) {
          ws.subscribe(ws.data.room);
          ws.send(JSON.stringify({ type: 'joined', room: ws.data.room }));
        },
        message(ws, msg) {
          ws.send(JSON.stringify({ type: 'echo', room: ws.data.room, msg }));
        },
      },
    };`,
    async (baseURL, kind) => {
      assert.equal(kind, 'fetch');
      const wsURL = baseURL.replace('http://', 'ws://') + '/ws?room=tank-1';
      const received = [];
      await new Promise((resolve, reject) => {
        const client = new WebSocket(wsURL);
        const timer = setTimeout(() => reject(new Error('WebSocket 超时')), 5000);
        client.addEventListener('message', (ev) => {
          const parsed = JSON.parse(String(ev.data));
          received.push(parsed);
          if (parsed.type === 'joined') {
            client.send('fire!');
          } else if (parsed.type === 'echo') {
            clearTimeout(timer);
            client.close();
            resolve();
          }
        });
        client.addEventListener('error', (err) => {
          clearTimeout(timer);
          reject(err);
        });
      });
      assert.deepEqual(received, [
        { type: 'joined', room: 'tank-1' },
        { type: 'echo', room: 'tank-1', msg: 'fire!' },
      ]);
    }
  );
});

test('支持在 fetch(req, env, ctx) 中通过 ctx.upgrade(req, { data }) 鉴权升级并优雅关闭 WebSocket', async (t) => {
  await runCase(
    t,
    'ws-ctx.mjs',
    `export default {
      fetch(req, env, ctx) {
        const u = new URL(req.url);
        if (u.pathname === '/ws') {
          const token = u.searchParams.get('token');
          if (token !== 'secret-123') {
            return new Response('unauthorized', { status: 401 });
          }
          if (ctx.upgrade(req, { data: { playerId: 'p-42' } })) return;
          return new Response('Upgrade failed', { status: 400 });
        }
        return Response.json({ hasCtxUpgrade: typeof ctx.upgrade === 'function', hasEnv: Boolean(env) });
      },
      websocket: {
        open(ws) {
          ws.send(JSON.stringify({ type: 'auth_ok', playerId: ws.data.playerId }));
        },
        message(ws, msg) {
          ws.send(JSON.stringify({ type: 'pong', msg, playerId: ws.data.playerId }));
        },
      },
    };`,
    async (baseURL, kind) => {
      assert.equal(kind, 'fetch');
      const httpRes = await fetch(`${baseURL}/check`);
      assert.deepEqual(await httpRes.json(), { hasCtxUpgrade: true, hasEnv: true });

      const wsURL = baseURL.replace('http://', 'ws://') + '/ws?token=secret-123';
      const closeInfo = await new Promise((resolve, reject) => {
        const client = new WebSocket(wsURL);
        const timer = setTimeout(() => reject(new Error('ctx.upgrade WebSocket 超时')), 5000);
        client.addEventListener('message', (ev) => {
          const parsed = JSON.parse(String(ev.data));
          if (parsed.type === 'auth_ok') {
            assert.equal(parsed.playerId, 'p-42');
            client.close(1000, 'bye');
          }
        });
        client.addEventListener('close', (ev) => {
          clearTimeout(timer);
          resolve({ code: ev.code, reason: ev.reason, wasClean: ev.wasClean });
        });
        client.addEventListener('error', (err) => {
          clearTimeout(timer);
          reject(err);
        });
      });
      assert.equal(closeInfo.code, 1000);
      assert.equal(closeInfo.reason, 'bye');
      assert.equal(closeInfo.wasClean, true);
    }
  );
});
