// 统一 HTTP 请求封装：自动注入 JWT、解析 GoFrame 标准响应、处理 401 登录过期

const TOKEN_STORAGE_KEY = 'fndeck_jwt_token';

interface ApiEnvelope<T> {
  code: number;
  message: string;
  data: T;
}

export class ApiError extends Error {
  code: number;
  status: number;
  constructor(message: string, code = -1, status = 500) {
    super(message);
    this.code = code;
    this.status = status;
  }
}

export function getAuthToken(): string {
  return localStorage.getItem(TOKEN_STORAGE_KEY) || '';
}

export function setAuthToken(token: string): void {
  if (token) localStorage.setItem(TOKEN_STORAGE_KEY, token);
  else localStorage.removeItem(TOKEN_STORAGE_KEY);
}

export async function requestApi<T>(
  path: string,
  options: {
    method?: string;
    body?: unknown;
    raw?: boolean;
  } = {},
): Promise<T> {
  const headers: Record<string, string> = {};
  const token = getAuthToken();
  if (token) {
    headers['Authorization'] = `Bearer ${token}`;
  }
  let body: string | undefined;
  if (options.body !== undefined) {
    headers['Content-Type'] = 'application/json';
    body = JSON.stringify(options.body);
  }

  let resp: Response;
  try {
    resp = await fetch(path, {
      method: options.method || 'GET',
      headers,
      body,
    });
  } catch (err) {
    const rawMsg = err instanceof Error ? err.message : '';
    if (/failed to fetch|networkerror|load failed|fetch/i.test(rawMsg)) {
      throw new ApiError('无法连接到 Hub 服务端，请检查服务是否在线或网络连接是否正常', -1, 0);
    }
    throw new ApiError(rawMsg || '网络请求失败，请稍后重试', -1, 0);
  }

  const text = await resp.text();
  let parsed: unknown = null;
  if (text) {
    try {
      parsed = JSON.parse(text);
    } catch {
      if (!resp.ok) {
        throw new ApiError(friendlyHttpStatus(resp.status, text), resp.status, resp.status);
      }
      return text as unknown as T;
    }
  }

  if (options.raw) {
    if (!resp.ok) {
      throw new ApiError(friendlyHttpStatus(resp.status), resp.status, resp.status);
    }
    return parsed as T;
  }

  const env = parsed as ApiEnvelope<T> | null;
  if (!resp.ok || !env || env.code !== 0) {
    const msg = env?.message || friendlyHttpStatus(resp.status);
    if (resp.status === 401) {
      setAuthToken('');
    }
    throw new ApiError(msg, env?.code ?? resp.status, resp.status);
  }
  return env.data;
}

function friendlyHttpStatus(status: number, rawText = ''): string {
  switch (status) {
    case 400:
      return '请求参数有误，请检查填写内容';
    case 401:
      return '登录已过期或无访问凭据，请重新登录';
    case 403:
      return '当前账号无权执行此操作';
    case 404:
      return '请求的接口或资源不存在';
    case 413:
      return '上传内容体积过大，超出服务端允许上限';
    case 429:
      return '请求过于频繁，请稍后再试';
    case 502:
      return '网关暂时无法连接后端服务（HTTP 502），请稍候重试';
    case 503:
      return '服务正在重启或暂时不可用（HTTP 503），请稍候重试';
    case 504:
      return '网关等待后端响应超时（HTTP 504），操作可能仍在后台进行，请稍后刷新查看';
    default: {
      const clean = rawText.trim();
      if (clean && !clean.startsWith('<') && /[\u4e00-\u9fff]/.test(clean) && clean.length <= 200) {
        return clean;
      }
      return `服务端处理失败（HTTP ${status}），请稍后重试`;
    }
  }
}
