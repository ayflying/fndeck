// fndeck Node 通用热加载运行时启动入口
// 拒绝私有函数签名，原生自动识别并兼容以下主流云函数标准（ESM 与 CommonJS 均支持）：
//   1. Cloudflare Workers / Vercel Edge / Web Fetch 标准：export default { fetch(request, env, ctx) }
//   2. Vercel Functions / Express 风格：export default (req, res) => ...（增强 req.query / req.body / res.status().json() / res.send()）
//   3. AWS Lambda / 阿里云 FC 标准：export const handler = async (event, context) => ({ statusCode, headers, body })
//   4. 腾讯云 SCF / 微信云开发标准：export const main_handler / main = async (event, context) => ...
import http from 'node:http';
import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';
import { execFileSync } from 'node:child_process';
import { pathToFileURL } from 'node:url';

const PORT = Number(process.env.PORT || 8080);
const ENTRY = process.env.FNDECK_ENTRY_POINT || 'index.js';
const RUNTIME_TAG = typeof globalThis.Bun !== 'undefined' ? 'fndeck-bun' : 'fndeck-node';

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
 * 自动识别用户模块采用的主流云函数标准。
 */
export async function resolveUserHandler(codeDir, entryFile = ENTRY) {
  const entryPath = path.join(codeDir, entryFile);
  if (!fs.existsSync(entryPath)) {
    throw new Error(`未找到函数入口文件: ${entryPath}`);
  }
  const mod = await import(pathToFileURL(entryPath).href);
  const def = mod.default;

  // 1. Cloudflare Workers / Web Fetch 标准：export default { fetch(request, env, ctx) }
  if (def && typeof def.fetch === 'function') {
    return { kind: 'fetch', fn: def.fetch.bind(def) };
  }
  if (typeof mod.fetch === 'function') {
    return { kind: 'fetch', fn: mod.fetch };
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
    return { kind: 'event', fn: eventFn };
  }

  // 3. Vercel Functions / Node HTTP (req, res) 风格：export default (req, res) => ...
  if (typeof def === 'function') {
    return { kind: 'http', fn: def };
  }

  throw new Error(
    '未识别到标准云函数导出：请使用 Cloudflare Workers({ fetch })、Vercel/Node(default function(req, res)) 或 AWS Lambda/SCF(handler/main_handler(event, context))'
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

export function createRuntimeServer(resolved) {
  return http.createServer(async (req, res) => {
    if (req.url === '/__health') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ ok: true, adapter: resolved.kind }));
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
        const ctx = { waitUntil: (p) => bgTasks.push(Promise.resolve(p)) };
        const fetchRes = await resolved.fn(fetchReq, { ...process.env }, ctx);
        res.writeHead(fetchRes.status, Object.fromEntries(fetchRes.headers.entries()));
        res.end(Buffer.from(await fetchRes.arrayBuffer()));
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
}

const isDirectRun = process.argv[1] && pathToFileURL(process.argv[1]).href === import.meta.url;
if (isDirectRun) {
  prepareCodeDir()
    .then((codeDir) => resolveUserHandler(codeDir))
    .then((resolved) => {
      const server = createRuntimeServer(resolved);
      server.listen(PORT, '0.0.0.0', () => {
        console.log(`[${RUNTIME_TAG}] 运行时已就绪，监听 :${PORT}，入口=${ENTRY}，兼容模式=${resolved.kind}`);
      });
    })
    .catch((err) => {
      console.error(`[${RUNTIME_TAG}] 启动失败:`, err);
      process.exit(1);
    });
}
