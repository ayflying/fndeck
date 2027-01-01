// fndeck Node / Bun 通用热加载运行时启动入口
// 拒绝私有函数签名，原生自动识别并兼容以下主流云函数与 WebSocket 标准（ESM 与 CommonJS 均支持）：
//   1. Bun / Web Fetch + WebSocket 标准：export default { fetch(request, serverOrEnv, ctx), websocket?: { open, message, close, drain } }
//   2. Cloudflare Workers / Vercel Edge / Web Fetch 标准：export default { fetch(request, env, ctx) }
//   3. Vercel Functions / Express 风格：export default (req, res) => ...（可选导出 upgrade(req, socket, head)）
//   4. AWS Lambda / 阿里云 FC / 腾讯云 SCF 标准：export const handler / main_handler / main = async (event, context) => ...
import http from 'node:http';
import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';
import moduleApi from 'node:module';
import { Readable } from 'node:stream';
import { execFileSync } from 'node:child_process';
import { pathToFileURL } from 'node:url';

const PORT = Number(process.env.PORT || 8080);
const ENTRY = process.env.FNDECK_ENTRY_POINT || 'index.js';
const IS_BUN = typeof globalThis.Bun !== 'undefined';
const RUNTIME_TAG = IS_BUN ? 'fndeck-bun' : 'fndeck-node';

// Node.js 原生 ESM 解析器默认忽略 NODE_PATH；在支持 module.registerHooks 的 Node 22.15+ 环境中注册兜底解析钩子，
// 确保即使在未叠加挂载 /app/code/node_modules 的场景（如 Knative/独立运行时）下，用户 ESM import 也能命中 /app/deps/node_modules。
if (!IS_BUN && typeof moduleApi.registerHooks === 'function') {
  const depsBase = '/app/deps/node_modules';
  const depsReq = moduleApi.createRequire(path.join(depsBase, '__fndeck_resolve__.cjs'));
  moduleApi.registerHooks({
    resolve(specifier, context, nextResolve) {
      try {
        return nextResolve(specifier, context);
      } catch (err) {
        if (
          err?.code === 'ERR_MODULE_NOT_FOUND' &&
          !specifier.startsWith('.') &&
          !specifier.startsWith('/') &&
          !specifier.startsWith('node:') &&
          !specifier.startsWith('file:') &&
          fs.existsSync(depsBase)
        ) {
          try {
            const resolvedPath = depsReq.resolve(specifier);
            return { url: pathToFileURL(resolvedPath).href, shortCircuit: true };
          } catch {
            // 兜底失败时继续抛出原始模块缺失错误
          }
        }
        throw err;
      }
    },
  });
}

export async function prepareCodeDir() {
  const customDir = process.env.FNDECK_CODE_DIR;
  if (customDir && fs.existsSync(customDir)) {
    return customDir;
  }
  const mountedDir = '/app/code';
  if (fs.existsSync(mountedDir) && fs.readdirSync(mountedDir).length > 0) {
    return mountedDir;
  }
  const url = process.env.FNDECK_ARTIFACT_URL;
  if (!url) {
    throw new Error('未检测到挂载代码目录且未配置 FNDECK_ARTIFACT_URL');
  }
  const targetDir = '/tmp/fndeck-code';
  const tarPath = '/tmp/fndeck-bundle.tar.gz';
  fs.mkdirSync(targetDir, { recursive: true });

  const resp = await fetch(url);
  if (!resp.ok) {
    throw new Error(`拉取代码包失败: HTTP ${resp.status}`);
  }
  const buf = Buffer.from(await resp.arrayBuffer());
  const expectedSha = (process.env.FNDECK_ARTIFACT_SHA256 || '').trim().toLowerCase();
  if (expectedSha) {
    const actualSha = crypto.createHash('sha256').update(buf).digest('hex');
    if (actualSha !== expectedSha) {
      throw new Error('代码包 SHA-256 校验失败');
    }
  }
  fs.writeFileSync(tarPath, buf);
  execFileSync('tar', ['-xzf', tarPath, '-C', targetDir]);
  return targetDir;
}

/**
 * 自动识别用户模块采用的主流云函数与 WebSocket 导出标准。
 */
export async function resolveUserHandler(codeDir, entryFile = ENTRY) {
  const entryPath = path.join(codeDir, entryFile);
  if (!fs.existsSync(entryPath)) {
    throw new Error(`未找到函数入口文件: ${entryPath}`);
  }
  const mod = await import(pathToFileURL(entryPath).href);
  const def = mod.default;

  // 提取可选的 Bun 标准 websocket 处理器对象或底层 Node upgrade 钩子
  const websocket =
    (def && typeof def.websocket === 'object' && def.websocket !== null && def.websocket) ||
    (typeof mod.websocket === 'object' && mod.websocket !== null && mod.websocket) ||
    null;
  const upgrade =
    (def && typeof def.upgrade === 'function' && def.upgrade.bind(def)) ||
    (typeof mod.upgrade === 'function' && mod.upgrade) ||
    null;

  // 1. Bun / Cloudflare Workers / Web Fetch 标准：export default { fetch(request, serverOrEnv, ctx), websocket? }
  if (def && typeof def.fetch === 'function') {
    return { kind: 'fetch', fn: def.fetch.bind(def), websocket, upgrade };
  }
  if (typeof mod.fetch === 'function') {
    return { kind: 'fetch', fn: mod.fetch, websocket, upgrade };
  }

  // 2. AWS Lambda / 阿里云 FC / 腾讯云 SCF / 微信云开发 Event Handler
  const eventFn =
    (typeof mod.handler === 'function' && mod.handler) ||
    (typeof mod.main_handler === 'function' && mod.main_handler) ||
    (typeof mod.main === 'function' && mod.main) ||
    (def && typeof def.handler === 'function' && def.handler) ||
    (def && typeof def.main_handler === 'function' && def.main_handler) ||
    (def && typeof def.main === 'function' && def.main);
  if (eventFn) {
    return { kind: 'event', fn: eventFn, websocket, upgrade };
  }

  // 3. Vercel Functions / Node HTTP (req, res) 风格：export default (req, res) => ...
  if (typeof def === 'function') {
    return { kind: 'http', fn: def, websocket, upgrade };
  }

  throw new Error(
    '未识别到标准云函数导出：请使用 Bun/Cloudflare Workers({ fetch, websocket? })、Vercel/Node(default function(req, res)) 或 AWS Lambda/SCF(handler/main_handler(event, context))'
  );
}

async function readBodyBuffer(req) {
  const chunks = [];
  for await (const chunk of req) chunks.push(chunk);
  return chunks.length > 0 ? Buffer.concat(chunks) : Buffer.alloc(0);
}

function buildEventContext(req, parsedUrl, rawBody) {
  const queryParams = {};
  for (const [k, v] of parsedUrl.searchParams.entries()) {
    queryParams[k] = v;
  }
  const headers = {};
  for (const [k, v] of Object.entries(req.headers)) {
    headers[k] = Array.isArray(v) ? v.join(',') : String(v ?? '');
  }
  const event = {
    version: '2.0',
    httpMethod: req.method,
    path: parsedUrl.pathname,
    rawPath: parsedUrl.pathname,
    rawQueryString: parsedUrl.search ? parsedUrl.search.slice(1) : '',
    headers,
    queryStringParameters: queryParams,
    body: rawBody.length > 0 ? rawBody.toString('utf8') : '',
    isBase64Encoded: false,
    requestContext: {
      http: {
        method: req.method,
        path: parsedUrl.pathname,
      },
    },
  };
  const context = {
    requestId: crypto.randomUUID(),
    functionName: process.env.FNDECK_APP_ID || 'fndeck-fn',
    releaseId: process.env.FNDECK_RELEASE_ID || '',
    env: { ...process.env },
  };
  return { event, context };
}

function enhanceVercelResponse(res) {
  let statusCode = 200;
  res.status = (code) => {
    statusCode = code;
    res.statusCode = code;
    return res;
  };
  res.json = (data) => {
    if (!res.headersSent) {
      res.writeHead(statusCode, { 'Content-Type': 'application/json; charset=utf-8' });
    }
    res.end(JSON.stringify(data));
    return res;
  };
  res.send = (data) => {
    if (typeof data === 'object' && data !== null && !Buffer.isBuffer(data)) {
      return res.json(data);
    }
    if (!res.headersSent) {
      res.writeHead(statusCode, { 'Content-Type': 'text/plain; charset=utf-8' });
    }
    res.end(data ?? '');
    return res;
  };
  return res;
}

/**
 * 构造兼容 Bun.Server 与 Cloudflare Workers env 的双语义代理对象：
 * - 访问 server.upgrade / server.publish / server.requestIP 等方法时透传到底层 Bun.Server；
 * - 访问 env.FNDECK_DATA_URL / env.DATABASE_URL 等环境变量时透传到 process.env。
 */
function createBunServerEnvProxy(bunServer) {
  return new Proxy(bunServer, {
    get(target, prop) {
      if (prop in target) {
        const val = target[prop];
        return typeof val === 'function' ? val.bind(target) : val;
      }
      if (typeof prop === 'string' && prop in process.env) {
        return process.env[prop];
      }
      return undefined;
    },
    has(target, prop) {
      return prop in target || (typeof prop === 'string' && prop in process.env);
    },
    ownKeys(target) {
      return Array.from(new Set([...Reflect.ownKeys(target), ...Object.keys(process.env)]));
    },
    getOwnPropertyDescriptor(target, prop) {
      const desc = Reflect.getOwnPropertyDescriptor(target, prop);
      if (desc) return desc;
      if (typeof prop === 'string' && prop in process.env) {
        return { configurable: true, enumerable: true, value: process.env[prop] };
      }
      return undefined;
    },
  });
}

/**
 * 为 Node.js 的 ws 实例补齐轻量 Bun 风格 pub/sub（subscribe / unsubscribe / publish），
 * 使一套标准 { fetch, websocket } 业务代码在 Bun 与 Node 运行时均可无缝运行。
 */
function createTopicHub() {
  /** @type {Map<string, Set<any>>} */
  const topics = new Map();

  function subscribe(ws, topic) {
    const key = String(topic);
    let set = topics.get(key);
    if (!set) {
      set = new Set();
      topics.set(key, set);
    }
    set.add(ws);
    if (!ws._fndeckTopics) ws._fndeckTopics = new Set();
    ws._fndeckTopics.add(key);
  }

  function unsubscribe(ws, topic) {
    const key = String(topic);
    const set = topics.get(key);
    if (set) {
      set.delete(ws);
      if (set.size === 0) topics.delete(key);
    }
    ws._fndeckTopics?.delete(key);
  }

  function cleanup(ws) {
    if (!ws._fndeckTopics) return;
    for (const key of ws._fndeckTopics) {
      const set = topics.get(key);
      if (set) {
        set.delete(ws);
        if (set.size === 0) topics.delete(key);
      }
    }
    ws._fndeckTopics.clear();
  }

  function publish(topic, data, excludeWs = null) {
    const set = topics.get(String(topic));
    if (!set) return 0;
    let sent = 0;
    for (const peer of set) {
      if (peer === excludeWs) continue;
      if (peer.readyState === 1) {
        peer.send(data);
        sent++;
      }
    }
    return sent;
  }

  function attach(ws) {
    if (typeof ws.subscribe !== 'function') {
      ws.subscribe = (topic) => subscribe(ws, topic);
    }
    if (typeof ws.unsubscribe !== 'function') {
      ws.unsubscribe = (topic) => unsubscribe(ws, topic);
    }
    if (typeof ws.publish !== 'function') {
      ws.publish = (topic, data) => publish(topic, data, ws);
    }
    if (typeof ws.isSubscribed !== 'function') {
      ws.isSubscribed = (topic) => Boolean(ws._fndeckTopics?.has(String(topic)));
    }
  }

  return { attach, cleanup, publish };
}

function writeRawSocketResponse(socket, status, headersObj, bodyBuf) {
  if (socket.destroyed) return;
  const statusText = http.STATUS_CODES[status] || 'Error';
  const lines = [`HTTP/1.1 ${status} ${statusText}`];
  const normalized = { ...(headersObj || {}) };
  if (!Object.keys(normalized).some((k) => k.toLowerCase() === 'content-length')) {
    normalized['Content-Length'] = String(bodyBuf.length);
  }
  normalized['Connection'] = 'close';
  for (const [k, v] of Object.entries(normalized)) {
    if (v !== undefined && v !== null) {
      lines.push(`${k}: ${v}`);
    }
  }
  socket.write(`${lines.join('\r\n')}\r\n\r\n`);
  if (bodyBuf.length > 0) {
    socket.write(bodyBuf);
  }
  socket.end();
}

async function writeFetchResponseToNodeRes(fetchRes, res) {
  const headersObj = {};
  for (const [k, v] of fetchRes.headers.entries()) {
    headersObj[k] = v;
  }
  res.writeHead(fetchRes.status, headersObj);
  if (!fetchRes.body) {
    res.end();
    return;
  }
  const contentType = String(fetchRes.headers.get('content-type') || '').toLowerCase();
  if (contentType.includes('text/event-stream') && typeof Readable.fromWeb === 'function') {
    await new Promise((resolve, reject) => {
      const nodeStream = Readable.fromWeb(fetchRes.body);
      nodeStream.on('error', reject);
      res.on('close', resolve);
      res.on('finish', resolve);
      nodeStream.pipe(res);
    });
    return;
  }
  res.end(Buffer.from(await fetchRes.arrayBuffer()));
}

/**
 * 创建 Node.js HTTP + WebSocket 运行时服务（兼容 Bun 风格 websocket 处理器与底层 upgrade 钩子）。
 */
export function createRuntimeServer(resolved) {
  const topicHub = createTopicHub();
  let wssPromise = null;

  async function getWebSocketServer() {
    if (!wssPromise) {
      wssPromise = import('ws').then((mod) => {
        const WebSocketServer = mod.WebSocketServer || mod.default?.WebSocketServer || mod.Server || mod.default?.Server;
        if (typeof WebSocketServer !== 'function') {
          throw new Error('ws 模块缺少 WebSocketServer 构造函数');
        }
        return new WebSocketServer({ noServer: true });
      });
    }
    return wssPromise;
  }

  const server = http.createServer(async (req, res) => {
    if (req.url === '/__health') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(
        JSON.stringify({
          ok: true,
          adapter: resolved.kind,
          runtime: IS_BUN ? 'bun' : 'node',
          websocket: Boolean(resolved.websocket || resolved.upgrade),
        })
      );
      return;
    }

    try {
      const fullUrl = `http://${req.headers.host || 'localhost'}${req.url || '/'}`;
      const parsedUrl = new URL(fullUrl);
      const rawBody = req.method !== 'GET' && req.method !== 'HEAD' ? await readBodyBuffer(req) : Buffer.alloc(0);

      if (resolved.kind === 'fetch') {
        const fetchReq = new Request(fullUrl, {
          method: req.method,
          headers: req.headers,
          body: rawBody.length > 0 ? rawBody : undefined,
        });
        const bgTasks = [];
        const upgradeFn = () => false;
        const publishFn = (topic, data) => topicHub.publish(topic, data);
        const ctx = {
          waitUntil: (p) => bgTasks.push(Promise.resolve(p)),
          // 同步在 ctx 暴露 upgrade / publish，兼容 fetch(req, env, ctx) 写法（普通 HTTP 下返回 false）
          upgrade: upgradeFn,
          publish: publishFn,
        };
        const envWithHelpers = {
          ...process.env,
          // 普通 HTTP 请求下调用 upgrade 返回 false（WebSocket 握手请求由下方 upgrade 事件承接）
          upgrade: upgradeFn,
          publish: publishFn,
        };
        const fetchRes = await resolved.fn(fetchReq, envWithHelpers, ctx);
        if (fetchRes) {
          await writeFetchResponseToNodeRes(fetchRes, res);
        } else if (!res.headersSent) {
          res.writeHead(204);
          res.end();
        }
        if (bgTasks.length > 0) void Promise.allSettled(bgTasks);
        return;
      }

      if (resolved.kind === 'event') {
        const { event, context } = buildEventContext(req, parsedUrl, rawBody);
        const result = await resolved.fn(event, context);
        if (result && typeof result === 'object' && 'statusCode' in result) {
          const outHeaders = { ...(result.headers || {}) };
          if (!Object.keys(outHeaders).some((k) => k.toLowerCase() === 'content-type')) {
            outHeaders['Content-Type'] = 'application/json; charset=utf-8';
          }
          res.writeHead(Number(result.statusCode) || 200, outHeaders);
          if (result.isBase64Encoded && typeof result.body === 'string') {
            res.end(Buffer.from(result.body, 'base64'));
          } else if (typeof result.body === 'string' || Buffer.isBuffer(result.body)) {
            res.end(result.body);
          } else {
            res.end(JSON.stringify(result.body ?? ''));
          }
          return;
        }
        res.writeHead(200, { 'Content-Type': 'application/json; charset=utf-8' });
        res.end(typeof result === 'string' ? result : JSON.stringify(result ?? null));
        return;
      }

      // Vercel / Express 风格 (req, res)
      req.query = Object.fromEntries(parsedUrl.searchParams.entries());
      const contentType = String(req.headers['content-type'] || '');
      if (rawBody.length > 0) {
        if (contentType.includes('application/json')) {
          try {
            req.body = JSON.parse(rawBody.toString('utf8'));
          } catch {
            req.body = rawBody.toString('utf8');
          }
        } else {
          req.body = rawBody.toString('utf8');
        }
      }
      enhanceVercelResponse(res);
      await resolved.fn(req, res);
    } catch (err) {
      console.error(`[${RUNTIME_TAG}] 请求处理异常:`, err);
      if (!res.headersSent) {
        res.writeHead(500, { 'Content-Type': 'application/json; charset=utf-8' });
        res.end(JSON.stringify({ error: String(err?.message || err) }));
      }
    }
  });

  // 承接标准 HTTP -> WebSocket Upgrade 握手（兼容自定义 upgrade 钩子与 Bun 风格 { fetch, websocket }）
  server.on('upgrade', async (req, socket, head) => {
    try {
      if (resolved.upgrade) {
        await resolved.upgrade(req, socket, head);
        return;
      }

      if (resolved.kind === 'fetch' && resolved.websocket) {
        const fullUrl = `http://${req.headers.host || 'localhost'}${req.url || '/'}`;
        const fetchReq = new Request(fullUrl, {
          method: req.method || 'GET',
          headers: req.headers,
        });

        let upgradeRequested = false;
        let upgradeOpts = {};
        const bgTasks = [];
        const upgradeFn = (_request, opts = {}) => {
          upgradeRequested = true;
          upgradeOpts = opts || {};
          return true;
        };
        const publishFn = (topic, data) => topicHub.publish(topic, data);
        const ctx = {
          waitUntil: (p) => bgTasks.push(Promise.resolve(p)),
          // 同步在 ctx 透传 upgrade(req, { data }) 与 publish，方便标准 fetch(req, env, ctx) 签名直接完成鉴权与附带 ws.data
          upgrade: upgradeFn,
          publish: publishFn,
        };
        const compatServer = {
          ...process.env,
          upgrade: upgradeFn,
          publish: publishFn,
        };

        const fetchRes = await resolved.fn(fetchReq, compatServer, ctx);
        if (bgTasks.length > 0) void Promise.allSettled(bgTasks);

        if (upgradeRequested) {
          const wss = await getWebSocketServer();
          wss.handleUpgrade(req, socket, head, (ws) => {
            ws.data = upgradeOpts.data;
            topicHub.attach(ws);
            const handlers = resolved.websocket;

            ws.on('message', (data, isBinary) => {
              try {
                const payload = isBinary ? data : data.toString('utf8');
                const ret = handlers.message?.(ws, payload);
                if (ret && typeof ret.catch === 'function') {
                  ret.catch((e) => console.error(`[${RUNTIME_TAG}] WebSocket message 异常:`, e));
                }
              } catch (e) {
                console.error(`[${RUNTIME_TAG}] WebSocket message 异常:`, e);
              }
            });

            ws.on('close', (code, reasonBuf) => {
              topicHub.cleanup(ws);
              try {
                const reason = Buffer.isBuffer(reasonBuf) ? reasonBuf.toString('utf8') : String(reasonBuf || '');
                const ret = handlers.close?.(ws, code, reason);
                if (ret && typeof ret.catch === 'function') {
                  ret.catch((e) => console.error(`[${RUNTIME_TAG}] WebSocket close 异常:`, e));
                }
              } catch (e) {
                console.error(`[${RUNTIME_TAG}] WebSocket close 异常:`, e);
              }
            });

            ws.on('error', (e) => {
              console.error(`[${RUNTIME_TAG}] WebSocket 连接错误:`, e);
            });

            try {
              const ret = handlers.open?.(ws);
              if (ret && typeof ret.catch === 'function') {
                ret.catch((e) => console.error(`[${RUNTIME_TAG}] WebSocket open 异常:`, e));
              }
            } catch (e) {
              console.error(`[${RUNTIME_TAG}] WebSocket open 异常:`, e);
            }
          });
          return;
        }

        // 未调用 server.upgrade()：透传用户函数返回的拒绝响应（如 401/403/404）
        if (fetchRes) {
          const headersObj = Object.fromEntries(fetchRes.headers.entries());
          const bodyBuf = Buffer.from(await fetchRes.arrayBuffer());
          writeRawSocketResponse(socket, fetchRes.status, headersObj, bodyBuf);
          return;
        }
      }

      const body = Buffer.from(
        JSON.stringify({
          error: '当前函数未导出 websocket 或 upgrade 处理器，请导出 export default { fetch, websocket } 或 upgrade(req, socket, head)',
        }),
        'utf8'
      );
      writeRawSocketResponse(socket, 426, { 'Content-Type': 'application/json; charset=utf-8' }, body);
    } catch (err) {
      console.error(`[${RUNTIME_TAG}] WebSocket 升级握手异常:`, err);
      const body = Buffer.from(JSON.stringify({ error: String(err?.message || err) }), 'utf8');
      writeRawSocketResponse(socket, 500, { 'Content-Type': 'application/json; charset=utf-8' }, body);
    }
  });

  return server;
}

/**
 * 启动运行时监听：
 * - 在 Bun 环境下且采用标准 { fetch, websocket? } 导出时，优先启用原生 Bun.serve，零损耗支持原生 WebSocket 与高并发流式输出；
 * - 其余模式（Node.js、Vercel (req, res)、Event Handler 或自定义 Node upgrade 钩子）使用 createRuntimeServer。
 */
export function startRuntimeServer(resolved, port = PORT, hostname = '0.0.0.0') {
  if (IS_BUN && resolved.kind === 'fetch' && !resolved.upgrade) {
    // Bun 默认 idleTimeout 仅 10s，容易掐断大文件上传合并、外部 LLM 调用或流式代理请求导致 502；默认放宽至 120s（Bun 最大支持 255s）
    const rawIdle = Number(process.env.FNDECK_BUN_IDLE_TIMEOUT || 120);
    const idleTimeout = Number.isFinite(rawIdle) ? Math.min(255, Math.max(10, Math.floor(rawIdle))) : 120;
    const serveOpts = {
      port,
      hostname,
      idleTimeout,
      async fetch(req, bunServer) {
        const parsed = new URL(req.url);
        if (parsed.pathname === '/__health') {
          return Response.json({
            ok: true,
            adapter: resolved.kind,
            runtime: 'bun',
            websocket: Boolean(resolved.websocket),
          });
        }
        try {
          const bgTasks = [];
          const serverEnv = createBunServerEnvProxy(bunServer);
          const ctx = {
            waitUntil: (p) => bgTasks.push(Promise.resolve(p)),
            // 同时在 ctx 与第 2 参数 serverEnv 透传 upgrade(req, { data }) 和 publish，
            // 兼容 Bun 标准 fetch(req, server) 与 Workers 标准 fetch(req, env, ctx) 两种写法
            upgrade: (request, opts) => bunServer.upgrade(request, opts),
            publish: (topic, data, compress) => bunServer.publish(topic, data, compress),
          };
          const result = await resolved.fn(req, serverEnv, ctx);
          if (bgTasks.length > 0) void Promise.allSettled(bgTasks);
          // Bun 原生升级 WebSocket 成功后 fetch 应返回 undefined
          return result;
        } catch (err) {
          console.error(`[${RUNTIME_TAG}] 请求处理异常:`, err);
          return Response.json({ error: String(err?.message || err) }, { status: 500 });
        }
      },
    };
    if (resolved.websocket) {
      serveOpts.websocket = resolved.websocket;
    }
    const bunSrv = globalThis.Bun.serve(serveOpts);
    console.log(
      `[${RUNTIME_TAG}] 原生 Bun.serve 运行时已就绪，监听 :${bunSrv.port}，入口=${ENTRY}，兼容模式=${resolved.kind}，WebSocket=${Boolean(resolved.websocket)}`
    );
    return bunSrv;
  }

  const server = createRuntimeServer(resolved);
  server.listen(port, hostname, () => {
    console.log(
      `[${RUNTIME_TAG}] 运行时已就绪，监听 :${port}，入口=${ENTRY}，兼容模式=${resolved.kind}，WebSocket=${Boolean(resolved.websocket || resolved.upgrade)}`
    );
  });
  return server;
}

const isDirectRun = process.argv[1] && pathToFileURL(process.argv[1]).href === import.meta.url;
if (isDirectRun) {
  prepareCodeDir()
    .then((codeDir) => resolveUserHandler(codeDir))
    .then((resolved) => {
      startRuntimeServer(resolved, PORT, '0.0.0.0');
    })
    .catch((err) => {
      console.error(`[${RUNTIME_TAG}] 启动失败:`, err);
      process.exit(1);
    });
}
