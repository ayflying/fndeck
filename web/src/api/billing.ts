import { requestApi } from '@/api/http';
import type {
  BillingAccountSummary,
  BillingAdminOverview,
  BillingConfig,
  BillingLedgerItem,
  BillingLimitItem,
  BillingPlanItem,
  BillingSettleResult,
  BillingUsageReport,
  PlanQuota,
  ResourceLimitValues,
  UserSubscriptionView,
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

export type SaveBillingLimitPayload = Partial<ResourceLimitValues> & {
  app_id: number;
  enabled: boolean;
};

export function saveBillingLimitApi(payload: SaveBillingLimitPayload) {
  return requestApi<{ limit: BillingLimitItem }>('/api/v1/billing/limits', {
    method: 'PUT',
    body: payload,
  });
}

export function getBillingPlansApi() {
  return requestApi<{ plans: BillingPlanItem[]; subscription: UserSubscriptionView | null }>(
    '/api/v1/billing/plans',
  );
}

export function subscribeBillingPlanApi(payload: {
  plan_id: number;
  overage_payg: boolean;
  auto_renew: boolean;
}) {
  return requestApi<{ subscription: UserSubscriptionView }>('/api/v1/billing/subscription', {
    method: 'POST',
    body: payload,
  });
}

export function updateBillingSubscriptionApi(payload: {
  overage_payg: boolean;
  auto_renew: boolean;
}) {
  return requestApi<{ subscription: UserSubscriptionView }>('/api/v1/billing/subscription', {
    method: 'PATCH',
    body: payload,
  });
}

export function cancelBillingSubscriptionApi() {
  return requestApi<{ refund_micro: number }>('/api/v1/billing/subscription', {
    method: 'DELETE',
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

export function listAdminBillingPlansApi() {
  return requestApi<{ items: BillingPlanItem[] }>('/api/v1/admin/billing/plans');
}

export type SaveAdminBillingPlanPayload = PlanQuota & {
  id: number;
  code: string;
  name: string;
  description: string;
  price_month_micro: number;
  sort_order: number;
  is_public: boolean;
  is_enabled: boolean;
};

export function saveAdminBillingPlanApi(payload: SaveAdminBillingPlanPayload) {
  return requestApi<{ plan: BillingPlanItem }>('/api/v1/admin/billing/plans', {
    method: 'POST',
    body: payload,
  });
}

export function assignAdminUserSubscriptionApi(
  userId: number,
  payload: {
    plan_id: number;
    duration_days: number;
    overage_payg: boolean;
    remark?: string;
  },
) {
  return requestApi<{ subscription: UserSubscriptionView | null }>(
    `/api/v1/admin/billing/accounts/${userId}/subscription`,
    {
      method: 'POST',
      body: payload,
    },
  );
}
