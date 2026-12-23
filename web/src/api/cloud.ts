import { requestApi } from '@/api/http';
import type {
  AlertChannelItem,
  AlertEventItem,
  AppFileItem,
  StaticSiteVersion,
} from '@/types/cloud';

// ==================== 应用级云存储 API ====================

export function listAppFilesApi(ws: string, app: string, prefix = '') {
  const qs = prefix.trim() ? `?prefix=${encodeURIComponent(prefix.trim())}` : '';
  return requestApi<{ items: AppFileItem[]; total_count: number; total_bytes: number }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/files${qs}`,
  );
}

export interface PrepareUploadTicket {
  upload_id: string;
  upload_url: string;
  app_id: number;
  target: 'code' | 'static' | 'file';
  recommended_chunk_bytes: number;
  max_part_bytes: number;
  max_total_bytes: number;
  expires_at: string;
}

export function prepareUploadApi(ws: string, app: string, target: 'code' | 'static' | 'file') {
  return requestApi<PrepareUploadTicket>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/uploads/prepare`,
    { method: 'POST', body: { target } },
  );
}

export function uploadAppFileApi(
  ws: string,
  app: string,
  payload: {
    file_path: string;
    upload_id?: string;
    content_base64?: string;
    content_text?: string;
    content_type?: string;
    is_public?: boolean;
  },
) {
  return requestApi<{ file: AppFileItem }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/files`,
    { method: 'POST', body: payload },
  );
}

export function createAppTextFileApi(ws: string, app: string, payload: { file_path: string; content_type?: string; is_public?: boolean }) {
  return requestApi<{ file: AppFileItem }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/files/text`,
    { method: 'POST', body: payload },
  );
}

export function renameAppFileApi(ws: string, app: string, filePath: string, newFilePath: string) {
  return requestApi<{ file: AppFileItem }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/files/rename`,
    { method: 'POST', body: { file_path: filePath, new_file_path: newFilePath } },
  );
}

export function updateAppFileVisibilityApi(
  ws: string,
  app: string,
  filePath: string,
  isPublic: boolean,
) {
  return requestApi<{ file: AppFileItem }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/files/visibility`,
    { method: 'PATCH', body: { file_path: filePath, is_public: isPublic } },
  );
}

export function signAppFileApi(ws: string, app: string, filePath: string, ttlSeconds = 3600) {
  return requestApi<{ signed_url: string; expires_unix: number }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/files/sign`,
    { method: 'POST', body: { file_path: filePath, ttl_seconds: ttlSeconds } },
  );
}

export function deleteAppFileApi(ws: string, app: string, filePath: string) {
  return requestApi<{ deleted: boolean }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/files?file_path=${encodeURIComponent(filePath)}`,
    { method: 'DELETE' },
  );
}

export function readAppTextFileApi(ws: string, app: string, filePath: string) {
  return requestApi<{ file: AppFileItem; content: string }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/files/text?file_path=${encodeURIComponent(filePath)}`,
  );
}

export function saveAppTextFileApi(
  ws: string,
  app: string,
  payload: { file_path: string; content: string; content_type?: string; is_public?: boolean },
) {
  return requestApi<{ file: AppFileItem }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/files/text`,
    { method: 'PUT', body: payload },
  );
}

// ==================== 前端静态网页托管 API ====================

export function listStaticVersionsApi(ws: string, app: string) {
  return requestApi<{ versions: StaticSiteVersion[] }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/static`,
  );
}

export function deployStaticFilesApi(
  ws: string,
  app: string,
  payload: { files: Record<string, string>; spa_fallback: boolean; note?: string },
) {
  return requestApi<{ version: StaticSiteVersion }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/static/files`,
    { method: 'POST', body: payload },
  );
}

export function deployStaticZipApi(
  ws: string,
  app: string,
  payload: { zip_base64?: string; upload_id?: string; spa_fallback: boolean; note?: string },
) {
  return requestApi<{ version: StaticSiteVersion }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/static/zip`,
    { method: 'POST', body: payload },
  );
}

export function activateStaticVersionApi(
  ws: string,
  app: string,
  versionId: number,
  spaFallback?: boolean,
) {
  return requestApi<{ version: StaticSiteVersion }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/static/activate`,
    { method: 'POST', body: { version_id: versionId, spa_fallback: spaFallback } },
  );
}

export function clearStaticSiteApi(ws: string, app: string) {
  return requestApi<{ cleared: boolean }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/static`,
    { method: 'DELETE' },
  );
}

export function readStaticFileApi(ws: string, app: string, filePath: string) {
  return requestApi<{
    file: {
      path: string;
      content_type: string;
      size_bytes: number;
      binary: boolean;
      content: string;
    };
  }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/static/file?file_path=${encodeURIComponent(filePath)}`,
  );
}

export function patchStaticFilesApi(
  ws: string,
  app: string,
  payload: {
    upsert?: Record<string, string>;
    upsert_uploads?: Record<string, string>;
    delete?: string[];
    rename?: Array<{ from: string; to: string }>;
    note?: string;
  },
) {
  return requestApi<{ version: StaticSiteVersion | null }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/apps/${encodeURIComponent(app)}/static/patch`,
    {
      method: 'POST',
      body: payload,
    },
  );
}

// ==================== 告警通知 API ====================

export function listAlertChannelsApi() {
  return requestApi<{ items: AlertChannelItem[] }>('/api/v1/alerts/channels');
}

export function createAlertChannelApi(payload: {
  name: string;
  channel_type: string;
  webhook_url: string;
  headers?: Record<string, string>;
  events: string[];
  low_balance_micro: number;
  cooldown_minutes: number;
  enabled: boolean;
  is_global?: boolean;
}) {
  return requestApi<{ channel: AlertChannelItem }>('/api/v1/alerts/channels', {
    method: 'POST',
    body: payload,
  });
}

export function updateAlertChannelApi(
  id: number,
  payload: {
    name: string;
    channel_type: string;
    webhook_url: string;
    headers?: Record<string, string>;
    events: string[];
    low_balance_micro: number;
    cooldown_minutes: number;
    enabled: boolean;
  },
) {
  return requestApi<{ channel: AlertChannelItem }>(`/api/v1/alerts/channels/${id}`, {
    method: 'PATCH',
    body: payload,
  });
}

export function deleteAlertChannelApi(id: number) {
  return requestApi<{ deleted: boolean }>(`/api/v1/alerts/channels/${id}`, {
    method: 'DELETE',
  });
}

export function testAlertChannelApi(id: number) {
  return requestApi<{ result: { delivered: boolean; http_status: number; error?: string } }>(
    `/api/v1/alerts/channels/${id}/test`,
    { method: 'POST' },
  );
}

export function listAlertEventsApi(limit = 40, offset = 0) {
  return requestApi<{ total: number; items: AlertEventItem[] }>(
    `/api/v1/alerts/events?limit=${limit}&offset=${offset}`,
  );
}
