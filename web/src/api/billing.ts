import { requestApi } from '@/api/http';
import type {
  BillingAccountSummary,
  BillingAdminOverview,
  BillingConfig,
  BillingLedgerItem,
  BillingLimitItem,
  BillingSettleResult,
  BillingUsageReport,
} from '@/types/billing';

// ==================== 个人计费中心接口 ====================

export function getBillingAccountApi() {
  return requestApi<{ account: BillingAccountSummary; pricing: BillingConfig }>(
    '/api/v1/billing/account',
  );
}

export function getBillingUsageApi(params: { granularity?: 'hour' | 'day' | 'month'; days?: number } = {}) {
  const qs = new URLSearchParams();
  if (params.granularity) qs.set('granularity', params.granularity);
  if (params.days) qs.set('days', String(params.days));
  const suffix = qs.toString() ? `?${qs.toString()}` : '';
  return requestApi<{ report: BillingUsageReport }>(`/api/v1/billing/usage${suffix}`);
}

export function listBillingLedgerApi(limit = 30, offset = 0) {
  return requestApi<{ total: number; items: BillingLedgerItem[] }>(
    `/api/v1/billing/ledger?limit=${limit}&offset=${offset}`,
  );
}

export function listBillingLimitsApi() {
  return requestApi<{ items: BillingLimitItem[] }>('/api/v1/billing/limits');
}

export function saveBillingLimitApi(payload: {
  app_id: number;
  max_daily_gbs: number;
  max_daily_invocations: number;
  max_daily_egress_mb: number;
  max_daily_ru: number;
  max_daily_wu: number;
  max_storage_mb: number;
  enabled: boolean;
}) {
  return requestApi<{ limit: BillingLimitItem }>('/api/v1/billing/limits', {
    method: 'PUT',
    body: payload,
  });
}

// ==================== 平台超管计费管理接口 ====================

export function getAdminBillingConfigApi() {
  return requestApi<{ config: BillingConfig }>('/api/v1/admin/billing/config');
}

export function saveAdminBillingConfigApi(config: BillingConfig) {
  return requestApi<{ config: BillingConfig }>('/api/v1/admin/billing/config', {
    method: 'PUT',
    body: { config },
  });
}

export function getAdminBillingOverviewApi(days = 30) {
  return requestApi<{ overview: BillingAdminOverview }>(
    `/api/v1/admin/billing/overview?days=${days}`,
  );
}

export function listAdminBillingAccountsApi(keyword = '') {
  const suffix = keyword.trim() ? `?keyword=${encodeURIComponent(keyword.trim())}` : '';
  return requestApi<{ items: BillingAccountSummary[] }>(
    `/api/v1/admin/billing/accounts${suffix}`,
  );
}

export function adjustAdminBillingAccountApi(
  userId: number,
  payload: {
    entry_type: 'admin_adjust' | 'grant_credit' | 'credit_limit';
    amount_micro: number;
    status?: string;
    remark?: string;
  },
) {
  return requestApi<{ account: BillingAccountSummary }>(
    `/api/v1/admin/billing/accounts/${userId}/adjust`,
    {
      method: 'POST',
      body: payload,
    },
  );
}

export function triggerAdminBillingSettleApi(includeCurrent = false) {
  return requestApi<{ result: BillingSettleResult }>('/api/v1/admin/billing/settle-now', {
    method: 'POST',
    body: { include_current: includeCurrent },
  });
}
