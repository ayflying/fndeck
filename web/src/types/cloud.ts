// 应用级云存储、前端静态网页托管与主动告警通知 TypeScript 类型定义

export interface AppFileItem {
  id: number;
  app_id: number;
  file_path: string;
  content_type: string;
  size_bytes: number;
  sha256: string;
  is_public: boolean;
  public_url?: string;
  created_at: string;
  updated_at: string;
}

export interface StaticManifestEntry {
  path: string;
  storage_key: string;
  content_type: string;
  size_bytes: number;
}

export interface StaticSiteVersion {
  id: number;
  app_id: number;
  version_no: number;
  file_count: number;
  total_bytes: number;
  spa_fallback: boolean;
  is_active: boolean;
  note: string;
  created_at: string;
  files?: StaticManifestEntry[];
}

export interface AlertChannelItem {
  id: number;
  user_id: number;
  is_global: boolean;
  name: string;
  channel_type: 'webhook' | 'markdown' | string;
  webhook_url: string;
  headers: Record<string, string>;
  events: string[];
  low_balance_micro: number;
  cooldown_minutes: number;
  enabled: boolean;
  created_at: string;
  updated_at: string;
}

export interface AlertEventItem {
  id: number;
  user_id: number;
  channel_id: number;
  channel_name: string;
  event_type: string;
  severity: 'info' | 'warning' | 'critical' | string;
  title: string;
  content: string;
  resource_id: string;
  delivery_status: 'sent' | 'failed' | string;
  http_status: number;
  error_message: string;
  created_at: string;
}

export const ALERT_EVENT_OPTIONS = [
  { key: 'billing.overdue', label: '账户欠费停服（严重）' },
  { key: 'billing.limit_exceeded', label: '触发每日资源上限（防刷拦截）' },
  { key: 'billing.low_balance', label: '余额低于预警线' },
  { key: 'cron.failed', label: '定时任务执行失败' },
  { key: 'app.high_error_rate', label: '应用 5xx 错误率异常升高' },
  { key: 'node.offline', label: '计算节点掉线离线（平台级）' },
] as const;

export function alertEventLabel(key: string): string {
  if (key === 'alert.test') return '连通测试';
  const hit = ALERT_EVENT_OPTIONS.find((item) => item.key === key);
  return hit ? hit.label : key;
}
