import type {
  AdminGroupItem,
  AdminUserItem,
  AntiAbuseConfig,
  AuditLogItem,
  CasdoorConfig,
  GeneralConfig,
  GroupQuota,
  OTLPConfig,
  S3Config,
  SecurityBanRecord,
  SecurityConfig,
  SystemSettingsView,
} from '@/types/api';
import { requestApi } from './http';

// 用户管理
export function listAdminUsersApi(params?: { keyword?: string; status?: string; group_id?: number }) {
  const qs = new URLSearchParams();
  if (params?.keyword) qs.set('keyword', params.keyword);
  if (params?.status !== undefined && params.status !== '') qs.set('status', params.status);
  if (params?.group_id && params.group_id > 0) qs.set('group_id', String(params.group_id));
  const suffix = qs.toString() ? `?${qs.toString()}` : '';
  return requestApi<{ items: AdminUserItem[] }>(`/api/v1/admin/users${suffix}`);
}

export function createAdminUserApi(payload: {
  username: string;
  email: string;
  password: string;
  display_name?: string;
  system_role: string;
  group_ids?: number[];
}) {
  return requestApi<{ user: AdminUserItem }>('/api/v1/admin/users', {
    method: 'POST',
    body: payload,
  });
}

export function updateAdminUserApi(
  id: number,
  payload: {
    email?: string;
    display_name?: string;
    system_role?: string;
    status?: number;
    password?: string;
    group_ids?: number[];
  },
) {
  return requestApi<{ user: AdminUserItem }>(`/api/v1/admin/users/${id}`, {
    method: 'PATCH',
    body: payload,
  });
}

export function deleteAdminUserApi(id: number) {
  return requestApi<{ deleted: boolean }>(`/api/v1/admin/users/${id}`, {
    method: 'DELETE',
  });
}

// 用户组管理
export function listAdminGroupsApi() {
  return requestApi<{ items: AdminGroupItem[] }>('/api/v1/admin/groups');
}

export function createAdminGroupApi(payload: {
  slug: string;
  name: string;
  description?: string;
  quota?: Partial<GroupQuota>;
  allowed_pool_ids?: number[];
  member_user_ids?: number[];
}) {
  return requestApi<{ group: AdminGroupItem }>('/api/v1/admin/groups', {
    method: 'POST',
    body: payload,
  });
}

export function updateAdminGroupApi(
  id: number,
  payload: {
    name?: string;
    description?: string;
    quota?: Partial<GroupQuota>;
    allowed_pool_ids?: number[];
    member_user_ids?: number[];
  },
) {
  return requestApi<{ group: AdminGroupItem }>(`/api/v1/admin/groups/${id}`, {
    method: 'PATCH',
    body: payload,
  });
}

export function deleteAdminGroupApi(id: number) {
  return requestApi<{ deleted: boolean }>(`/api/v1/admin/groups/${id}`, {
    method: 'DELETE',
  });
}

// 系统管理（OTLP / S3 / 平台策略）
export function getSystemSettingsApi() {
  return requestApi<{ settings: SystemSettingsView }>('/api/v1/admin/settings');
}

export function saveOTLPSettingsApi(payload: OTLPConfig) {
  return requestApi<{ settings: SystemSettingsView }>('/api/v1/admin/settings/otlp', {
    method: 'PUT',
    body: payload,
  });
}

export function testOTLPSettingsApi(payload: Partial<OTLPConfig>) {
  return requestApi<{ ok: boolean; detail: Record<string, unknown> }>(
    '/api/v1/admin/settings/otlp/test',
    { method: 'POST', body: payload },
  );
}

export function saveS3SettingsApi(payload: S3Config) {
  return requestApi<{ settings: SystemSettingsView }>('/api/v1/admin/settings/s3', {
    method: 'PUT',
    body: payload,
  });
}

export function testS3SettingsApi(payload: Partial<S3Config>) {
  return requestApi<{ ok: boolean; message: string }>('/api/v1/admin/settings/s3/test', {
    method: 'POST',
    body: payload,
  });
}

export function saveGeneralSettingsApi(payload: GeneralConfig) {
  return requestApi<{ settings: SystemSettingsView }>('/api/v1/admin/settings/general', {
    method: 'PUT',
    body: payload,
  });
}

export function saveAntiAbuseSettingsApi(payload: AntiAbuseConfig) {
  return requestApi<{ settings: SystemSettingsView }>('/api/v1/admin/settings/anti-abuse', {
    method: 'PUT',
    body: payload,
  });
}

export function saveSecuritySettingsApi(payload: SecurityConfig) {
  return requestApi<{ settings: SystemSettingsView }>('/api/v1/admin/settings/security', {
    method: 'PUT',
    body: payload,
  });
}

export function listSecurityBansApi() {
  return requestApi<{ client_ip: string; bans: SecurityBanRecord[] }>(
    '/api/v1/admin/settings/security/bans',
  );
}

export function unbanSecurityIPApi(ip: string) {
  return requestApi<{ removed: number }>(
    `/api/v1/admin/settings/security/bans?ip=${encodeURIComponent(ip)}`,
    { method: 'DELETE' },
  );
}

export function saveCasdoorSettingsApi(payload: CasdoorConfig) {
  return requestApi<{ settings: SystemSettingsView }>('/api/v1/admin/settings/casdoor', {
    method: 'PUT',
    body: payload,
  });
}

export function testCasdoorSettingsApi(payload: Partial<CasdoorConfig>) {
  return requestApi<{ ok: boolean; message: string }>('/api/v1/admin/settings/casdoor/test', {
    method: 'POST',
    body: payload,
  });
}

// 平台审计日志
export function listAuditLogsApi(params?: {
  action?: string;
  resource_type?: string;
  actor?: string;
  keyword?: string;
  limit?: number;
}) {
  const qs = new URLSearchParams();
  if (params?.action) qs.set('action', params.action);
  if (params?.resource_type) qs.set('resource_type', params.resource_type);
  if (params?.actor) qs.set('actor', params.actor);
  if (params?.keyword) qs.set('keyword', params.keyword);
  if (params?.limit) qs.set('limit', String(params.limit));
  const suffix = qs.toString() ? `?${qs.toString()}` : '';
  return requestApi<{ items: AuditLogItem[] }>(`/api/v1/admin/audit-logs${suffix}`);
}
