import type {
  AppCronItem,
  AppDetailRes,
  AppDomainItem,
  AppEndpointsRes,
  AppItem,
  AppMemberItem,
  AppMembersRes,
  AppMigrationItem,
  AppPortItem,
  AppAccessStats,
  KVItem,
  ReleaseItem,
  RunCronRes,
  ScaleConfig,
  SQLQueryRes,
} from '@/types/api';
import type { AppUsageOverview } from '@/types/billing';
import { requestApi } from './http';

export function listAppsApi(ws: string) {
  return requestApi<{ items: AppItem[] }>(`/api/v1/workspaces/${encodeURIComponent(ws)}/apps`);
}

export function getAppDetailApi(ws: string, app: string) {
  return requestApi<AppDetailRes>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}`,
  );
}

export function getAppDetailByIdApi(id: number | string) {
  return requestApi<AppDetailRes>(`/api/v1/apps/${encodeURIComponent(String(id))}`);
}

export function listAppMembersApi(ws: string, app: string) {
  return requestApi<AppMembersRes>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/members`,
  );
}

export function upsertAppMemberApi(
  ws: string,
  app: string,
  payload: { user_id?: number; account?: string; role: string },
) {
  return requestApi<{ member: AppMemberItem }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/members`,
    { method: 'POST', body: payload },
  );
}

export function removeAppMemberApi(ws: string, app: string, userId: number) {
  return requestApi<{ removed: boolean }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/members/${encodeURIComponent(String(userId))}`,
    { method: 'DELETE' },
  );
}

export function getAppUsageOverviewApi(ws: string, app: string) {
  return requestApi<{ overview: AppUsageOverview }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/usage-overview`,
  );
}

export type LogTimeRange = '15m' | '1h' | '6h' | '24h' | '7d';
export type LogCategoryFilter = 'all' | 'fn' | 'cron' | 'static' | 'data' | 'storage';
export type LogStatusFilter = 'all' | 'error' | '5xx';

export function getAppAccessStatsApi(ws: string, app: string, range: LogTimeRange = '1h') {
  const query = new URLSearchParams({ range });
  return requestApi<{ stats: AppAccessStats }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/access-stats?${query.toString()}`,
  );
}

export function getAppAccessLogsApi(
  ws: string,
  app: string,
  opts: {
    range?: LogTimeRange;
    from?: string;
    to?: string;
    category?: LogCategoryFilter;
    statusGroup?: LogStatusFilter;
    keyword?: string;
    limit?: number;
    offset?: number;
  } = {},
) {
  const query = new URLSearchParams({
    range: opts.range || '1h',
    limit: String(opts.limit ?? 50),
    offset: String(opts.offset ?? 0),
  });
  if (opts.from) query.set('from', opts.from);
  if (opts.to) query.set('to', opts.to);
  if (opts.category && opts.category !== 'all') query.set('category', opts.category);
  if (opts.statusGroup && opts.statusGroup !== 'all') query.set('status_group', opts.statusGroup);
  if (opts.keyword?.trim()) query.set('keyword', opts.keyword.trim());
  return requestApi<{ items: Array<Record<string, unknown>> }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/access-logs?${query.toString()}`,
  );
}

export function createAppApi(
  ws: string,
  payload: {
    slug: string;
    pool_slug: string;
    plan_id: number;
    overage_payg?: boolean;
    mode: string;
    runtime?: string;
    auth_mode?: string;
    enable_postgres?: boolean;
    scale_config?: Partial<ScaleConfig>;
  },
) {
  return requestApi<{ app: AppItem; access_token?: string }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps`,
    { method: 'POST', body: payload },
  );
}

export function updateAppApi(
  ws: string,
  app: string,
  payload: {
    pool_slug?: string;
    auth_mode?: string;
    enable_postgres?: boolean;
    rate_limit_qps?: number;
    routing_strategy?: string;
    sticky_key?: string;
    scale_config?: Partial<ScaleConfig>;
  },
) {
  return requestApi<{ app: AppItem; access_token?: string }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}`,
    { method: 'PATCH', body: payload },
  );
}

export function getAppEndpointsApi(ws: string, app: string) {
  return requestApi<AppEndpointsRes>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/endpoints`,
  );
}

export function createAppPortApi(
  ws: string,
  app: string,
  payload: {
    protocol: 'tcp' | 'udp';
    container_port: number;
    public_port?: number;
    note?: string;
  },
) {
  return requestApi<{ port: AppPortItem }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/ports`,
    { method: 'POST', body: payload },
  );
}

export function deleteAppPortApi(ws: string, app: string, portId: number) {
  return requestApi<{ deleted: boolean }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/ports/${portId}`,
    { method: 'DELETE' },
  );
}

export function deleteAppApi(ws: string, app: string) {
  return requestApi<{ deleted: boolean }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}`,
    { method: 'DELETE' },
  );
}

export function migrateAppApi(ws: string, app: string, targetPoolSlug: string) {
  return requestApi<{ migration: AppMigrationItem }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/migrate`,
    { method: 'POST', body: { target_pool_slug: targetPoolSlug } },
  );
}

export function listAppMigrationsApi(ws: string, app: string) {
  return requestApi<{ active: AppMigrationItem | null; items: AppMigrationItem[] }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/migrations`,
  );
}

export function deployCodeApi(
  ws: string,
  app: string,
  payload: {
    files?: Record<string, string>;
    upload_id?: string;
    dependencies?: string;
    entry?: string;
    note?: string;
  },
) {
  return requestApi<{
    release: ReleaseItem;
    url: string;
    deps_cache_hit: boolean;
    build_logs: string;
  }>(`/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/releases/code`, {
    method: 'POST',
    body: payload,
  });
}

export function deployImageApi(
  ws: string,
  app: string,
  payload: {
    image: string;
    port?: number;
    command?: string[];
    note?: string;
  },
) {
  return requestApi<{
    release: ReleaseItem;
    url: string;
    build_logs: string;
  }>(`/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/releases/image`, {
    method: 'POST',
    body: payload,
  });
}

export function rollbackAppApi(ws: string, app: string, releaseId?: number) {
  return requestApi<{ active_release_id: number; status: string }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/rollback`,
    { method: 'POST', body: { release_id: releaseId || 0 } },
  );
}

export function setAppEnvApi(ws: string, app: string, vars: Record<string, string | null>) {
  return requestApi<{ env_keys: string[] }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/env`,
    { method: 'PUT', body: { vars } },
  );
}

export function getAppLogsApi(ws: string, app: string, type: 'runtime' | 'build', lines = 150) {
  return requestApi<{ type: string; lines: string[] }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/logs?type=${type}&lines=${lines}`,
  );
}

export function listAppKVApi(ws: string, app: string, prefix = '', limit = 100) {
  const qs = new URLSearchParams({ prefix, limit: String(limit) });
  return requestApi<{ backend: string; items: KVItem[] }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/kv?${qs.toString()}`,
  );
}

export function putAppKVApi(ws: string, app: string, key: string, value: unknown, ttlSeconds = 0) {
  return requestApi<{ item: KVItem }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/kv/${encodeURIComponent(key)}`,
    { method: 'PUT', body: { value, ttl_seconds: ttlSeconds } },
  );
}

export function deleteAppKVApi(ws: string, app: string, key: string) {
  return requestApi<{ deleted: boolean }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/kv/${encodeURIComponent(key)}`,
    { method: 'DELETE' },
  );
}

export function queryAppSQLApi(ws: string, app: string, sql: string, params: unknown[] = []) {
  return requestApi<SQLQueryRes>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/sql`,
    { method: 'POST', body: { sql, params } },
  );
}

// 自定义独立域名
export function listAppDomainsApi(ws: string, app: string) {
  return requestApi<{ items: AppDomainItem[] }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/domains`,
  );
}

export function createAppDomainApi(
  ws: string,
  app: string,
  payload: {
    domain: string;
    note?: string;
    enable_https?: boolean;
    tls_cert_pem?: string;
    tls_key_pem?: string;
  },
) {
  return requestApi<{ domain: AppDomainItem }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/domains`,
    { method: 'POST', body: payload },
  );
}

export function updateAppDomainApi(
  ws: string,
  app: string,
  domainId: number,
  payload: {
    enabled?: boolean;
    note?: string;
    enable_https?: boolean;
    tls_cert_pem?: string;
    tls_key_pem?: string;
    clear_tls_cert?: boolean;
  },
) {
  return requestApi<{ domain: AppDomainItem }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/domains/${domainId}`,
    { method: 'PATCH', body: payload },
  );
}

export function deleteAppDomainApi(ws: string, app: string, domainId: number) {
  return requestApi<{ deleted: boolean }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/domains/${domainId}`,
    { method: 'DELETE' },
  );
}

// 定时任务触发器（Cron）
export function listAppCronsApi(ws: string, app: string) {
  return requestApi<{ items: AppCronItem[] }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/crons`,
  );
}

export function createAppCronApi(
  ws: string,
  app: string,
  payload: {
    name: string;
    schedule: string;
    timezone?: string;
    http_method?: string;
    target_path?: string;
    payload_json?: string;
    enabled?: boolean;
  },
) {
  return requestApi<{ cron: AppCronItem }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/crons`,
    { method: 'POST', body: payload },
  );
}

export function updateAppCronApi(
  ws: string,
  app: string,
  cronId: number,
  payload: {
    name?: string;
    schedule?: string;
    timezone?: string;
    http_method?: string;
    target_path?: string;
    payload_json?: string;
    enabled?: boolean;
  },
) {
  return requestApi<{ cron: AppCronItem }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/crons/${cronId}`,
    { method: 'PATCH', body: payload },
  );
}

export function deleteAppCronApi(ws: string, app: string, cronId: number) {
  return requestApi<{ deleted: boolean }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/crons/${cronId}`,
    { method: 'DELETE' },
  );
}

export function runAppCronApi(ws: string, app: string, cronId: number) {
  return requestApi<RunCronRes>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/crons/${cronId}/run`,
    { method: 'POST' },
  );
}
