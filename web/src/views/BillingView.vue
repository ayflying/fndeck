<script setup lang="ts">
import { onMounted, ref } from 'vue';
import { BarChart3, Receipt, RefreshCw, ShieldAlert, Wallet } from 'lucide-vue-next';
import {
  getBillingAccountApi,
  getBillingUsageApi,
  listBillingLedgerApi,
  listBillingLimitsApi,
  saveBillingLimitApi,
  type SaveBillingLimitPayload,
} from '@/api/billing';
import { listAppsApi } from '@/api/apps';
import type { AppItem } from '@/types/api';
import {
  accountStatusText,
  emptyResourceLimitValues,
  formatBytes,
  formatMicroYuan,
  ledgerTypeLabel,
  type BillingAccountSummary,
  type BillingConfig,
  type BillingLedgerItem,
  type BillingLimitItem,
  type BillingUsageReport,
  type HighestPlanCeiling,
  type ResourceLimitValues,
} from '@/types/billing';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';
import PageHeader from '@/components/ui/PageHeader.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import ResourceLimitModal from '@/components/billing/ResourceLimitModal.vue';
import UserPlanTab from '@/components/billing/UserPlanTab.vue';

const { currentWorkspace } = useSession();
const toast = useToast();

const activeTab = ref<'plans' | 'usage' | 'limits' | 'ledger'>('plans');
const loading = ref(false);

const account = ref<BillingAccountSummary | null>(null);
const pricing = ref<BillingConfig | null>(null);
const usageReport = ref<BillingUsageReport | null>(null);
const limits = ref<BillingLimitItem[]>([]);
const highestPlan = ref<HighestPlanCeiling | null>(null);
const ledger = ref<BillingLedgerItem[]>([]);
const ledgerTotal = ref(0);
const workspaceApps = ref<AppItem[]>([]);

const granularity = ref<'hour' | 'day' | 'month'>('day');
const days = ref(30);

// 资源上限配置弹框（复用通用四大类十四项组件）
const limitModalOpen = ref(false);
const savingLimit = ref(false);
const limitInitialAppId = ref(0);
const limitInitialEnabled = ref(true);
const limitInitialValues = ref<Partial<ResourceLimitValues>>(emptyResourceLimitValues());

async function loadAll() {
  loading.value = true;
  try {
    const [acctRes, usageRes, limitRes, ledgerRes] = await Promise.all([
      getBillingAccountApi(),
      getBillingUsageApi({ granularity: granularity.value, days: days.value }),
      listBillingLimitsApi(),
      listBillingLedgerApi(50, 0),
    ]);
    account.value = acctRes.account;
    pricing.value = acctRes.pricing;
    usageReport.value = usageRes.report;
    limits.value = limitRes.items || [];
    highestPlan.value = limitRes.highest_plan || null;
    ledger.value = ledgerRes.items || [];
    ledgerTotal.value = ledgerRes.total || 0;

    if (currentWorkspace.value) {
      const appRes = await listAppsApi(currentWorkspace.value).catch(() => ({ items: [] }));
      workspaceApps.value = appRes.items || [];
    }
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载个人计费数据失败');
  } finally {
    loading.value = false;
  }
}

async function reloadUsage() {
  try {
    const res = await getBillingUsageApi({ granularity: granularity.value, days: days.value });
    usageReport.value = res.report;
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '刷新用量账单失败');
  }
}

function openEditLimit(item: BillingLimitItem) {
  limitInitialAppId.value = item.app_id;
  limitInitialEnabled.value = item.enabled;
  limitInitialValues.value = { ...item };
  limitModalOpen.value = true;
}

function openNewAppLimit() {
  const firstApp = workspaceApps.value[0];
  limitInitialAppId.value = firstApp ? firstApp.id : 0;
  limitInitialEnabled.value = true;
  limitInitialValues.value = emptyResourceLimitValues();
  limitModalOpen.value = true;
}

async function submitLimit(payload: SaveBillingLimitPayload) {
  savingLimit.value = true;
  try {
    await saveBillingLimitApi(payload);
    limitModalOpen.value = false;
    toast.success('资源上限已保存并实时生效');
    const res = await listBillingLimitsApi();
    limits.value = res.items || [];
    highestPlan.value = res.highest_plan || highestPlan.value;
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存资源上限失败');
  } finally {
    savingLimit.value = false;
  }
}

function formatLimitMB(mb?: number, fallbackMB?: number): string {
  const val = mb && mb > 0 ? mb : fallbackMB || 0;
  if (!val || val <= 0) return '不限';
  const suffix = (!mb || mb <= 0) && fallbackMB ? '（默认）' : '';
  if (val >= 1024) return `${(val / 1024).toFixed(2).replace(/\.?0+$/, '')} GB${suffix}`;
  return `${val} MB${suffix}`;
}

function formatLimitCount(n?: number, fallback?: number): string {
  const val = n && n > 0 ? n : fallback || 0;
  if (!val || val <= 0) return '不限';
  const suffix = (!n || n <= 0) && fallback ? '（默认）' : '';
  if (val >= 10000) return `${(val / 10000).toFixed(2).replace(/\.?0+$/, '')}万${suffix}`;
  return `${val.toLocaleString('zh-CN')}${suffix}`;
}

function statusValue(st?: string): string {
  return st || 'disabled';
}

onMounted(() => {
  void loadAll();
});
</script>

<template>
  <div class="space-y-5">
    <PageHeader
      title="计费与按量账单"
      subtitle="按个人账号统一结算，每小时自动出账；可自定义每日资源上限防止意外刷费。"
    >
      <template #actions>
        <button type="button" class="deck-btn" :disabled="loading" @click="loadAll">
          <RefreshCw class="size-4" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
      </template>
    </PageHeader>

    <!-- 顶部个人账户指标卡 -->
    <div v-if="account" class="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-4">
      <div class="deck-card p-4 space-y-1.5">
        <div class="flex items-center justify-between text-xs" style="color: var(--text-muted)">
          <span>当前可用总额度</span>
          <Wallet class="size-4" />
        </div>
        <div class="text-2xl font-bold tracking-tight">
          {{ formatMicroYuan(account.available_micro, 4) }}
        </div>
        <div class="text-xs" style="color: var(--text-muted)">
          余额 {{ formatMicroYuan(account.balance_micro, 4) }} · 体验金
          {{ formatMicroYuan(account.free_credit_micro, 4) }} · 信用额
          {{ formatMicroYuan(account.credit_limit_micro, 2) }}
        </div>
      </div>

      <div class="deck-card p-4 space-y-1.5">
        <div class="flex items-center justify-between text-xs" style="color: var(--text-muted)">
          <span>本月已出账消费</span>
          <Receipt class="size-4" />
        </div>
        <div class="text-2xl font-bold tracking-tight">
          {{ formatMicroYuan(account.month_consumed_micro, 4) }}
        </div>
        <div class="text-xs" style="color: var(--text-muted)">
          历史累计消费 {{ formatMicroYuan(account.total_consumed_micro, 4) }}
        </div>
      </div>

      <div class="deck-card p-4 space-y-1.5">
        <div class="flex items-center justify-between text-xs" style="color: var(--text-muted)">
          <span>当前小时实时预估</span>
          <BarChart3 class="size-4" />
        </div>
        <div class="text-2xl font-bold tracking-tight">
          {{ formatMicroYuan(account.current_hour_est_micro, 4) }}
        </div>
        <div class="text-xs" style="color: var(--text-muted)">
          整点过后自动汇总入账并扣减
        </div>
      </div>

      <div class="deck-card p-4 space-y-1.5">
        <div class="flex items-center justify-between text-xs" style="color: var(--text-muted)">
          <span>计费状态与模式</span>
          <ShieldAlert class="size-4" />
        </div>
        <div class="flex items-center gap-2 pt-1">
          <StatusBadge :value="statusValue(account.status)" :label="accountStatusText(account.status)" />
          <span class="text-xs px-2 py-0.5 rounded border" style="border-color: var(--border-line)">
            {{ account.enforce_mode === 'enforce' ? '欠费自动停服' : '纯记账模式' }}
          </span>
        </div>
        <div class="text-xs" style="color: var(--text-muted)">
          <span>{{ account.billing_enabled ? '应用级套餐计费已开启（超额按单应用开关决定按量或拦截）' : '平台当前暂停计费' }}</span>
        </div>
      </div>
    </div>

    <!-- 当前生效按量单价速览 -->
    <div
      v-if="pricing"
      class="deck-card px-4 py-3 text-xs flex flex-wrap items-center gap-x-5 gap-y-1.5"
      style="color: var(--text-muted)"
    >
      <span class="font-medium" style="color: var(--text-main)">当前参考单价：</span>
      <span>函数资源 ¥{{ pricing.fn_gbs_price_yuan }}/GBs</span>
      <span>函数调用 ¥{{ pricing.fn_invoc_price_per_10k_yuan }}/万次</span>
      <span>函数出网 ¥{{ pricing.fn_egress_price_per_gb_yuan }}/GB</span>
      <span>数据库容量 ¥{{ pricing.db_storage_price_gb_day }}/GB·天</span>
      <span>读操作 ¥{{ pricing.db_ru_price_per_10k_yuan }}/万RU</span>
      <span>写操作 ¥{{ pricing.db_wu_price_per_10k_yuan }}/万WU</span>
      <span>云存储容量 ¥{{ pricing.storage_price_gb_day }}/GB·天</span>
      <span>存储上传/下载 ¥{{ pricing.storage_upload_price_per_10k_yuan }}/¥{{ pricing.storage_download_price_per_10k_yuan }}/万次</span>
      <span>存储出网 ¥{{ pricing.storage_egress_price_per_gb_yuan }}/GB</span>
      <span>静态托管容量 ¥{{ pricing.static_price_gb_day }}/GB·天</span>
      <span>托管流量 ¥{{ pricing.static_egress_price_per_gb_yuan }}/GB</span>
    </div>

    <!-- Tab 栏 -->
    <div class="flex flex-wrap items-center justify-between gap-3 border-b pb-2" style="border-color: var(--border-line)">
      <div class="flex flex-wrap items-center gap-2">
        <button
          type="button"
          class="deck-btn deck-btn-sm"
          :class="{ 'deck-btn-primary': activeTab === 'plans' }"
          @click="activeTab = 'plans'"
        >
          应用套餐
        </button>
        <button
          type="button"
          class="deck-btn deck-btn-sm"
          :class="{ 'deck-btn-primary': activeTab === 'usage' }"
          @click="activeTab = 'usage'"
        >
          用量与账单明细
        </button>
        <button
          type="button"
          class="deck-btn deck-btn-sm"
          :class="{ 'deck-btn-primary': activeTab === 'limits' }"
          @click="activeTab = 'limits'"
        >
          资源上限（防刷）
        </button>
        <button
          type="button"
          class="deck-btn deck-btn-sm"
          :class="{ 'deck-btn-primary': activeTab === 'ledger' }"
          @click="activeTab = 'ledger'"
        >
          资金流水 ({{ ledgerTotal }})
        </button>
      </div>

      <div v-if="activeTab === 'usage'" class="flex items-center gap-2">
        <select v-model="granularity" class="deck-select !w-auto !py-1 text-xs" @change="reloadUsage">
          <option value="hour">按小时</option>
          <option value="day">按天</option>
          <option value="month">按月</option>
        </select>
        <select v-model.number="days" class="deck-select !w-auto !py-1 text-xs" @change="reloadUsage">
          <option :value="2">近 2 天</option>
          <option :value="7">近 7 天</option>
          <option :value="30">近 30 天</option>
          <option :value="90">近 90 天</option>
        </select>
      </div>
      <div v-else-if="activeTab === 'limits'">
        <button type="button" class="deck-btn deck-btn-sm deck-btn-primary" @click="openNewAppLimit">
          新增/配置应用上限
        </button>
      </div>
    </div>

    <!-- Tab 0: 我的包月套餐 -->
    <UserPlanTab v-if="activeTab === 'plans'" @changed="loadAll" />

    <!-- Tab 1: 用量与账单明细 -->
    <div v-else-if="activeTab === 'usage'" class="space-y-4">
      <div class="deck-card p-4">
        <div class="flex items-center justify-between mb-3">
          <h3 class="text-sm font-semibold">分应用消费明细</h3>
          <span v-if="usageReport" class="text-xs" style="color: var(--text-muted)">
            区间总计：{{ formatMicroYuan(usageReport.total_cost_micro, 4) }}（云函数
            {{ formatMicroYuan(usageReport.cost_fn_micro, 4) }} / 数据层
            {{ formatMicroYuan(usageReport.cost_db_micro, 4) }}）
          </span>
        </div>
        <div v-if="usageReport && usageReport.apps.length > 0" class="overflow-x-auto">
          <table class="deck-table w-full text-xs">
            <thead>
              <tr>
                <th>应用</th>
                <th class="text-right">调用次数</th>
                <th class="text-right">活跃 GBs</th>
                <th class="text-right">常驻 GBs</th>
                <th class="text-right">出网流量</th>
                <th class="text-right">存储峰值</th>
                <th class="text-right">RU / WU</th>
                <th class="text-right">合计费用</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="row in usageReport.apps" :key="row.app_id">
                <td class="font-medium">{{ row.app_label }}</td>
                <td class="text-right">{{ row.fn_invocations }}</td>
                <td class="text-right">{{ row.fn_gbs.toFixed(3) }}</td>
                <td class="text-right">{{ row.fn_idle_gbs.toFixed(2) }}</td>
                <td class="text-right">{{ formatBytes(row.fn_egress_bytes) }}</td>
                <td class="text-right">{{ formatBytes(row.db_storage_bytes) }}</td>
                <td class="text-right">{{ row.db_ru }} / {{ row.db_wu }}</td>
                <td class="text-right font-semibold">{{ formatMicroYuan(row.cost_total_micro, 4) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <EmptyState v-else title="暂无已出账的应用消费明细" description="每小时整点过后会自动汇总出账。" />
      </div>

      <div class="deck-card p-4">
        <h3 class="text-sm font-semibold mb-3">时间周期汇总趋势</h3>
        <div v-if="usageReport && usageReport.series.length > 0" class="overflow-x-auto">
          <table class="deck-table w-full text-xs">
            <thead>
              <tr>
                <th>时间段</th>
                <th class="text-right">调用次数</th>
                <th class="text-right">活跃 GBs</th>
                <th class="text-right">出网流量</th>
                <th class="text-right">RU / WU</th>
                <th class="text-right">函数费用</th>
                <th class="text-right">数据费用</th>
                <th class="text-right">小计</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="pt in usageReport.series" :key="pt.bucket">
                <td class="font-mono">{{ pt.bucket }}</td>
                <td class="text-right">{{ pt.fn_invocations }}</td>
                <td class="text-right">{{ pt.fn_gbs.toFixed(3) }}</td>
                <td class="text-right">{{ formatBytes(pt.fn_egress_bytes) }}</td>
                <td class="text-right">{{ pt.db_ru }} / {{ pt.db_wu }}</td>
                <td class="text-right">{{ formatMicroYuan(pt.cost_fn_micro, 4) }}</td>
                <td class="text-right">{{ formatMicroYuan(pt.cost_db_micro, 4) }}</td>
                <td class="text-right font-semibold">{{ formatMicroYuan(pt.cost_total_micro, 4) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <EmptyState v-else title="当前时间窗暂无出账周期记录" />
      </div>
    </div>

    <!-- Tab 2: 资源上限（防刷） -->
    <div v-else-if="activeTab === 'limits'" class="deck-card p-4 space-y-3">
      <div
        v-if="highestPlan"
        class="rounded-lg border px-3 py-2 text-xs"
        style="border-color: var(--border-line); background: var(--bg-subtle); color: var(--text-muted)"
      >
        默认防刷资源上限与平台最高套餐「<strong style="color: var(--text-primary)">{{ highestPlan.plan_name }}</strong>」一致；自定义规则中填 0 或未配置的维度自动沿用最高套餐上限。
      </div>
      <div class="overflow-x-auto">
        <table class="deck-table w-full text-xs">
          <thead>
            <tr>
              <th>作用范围</th>
              <th>状态</th>
              <th>云函数（本月已用 / 上限）</th>
              <th>云数据库（今日 RU·WU / 容量 / 对象）</th>
              <th>云存储（容量 / 本月读写与流量）</th>
              <th>前端托管（容量 / 本月流量）</th>
              <th class="text-right">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="item in limits" :key="item.app_id">
              <td class="font-medium">{{ item.app_label }}</td>
              <td>
                <StatusBadge :value="item.enabled ? 'enabled' : 'disabled'" :label="item.enabled ? '启用' : '停用'" />
              </td>
              <td class="space-y-0.5 font-mono-num">
                <div>GBs: {{ (item.month?.fn_gbs || 0).toFixed(2) }} / {{ formatLimitCount(item.max_monthly_gbs, highestPlan?.quota.quota_monthly_gbs) }}</div>
                <div>调用: {{ formatLimitCount(item.month?.fn_invocations || 0) }} / {{ formatLimitCount(item.max_monthly_invocations, highestPlan?.quota.quota_monthly_invocations) }}</div>
                <div>出网: {{ formatBytes(item.month?.fn_egress_bytes || 0) }} / {{ formatLimitMB(item.max_monthly_fn_egress_mb, highestPlan?.quota.quota_monthly_fn_egress_mb) }}</div>
              </td>
              <td class="space-y-0.5 font-mono-num">
                <div>容量: {{ formatBytes(item.month?.db_storage_bytes || 0) }} / {{ formatLimitMB(item.max_db_storage_mb || item.max_storage_mb, highestPlan?.quota.quota_db_storage_mb) }}</div>
                <div>日 RU/WU: {{ item.today.db_ru }}/{{ formatLimitCount(item.max_daily_ru, highestPlan?.quota.quota_daily_ru) }} · {{ item.today.db_wu }}/{{ formatLimitCount(item.max_daily_wu, highestPlan?.quota.quota_daily_wu) }}</div>
                <div>集合/索引: {{ item.month?.db_collections || 0 }}/{{ formatLimitCount(item.max_db_collections, highestPlan?.quota.quota_db_collections) }} · {{ item.month?.db_indexes || 0 }}/{{ formatLimitCount(item.max_db_indexes, highestPlan?.quota.quota_db_indexes) }}</div>
              </td>
              <td class="space-y-0.5 font-mono-num">
                <div>容量: {{ formatBytes(item.month?.storage_bytes || 0) }} / {{ formatLimitMB(item.max_cloud_storage_mb, highestPlan?.quota.quota_cloud_storage_mb) }}</div>
                <div>上/下: {{ item.month?.storage_upload_ops || 0 }}/{{ formatLimitCount(item.max_monthly_storage_upload_ops, highestPlan?.quota.quota_monthly_storage_upload_ops) }} · {{ item.month?.storage_download_ops || 0 }}/{{ formatLimitCount(item.max_monthly_storage_download_ops, highestPlan?.quota.quota_monthly_storage_download_ops) }}</div>
                <div>出网: {{ formatBytes(item.month?.storage_egress_bytes || 0) }} / {{ formatLimitMB(item.max_monthly_storage_egress_mb, highestPlan?.quota.quota_monthly_storage_egress_mb) }}</div>
              </td>
              <td class="space-y-0.5 font-mono-num">
                <div>容量: {{ formatBytes(item.month?.static_bytes || 0) }} / {{ formatLimitMB(item.max_static_storage_mb, highestPlan?.quota.quota_static_storage_mb) }}</div>
                <div>流量: {{ formatBytes(item.month?.static_egress_bytes || 0) }} / {{ formatLimitMB(item.max_monthly_static_egress_mb, highestPlan?.quota.quota_monthly_static_egress_mb) }}</div>
              </td>
              <td class="text-right">
                <button type="button" class="deck-btn deck-btn-sm" @click="openEditLimit(item)">
                  编辑上限
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Tab 3: 资金流水 -->
    <div v-else class="deck-card p-4">
      <div v-if="ledger.length > 0" class="overflow-x-auto">
        <table class="deck-table w-full text-xs">
          <thead>
            <tr>
              <th>入账时间</th>
              <th>类型</th>
              <th class="text-right">余额变动</th>
              <th class="text-right">体验金变动</th>
              <th class="text-right">变动后余额</th>
              <th class="text-right">变动后体验金</th>
              <th>说明</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in ledger" :key="row.id">
              <td class="font-mono">{{ row.created_at }}</td>
              <td>{{ ledgerTypeLabel(row.entry_type) }}</td>
              <td class="text-right font-mono">{{ formatMicroYuan(row.amount_micro, 4) }}</td>
              <td class="text-right font-mono">{{ formatMicroYuan(row.free_credit_delta_micro, 4) }}</td>
              <td class="text-right font-mono">{{ formatMicroYuan(row.balance_after_micro, 4) }}</td>
              <td class="text-right font-mono">{{ formatMicroYuan(row.free_credit_after_micro, 4) }}</td>
              <td>{{ row.remark }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <EmptyState v-else title="暂无资金变动流水" />
    </div>

    <!-- 编辑资源上限弹框（四大类十四项） -->
    <ResourceLimitModal
      :open="limitModalOpen"
      :saving="savingLimit"
      :show-scope-selector="true"
      :apps="workspaceApps"
      :highest-plan="highestPlan"
      :initial-app-id="limitInitialAppId"
      :initial-enabled="limitInitialEnabled"
      :initial-values="limitInitialValues"
      @close="limitModalOpen = false"
      @submit="submitLimit"
    />
  </div>
</template>
