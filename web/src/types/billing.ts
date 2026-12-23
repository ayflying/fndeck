// 按量计费与账务领域 TypeScript 类型定义与统一格式化工具

export interface BillingConfig {
  enabled: boolean;
  enforce_mode: 'record_only' | 'enforce';
  initial_free_credit_micro: number;
  min_hourly_gbs: number;
  fn_gbs_price_yuan: number;
  fn_idle_gbs_price_yuan: number;
  fn_invoc_price_per_10k_yuan: number;
  fn_egress_price_per_gb_yuan: number;
  db_storage_price_gb_day: number;
  db_ru_price_per_10k_yuan: number;
  db_wu_price_per_10k_yuan: number;
  storage_price_gb_day: number;
  storage_download_price_per_10k_yuan: number;
  storage_upload_price_per_10k_yuan: number;
  storage_egress_price_per_gb_yuan: number;
  static_price_gb_day: number;
  static_egress_price_per_gb_yuan: number;
  pool_multipliers: Record<string, number>;
}

export interface BillingAccountSummary {
  user_id: number;
  username: string;
  display_name: string;
  balance_micro: number;
  free_credit_micro: number;
  credit_limit_micro: number;
  available_micro: number;
  total_consumed_micro: number;
  month_consumed_micro: number;
  current_hour_est_micro: number;
  status: 'active' | 'overdue' | 'frozen' | string;
  overdue_since: string;
  enforce_mode: string;
  billing_enabled: boolean;
  current_month_settled_cnt: number;
}

export interface TodayUsageSnapshot {
  fn_invocations: number;
  fn_gbs: number;
  fn_egress_bytes: number;
  db_ru: number;
  db_wu: number;
  db_storage_bytes: number;
  storage_upload_ops?: number;
  storage_download_ops?: number;
  storage_egress_bytes?: number;
  static_requests?: number;
  static_egress_bytes?: number;
}

export interface MonthUsageSnapshot {
  fn_invocations: number;
  fn_gbs: number;
  fn_egress_bytes: number;
  storage_upload_ops: number;
  storage_download_ops: number;
  storage_egress_bytes: number;
  static_requests: number;
  static_egress_bytes: number;
  db_storage_bytes: number;
  storage_bytes: number;
  static_bytes: number;
  db_collections: number;
  db_indexes: number;
}

export interface ResourceLimitValues {
  max_daily_gbs: number;
  max_daily_invocations: number;
  max_daily_egress_mb: number;
  max_daily_ru: number;
  max_daily_wu: number;
  max_storage_mb: number;
  max_monthly_gbs: number;
  max_monthly_invocations: number;
  max_monthly_fn_egress_mb: number;
  max_db_storage_mb: number;
  max_db_collections: number;
  max_db_indexes: number;
  max_cloud_storage_mb: number;
  max_monthly_storage_download_ops: number;
  max_monthly_storage_upload_ops: number;
  max_monthly_storage_egress_mb: number;
  max_static_storage_mb: number;
  max_monthly_static_egress_mb: number;
}

export interface BillingLimitItem extends ResourceLimitValues {
  id: number;
  user_id: number;
  app_id: number;
  app_label: string;
  enabled: boolean;
  today: TodayUsageSnapshot;
  month: MonthUsageSnapshot;
  updated_at: string;
}

export interface ResourceLimitPreset {
  key: string;
  label: string;
  limits: ResourceLimitValues;
}

// 与平台标准资源限额表对齐的 6 档快捷预设（1 GB = 1024 MB；仅用于一键填表，保存前可任意调整）
export const RESOURCE_LIMIT_PRESETS: ResourceLimitPreset[] = [
  {
    key: 'free',
    label: '免费版',
    limits: {
      max_daily_gbs: 0,
      max_daily_invocations: 0,
      max_daily_egress_mb: 0,
      max_storage_mb: 0,
      max_monthly_gbs: 1000,
      max_monthly_invocations: 15000,
      max_monthly_fn_egress_mb: 1024,
      max_db_storage_mb: 2048,
      max_daily_ru: 500,
      max_daily_wu: 300,
      max_db_collections: 100,
      max_db_indexes: 400,
      max_cloud_storage_mb: 5120,
      max_monthly_storage_download_ops: 2000,
      max_monthly_storage_upload_ops: 1000,
      max_monthly_storage_egress_mb: 1024,
      max_static_storage_mb: 5120,
      max_monthly_static_egress_mb: 1024,
    },
  },
  {
    key: 'basic',
    label: '基础版',
    limits: {
      max_daily_gbs: 0,
      max_daily_invocations: 0,
      max_daily_egress_mb: 0,
      max_storage_mb: 0,
      max_monthly_gbs: 10000,
      max_monthly_invocations: 150000,
      max_monthly_fn_egress_mb: 1024,
      max_db_storage_mb: 2048,
      max_daily_ru: 50000,
      max_daily_wu: 30000,
      max_db_collections: 100,
      max_db_indexes: 400,
      max_cloud_storage_mb: 8192,
      max_monthly_storage_download_ops: 100000,
      max_monthly_storage_upload_ops: 50000,
      max_monthly_storage_egress_mb: 2048,
      max_static_storage_mb: 8192,
      max_monthly_static_egress_mb: 2048,
    },
  },
  {
    key: 'standard',
    label: '标准版',
    limits: {
      max_daily_gbs: 0,
      max_daily_invocations: 0,
      max_daily_egress_mb: 0,
      max_storage_mb: 0,
      max_monthly_gbs: 200000,
      max_monthly_invocations: 3000000,
      max_monthly_fn_egress_mb: 20480,
      max_db_storage_mb: 3072,
      max_daily_ru: 250000,
      max_daily_wu: 150000,
      max_db_collections: 100,
      max_db_indexes: 400,
      max_cloud_storage_mb: 10240,
      max_monthly_storage_download_ops: 2000000,
      max_monthly_storage_upload_ops: 1000000,
      max_monthly_storage_egress_mb: 10240,
      max_static_storage_mb: 10240,
      max_monthly_static_egress_mb: 10240,
    },
  },
  {
    key: 'pro',
    label: '专业版',
    limits: {
      max_daily_gbs: 0,
      max_daily_invocations: 0,
      max_daily_egress_mb: 0,
      max_storage_mb: 0,
      max_monthly_gbs: 400000,
      max_monthly_invocations: 6000000,
      max_monthly_fn_egress_mb: 40960,
      max_db_storage_mb: 5120,
      max_daily_ru: 500000,
      max_daily_wu: 300000,
      max_db_collections: 100,
      max_db_indexes: 400,
      max_cloud_storage_mb: 51200,
      max_monthly_storage_download_ops: 7500000,
      max_monthly_storage_upload_ops: 3000000,
      max_monthly_storage_egress_mb: 51200,
      max_static_storage_mb: 51200,
      max_monthly_static_egress_mb: 51200,
    },
  },
  {
    key: 'enterprise',
    label: '企业版',
    limits: {
      max_daily_gbs: 0,
      max_daily_invocations: 0,
      max_daily_egress_mb: 0,
      max_storage_mb: 0,
      max_monthly_gbs: 1500000,
      max_monthly_invocations: 24000000,
      max_monthly_fn_egress_mb: 163840,
      max_db_storage_mb: 10240,
      max_daily_ru: 1500000,
      max_daily_wu: 1000000,
      max_db_collections: 100,
      max_db_indexes: 400,
      max_cloud_storage_mb: 102400,
      max_monthly_storage_download_ops: 15000000,
      max_monthly_storage_upload_ops: 6000000,
      max_monthly_storage_egress_mb: 153600,
      max_static_storage_mb: 102400,
      max_monthly_static_egress_mb: 153600,
    },
  },
  {
    key: 'flagship',
    label: '旗舰版',
    limits: {
      max_daily_gbs: 0,
      max_daily_invocations: 0,
      max_daily_egress_mb: 0,
      max_storage_mb: 0,
      max_monthly_gbs: 4000000,
      max_monthly_invocations: 60000000,
      max_monthly_fn_egress_mb: 512000,
      max_db_storage_mb: 10240,
      max_daily_ru: 5000000,
      max_daily_wu: 3000000,
      max_db_collections: 100,
      max_db_indexes: 400,
      max_cloud_storage_mb: 512000,
      max_monthly_storage_download_ops: 37500000,
      max_monthly_storage_upload_ops: 15000000,
      max_monthly_storage_egress_mb: 512000,
      max_static_storage_mb: 512000,
      max_monthly_static_egress_mb: 512000,
    },
  },
];

export function emptyResourceLimitValues(): ResourceLimitValues {
  return {
    max_daily_gbs: 0,
    max_daily_invocations: 0,
    max_daily_egress_mb: 0,
    max_daily_ru: 0,
    max_daily_wu: 0,
    max_storage_mb: 0,
    max_monthly_gbs: 0,
    max_monthly_invocations: 0,
    max_monthly_fn_egress_mb: 0,
    max_db_storage_mb: 0,
    max_db_collections: 0,
    max_db_indexes: 0,
    max_cloud_storage_mb: 0,
    max_monthly_storage_download_ops: 0,
    max_monthly_storage_upload_ops: 0,
    max_monthly_storage_egress_mb: 0,
    max_static_storage_mb: 0,
    max_monthly_static_egress_mb: 0,
  };
}

export interface BillingUsageSeriesPoint {
  bucket: string;
  fn_invocations: number;
  fn_gbs: number;
  fn_idle_gbs: number;
  fn_egress_bytes: number;
  db_storage_bytes: number;
  db_ru: number;
  db_wu: number;
  cost_fn_micro: number;
  cost_db_micro: number;
  cost_total_micro: number;
}

export interface BillingUsageAppBreakdown {
  app_id: number;
  app_label: string;
  fn_invocations: number;
  fn_gbs: number;
  fn_idle_gbs: number;
  fn_egress_bytes: number;
  db_storage_bytes: number;
  db_ru: number;
  db_wu: number;
  cost_fn_micro: number;
  cost_db_micro: number;
  cost_total_micro: number;
}

export interface BillingUsageReport {
  granularity: string;
  start_date: string;
  end_date: string;
  total_cost_micro: number;
  cost_fn_micro: number;
  cost_db_micro: number;
  total_invocations: number;
  total_gbs: number;
  total_idle_gbs: number;
  total_egress_bytes: number;
  total_ru: number;
  total_wu: number;
  series: BillingUsageSeriesPoint[];
  apps: BillingUsageAppBreakdown[];
}

export interface BillingLedgerItem {
  id: number;
  user_id: number;
  entry_type: string;
  amount_micro: number;
  free_credit_delta_micro: number;
  balance_after_micro: number;
  free_credit_after_micro: number;
  ref_key: string;
  operator_user_id: number;
  remark: string;
  created_at: string;
}

export interface BillingTopUserCost {
  user_id: number;
  username: string;
  cost_total_micro: number;
  fn_invocations: number;
}

export interface BillingAdminOverview {
  days: number;
  total_cost_micro: number;
  cost_fn_micro: number;
  cost_db_micro: number;
  total_invocations: number;
  active_account_count: number;
  overdue_account_count: number;
  daily_series: BillingUsageSeriesPoint[];
  top_users: BillingTopUserCost[];
  top_apps: BillingUsageAppBreakdown[];
}

export interface BillingSettleResult {
  hour_bucket: string;
  settled_apps: number;
  settled_users: number;
  total_cost_micro: number;
  overdue_users: number;
  skipped_already: boolean;
}

export interface AppUsageLimits extends ResourceLimitValues {
  scope: 'app' | 'account' | 'none' | string;
  enabled: boolean;
}

export interface AppUsageOverview {
  app_id: number;
  period_start: string;
  period_end: string;
  today_date: string;
  fn_month_gbs: number;
  fn_month_idle_gbs: number;
  fn_month_invocations: number;
  fn_month_egress_bytes: number;
  fn_today_gbs: number;
  fn_today_invocations: number;
  fn_today_egress_bytes: number;
  db_storage_bytes: number;
  db_collections_count: number;
  db_indexes_count: number;
  db_today_ru: number;
  db_today_wu: number;
  db_month_ru: number;
  db_month_wu: number;
  storage_bytes: number;
  storage_file_count: number;
  storage_month_upload_ops: number;
  storage_month_download_ops: number;
  storage_month_egress_bytes: number;
  static_bytes: number;
  static_file_count: number;
  static_month_requests: number;
  static_month_egress_bytes: number;
  month_cost_micro: number;
  billing_enabled: boolean;
  limits: AppUsageLimits;
}

export const MICRO_PER_YUAN = 1_000_000;

export function formatMicroYuan(micro: number, decimals = 4): string {
  const val = (micro || 0) / MICRO_PER_YUAN;
  return `¥${val.toFixed(decimals)}`;
}

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(3)} GB`;
}

export function ledgerTypeLabel(t: string): string {
  switch (t) {
    case 'usage_charge':
      return '按量结算扣费';
    case 'admin_adjust':
      return '人工调账';
    case 'grant_credit':
      return '发放体验金';
    case 'credit_limit':
      return '调整信用额度';
    case 'recharge':
      return '余额充值';
    case 'plan_purchase':
      return '购买套餐';
    case 'plan_refund':
      return '套餐退费';
    default:
      return t;
  }
}

export function accountStatusText(status: string): string {
  switch (status) {
    case 'active':
      return '正常';
    case 'overdue':
      return '欠费停服';
    case 'frozen':
      return '已冻结';
    default:
      return status;
  }
}
