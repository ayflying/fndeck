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

  const resp = await fetch(path, {
    method: options.method || 'GET',
    headers,
    body,
  });

  const text = await resp.text();
  let parsed: unknown = null;
  if (text) {
    try {
      parsed = JSON.parse(text);
    } catch {
      if (!resp.ok) {
        throw new ApiError(text || `HTTP ${resp.status}`, resp.status, resp.status);
      }
      return text as unknown as T;
    }
  }

  if (options.raw) {
    if (!resp.ok) {
      throw new ApiError(`请求失败（HTTP ${resp.status}）`, resp.status, resp.status);
    }
    return parsed as T;
  }

  const env = parsed as ApiEnvelope<T> | null;
  if (!resp.ok || !env || env.code !== 0) {
    const msg = env?.message || `请求失败（HTTP ${resp.status}）`;
    if (resp.status === 401) {
      setAuthToken('');
    }
    throw new ApiError(msg, env?.code ?? resp.status, resp.status);
  }
  return env.data;
}
