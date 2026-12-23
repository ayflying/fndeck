import { prepareUploadApi } from '@/api/cloud';

// 超过该阈值的文件或压缩包自动切分为多个 512KB 分片上传，避免触发反向代理单请求体上限（如 Nginx 默认 1MB）与 Base64 膨胀
export const CHUNK_UPLOAD_THRESHOLD_BYTES = 512 * 1024;

export interface UploadProgressInfo {
  loaded: number;
  total: number;
  percent: number;
  part: number;
  totalParts: number;
}

export interface DroppedFileEntry {
  file: File;
  relativePath: string;
}

/**
 * 通过平台统一短效直传通道上传大文件或压缩包（code / static / file）：
 * - 小于等于推荐分片大小时走单次二进制直传（免 Base64 膨胀）；
 * - 大于推荐分片大小时自动切片分片上传、失败自动重试 2 次并服务端原子合并。
 */
export async function uploadFileViaTicket(
  workspace: string,
  appSlug: string,
  target: 'code' | 'static' | 'file',
  file: File,
  onProgress?: (info: UploadProgressInfo) => void,
): Promise<{ uploadId: string; sizeBytes: number }> {
  const ticket = await prepareUploadApi(workspace, appSlug, target);
  if (file.size === 0) {
    throw new Error(`文件「${file.name}」为空，无法使用分片通道上传`);
  }
  if (ticket.max_total_bytes > 0 && file.size > ticket.max_total_bytes) {
    const maxMB = Math.round(ticket.max_total_bytes / (1024 * 1024));
    throw new Error(`文件「${file.name}」超过单次上传上限（最大 ${maxMB} MB）`);
  }

  const chunkSize = Math.max(
    256 * 1024,
    Math.min(ticket.recommended_chunk_bytes || CHUNK_UPLOAD_THRESHOLD_BYTES, ticket.max_part_bytes || 4 * 1024 * 1024),
  );

  // 小文件单次二进制直传
  if (file.size <= chunkSize) {
    onProgress?.({ loaded: 0, total: file.size, percent: 15, part: 1, totalParts: 1 });
    await putBinaryWithRetry(ticket.upload_url, file);
    onProgress?.({ loaded: file.size, total: file.size, percent: 100, part: 1, totalParts: 1 });
    return { uploadId: ticket.upload_id, sizeBytes: file.size };
  }

  // 大文件分片上传 + 服务端合并
  const totalParts = Math.ceil(file.size / chunkSize);
  let uploadedBytes = 0;
  for (let part = 1; part <= totalParts; part++) {
    const start = (part - 1) * chunkSize;
    const end = Math.min(file.size, start + chunkSize);
    const slice = file.slice(start, end);
    const partUrl = `${ticket.upload_url}&part=${part}`;
    await putBinaryWithRetry(partUrl, slice);
    uploadedBytes += slice.size;
    // 预留最后 5% 给服务端合并落盘
    const percent = Math.min(95, Math.round((uploadedBytes / file.size) * 95));
    onProgress?.({
      loaded: uploadedBytes,
      total: file.size,
      percent,
      part,
      totalParts,
    });
  }

  const completeUrl = `${ticket.upload_url}&complete=1&total_parts=${totalParts}`;
  const resp = await fetch(completeUrl, { method: 'POST' });
  if (!resp.ok) {
    throw new Error(await extractUploadError(resp, '合并上传分片失败'));
  }
  onProgress?.({
    loaded: file.size,
    total: file.size,
    percent: 100,
    part: totalParts,
    totalParts,
  });
  return { uploadId: ticket.upload_id, sizeBytes: file.size };
}

async function putBinaryWithRetry(url: string, body: Blob, maxRetries = 2): Promise<void> {
  let lastErr: Error | null = null;
  for (let attempt = 0; attempt <= maxRetries; attempt++) {
    try {
      const resp = await fetch(url, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/octet-stream' },
        body,
      });
      if (resp.ok) return;
      const msg = await extractUploadError(resp, `上传失败（HTTP ${resp.status}）`);
      // 4xx 客户端校验/权限错误不重试，立即抛出
      if (resp.status >= 400 && resp.status < 500 && resp.status !== 408 && resp.status !== 429) {
        throw new Error(msg);
      }
      lastErr = new Error(msg);
    } catch (err) {
      lastErr = err instanceof Error ? err : new Error(String(err));
      if (attempt === maxRetries) break;
    }
    await new Promise((r) => setTimeout(r, 400 * (attempt + 1)));
  }
  throw lastErr || new Error('分片上传失败');
}

async function extractUploadError(resp: Response, fallback: string): Promise<string> {
  try {
    const json = (await resp.json()) as { message?: string };
    if (json?.message) return json.message;
  } catch {
    // 非 JSON 响应体忽略
  }
  return fallback;
}

/**
 * 递归提取拖拽事件中的所有文件（兼容单文件、多文件及整个嵌套文件夹拖入，保留相对路径）。
 */
export async function extractDroppedEntries(dataTransfer: DataTransfer): Promise<DroppedFileEntry[]> {
  const items = Array.from(dataTransfer.items || []);
  const results: DroppedFileEntry[] = [];

  type WebkitEntry = {
    isFile: boolean;
    isDirectory: boolean;
    name: string;
    file?: (ok: (f: File) => void, err?: (e: unknown) => void) => void;
    createReader?: () => { readEntries: (ok: (entries: WebkitEntry[]) => void, err?: (e: unknown) => void) => void };
  };

  async function walkEntry(entry: WebkitEntry, prefix: string): Promise<void> {
    if (entry.isFile && entry.file) {
      const file = await new Promise<File | null>((resolve) => {
        entry.file?.((f) => resolve(f), () => resolve(null));
      });
      if (file) {
        const rel = prefix ? `${prefix}/${file.name}` : file.name;
        results.push({ file, relativePath: rel });
      }
      return;
    }
    if (entry.isDirectory && entry.createReader) {
      const reader = entry.createReader();
      const nextPrefix = prefix ? `${prefix}/${entry.name}` : entry.name;
      // FileSystemDirectoryReader.readEntries 单次最多返回 100 项，必须循环读空
      while (true) {
        const batch = await new Promise<WebkitEntry[]>((resolve) => {
          reader.readEntries((list) => resolve(list || []), () => resolve([]));
        });
        if (batch.length === 0) break;
        for (const child of batch) {
          await walkEntry(child, nextPrefix);
        }
      }
    }
  }

  let usedEntryApi = false;
  for (const item of items) {
    if (item.kind !== 'file') continue;
    const webkitEntry = (item as DataTransferItem & { webkitGetAsEntry?: () => WebkitEntry | null }).webkitGetAsEntry?.();
    if (webkitEntry) {
      usedEntryApi = true;
      await walkEntry(webkitEntry, '');
    }
  }

  if (!usedEntryApi) {
    for (const file of Array.from(dataTransfer.files || [])) {
      const rel = (file as File & { webkitRelativePath?: string }).webkitRelativePath || file.name;
      results.push({ file, relativePath: rel });
    }
  }
  return results;
}
