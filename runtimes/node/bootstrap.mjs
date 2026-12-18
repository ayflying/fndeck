// fndeck Node 通用热加载运行时启动入口
// 兼容：Docker 本地挂载 (/app/code) 与 K3s Knative 启动拉取 (FNDECK_ARTIFACT_URL)
import http from 'node:http';
import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';
import { execFileSync } from 'node:child_process';
import { pathToFileURL } from 'node:url';

const PORT = Number(process.env.PORT || 8080);
const ENTRY = process.env.FNDECK_ENTRY_POINT || 'index.js';

async function prepareCodeDir() {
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

async function loadHandler(codeDir) {
  const entryPath = path.join(codeDir, ENTRY);
  if (!fs.existsSync(entryPath)) {
    throw new Error(`未找到函数入口文件: ${entryPath}`);
  }
  const mod = await import(pathToFileURL(entryPath).href);
  const exported = mod.default ?? mod;
  if (typeof exported === 'function') {
    return { type: 'node', fn: exported };
  }
  if (exported && typeof exported.fetch === 'function') {
    return { type: 'fetch', fn: exported.fetch.bind(exported) };
  }
  throw new Error('入口文件必须导出默认函数 handler(req, res) 或 { fetch(request) } 对象');
}

async function main() {
  const codeDir = await prepareCodeDir();
  const handler = await loadHandler(codeDir);

  const server = http.createServer(async (req, res) => {
    if (req.url === '/__health') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ ok: true }));
      return;
    }
    try {
      if (handler.type === 'node') {
        await handler.fn(req, res);
        return;
      }
      const chunks = [];
      for await (const chunk of req) chunks.push(chunk);
      const body = chunks.length > 0 && req.method !== 'GET' && req.method !== 'HEAD' ? Buffer.concat(chunks) : undefined;
      const fullUrl = `http://${req.headers.host || 'localhost'}${req.url || '/'}`;
      const fetchReq = new Request(fullUrl, { method: req.method, headers: req.headers, body });
      const fetchRes = await handler.fn(fetchReq);
      res.writeHead(fetchRes.status, Object.fromEntries(fetchRes.headers.entries()));
      const outBuf = Buffer.from(await fetchRes.arrayBuffer());
      res.end(outBuf);
    } catch (err) {
      console.error('[fndeck-node] 请求处理异常:', err);
      if (!res.headersSent) {
        res.writeHead(500, { 'Content-Type': 'application/json; charset=utf-8' });
        res.end(JSON.stringify({ error: String(err?.message || err) }));
      }
    }
  });

  server.listen(PORT, '0.0.0.0', () => {
    console.log(`[fndeck-node] 运行时已就绪，监听 :${PORT}，入口=${ENTRY}`);
  });
}

main().catch((err) => {
  console.error('[fndeck-node] 启动失败:', err);
  process.exit(1);
});
