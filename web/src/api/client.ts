// fndeck 前端 API 收口模块（所有接口统一携带 Bearer Token 并校验标准响应结构）

export interface ApiEnvelope<T> {
  code: number;
  message: string;
  data: T;
}

export interface UserProfile {
  id: number;
  username: string;
  email: string;
  display_name: string;
  system_role: string;
}

export interface WorkspaceItem {
  id: number;
  slug: string;
  name: string;
  role: string;
}

export interface NodePoolItem {
  id: number;
  slug: string;
  name: string;
  driver_type: string;
  visibility: string;
  online_nodes: number;
  total_nodes: number;
}

export interface NodeItem {
  id: number;
  node_uid: string;
  pool_slug: string;
  name: string;
  driver_type: string;
  status: string;
  arch: string;
  last_heartbeat_at: string;
}

export interface AppItem {
  id: number;
  workspace_slug: string;
  pool_slug: string;
  driver_type: string;
  slug: string;
  url: string;
  mode: string;
  runtime: string;
  auth_mode: string;
  enable_postgres: boolean;
  pg_schema_name: string;
  status: string;
  replicas: number;
  rate_limit_qps: number;
}

export interface AppDetailRes {
  app: AppItem;
  env_keys: string[];
  releases: Array<{
    id: number;
    version_no: number;
    mode: string;
    status: string;
    note: string;
    created_at: string;
  }>;
}

const TOKEN_KEY = 'fndeck_access_token';

export function getStoredToken(): string {
  return localStorage.getItem(TOKEN_KEY) || '';
}

export function setStoredToken(token: string): void {
  if (token) {
    localStorage.setItem(TOKEN_KEY, token);
  } else {
    localStorage.removeItem(TOKEN_KEY);
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const token = getStoredToken();
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    ...(init?.headers as Record<string, string> | undefined),
  };
  if (token) {
    headers.Authorization = `Bearer ${token}`;
  }
  const resp = await fetch(path, { ...init, headers });
  const json = (await resp.json()) as ApiEnvelope<T>;
  if (!resp.ok || json.code !== 0) {
    throw new Error(json.message || `请求失败（HTTP ${resp.status}）`);
  }
  return json.data;
}

export function apiLogin(account: string, password: string) {
  return request<{ user: UserProfile; access_token: string }>('/api/v1/auth/login', {
    method: 'POST',
    body: JSON.stringify({ account, password }),
  });
}

export function apiMe() {
  return request<{ user: UserProfile; auth_type: string }>('/api/v1/auth/me');
}

export function apiListWorkspaces() {
  return request<{ items: WorkspaceItem[] }>('/api/v1/workspaces');
}

export function apiListNodes(workspace: string) {
  const q = workspace ? `?workspace=${encodeURIComponent(workspace)}` : '';
  return request<{ pools: NodePoolItem[]; nodes: NodeItem[] }>(`/api/v1/nodes${q}`);
}

export function apiListApps(workspace: string) {
  return request<{ items: AppItem[] }>(`/api/v1/workspaces/${encodeURIComponent(workspace)}/apps`);
}

export function apiAppDetail(workspace: string, app: string) {
  return request<AppDetailRes>(
    `/api/v1/workspaces/${encodeURIComponent(workspace)}/apps/${encodeURIComponent(app)}`
  );
}

export function apiAppLogs(workspace: string, app: string, type: 'runtime' | 'build' = 'runtime') {
  return request<{ type: string; lines: string[] }>(
    `/api/v1/workspaces/${encodeURIComponent(workspace)}/apps/${encodeURIComponent(app)}/logs?lines=150&type=${type}`
  );
}
