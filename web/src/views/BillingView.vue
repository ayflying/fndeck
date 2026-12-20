<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue';
import { BarChart3, Receipt, RefreshCw, ShieldAlert, Wallet } from 'lucide-vue-next';
import {
  getBillingAccountApi,
  getBillingUsageApi,
  listBillingLedgerApi,
  listBillingLimitsApi,
  saveBillingLimitApi,
} from '@/api/billing';
import { listAppsApi } from '@/api/apps';
import type { AppItem } from '@/types/api';
import {
  accountStatusText,
  formatBytes,
  formatMicroYuan,
  ledgerTypeLabel,
  type BillingAccountSummary,
  type BillingConfig,
  type BillingLedgerItem,
  type BillingLimitItem,
  type BillingUsageReport,
} from '@/types/billing';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';
import PageHeader from '@/components/ui/PageHeader.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';

const { currentWorkspace } = useSession();
const toast = useToast();

const activeTab = ref<'usage' | 'limits' | 'ledger'>('usage');
const loading = ref(false);

const account = ref<BillingAccountSummary | null>(null);
const pricing = ref<BillingConfig | null>(null);
const usageReport = ref<BillingUsageReport | null>(null);
const limits = ref<BillingLimitItem[]>([]);
const ledger = ref<BillingLedgerItem[]>([]);
const ledgerTotal = ref(0);
const workspaceApps = ref<AppItem[]>([]);

const granularity = ref<'hour' | 'day' | 'month'>('day');
const days = ref(30);

// 编辑每日资源上限弹框
const limitModalOpen = ref(false);
const savingLimit = ref(false);
const limitForm = reactive({
  app_id: 0,
  app_label: '个人账号全局上限',
  max_daily_gbs: 0,
  max_daily_invocations: 0,
  max_daily_egress_mb: 0,
  max_daily_ru: 0,
  max_daily_wu: 0,
  max_storage_mb: 0,
  enabled: true,
});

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
  limitForm.app_id = item.app_id;
  limitForm.app_label = item.app_label;
  limitForm.max_daily_gbs = item.max_daily_gbs;
  limitForm.max_daily_invocations = item.max_daily_invocations;
  limitForm.max_daily_egress_mb = item.max_daily_egress_mb;
  limitForm.max_daily_ru = item.max_daily_ru;
  limitForm.max_daily_wu = item.max_daily_wu;
  limitForm.max_storage_mb = item.max_storage_mb;
  limitForm.enabled = item.enabled;
  limitModalOpen.value = true;
}

function openNewAppLimit() {
  const firstApp = workspaceApps.value[0];
  limitForm.app_id = firstApp ? firstApp.id : 0;
  limitForm.app_label = firstApp ? firstApp.slug : '个人账号全局上限';
  limitForm.max_daily_gbs = 0;
  limitForm.max_daily_invocations = 0;
  limitForm.max_daily_egress_mb = 0;
  limitForm.max_daily_ru = 0;
  limitForm.max_daily_wu = 0;
  limitForm.max_storage_mb = 0;
  limitForm.enabled = true;
  limitModalOpen.value = true;
}

async function submitLimit() {
  savingLimit.value = true;
  try {
    await saveBillingLimitApi({
      app_id: Number(limitForm.app_id) || 0,
      max_daily_gbs: Number(limitForm.max_daily_gbs) || 0,
      max_daily_invocations: Number(limitForm.max_daily_invocations) || 0,
      max_daily_egress_mb: Number(limitForm.max_daily_egress_mb) || 0,
      max_daily_ru: Number(limitForm.max_daily_ru) || 0,
      max_daily_wu: Number(limitForm.max_daily_wu) || 0,
      max_storage_mb: Number(limitForm.max_storage_mb) || 0,
      enabled: limitForm.enabled,
    });
    limitModalOpen.value = false;
    toast.success('每日资源上限已保存并实时生效');
    const res = await listBillingLimitsApi();
    limits.value = res.items || [];
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存每日资源上限失败');
  } finally {
    savingLimit.value = false;
  }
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
          {{ account.billing_enabled ? '按量计费已开启' : '平台当前暂停计费' }}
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
      <span>常驻保活 ¥{{ pricing.fn_idle_gbs_price_yuan }}/GBs</span>
      <span>调用次数 ¥{{ pricing.fn_invoc_price_per_10k_yuan }}/万次</span>
      <span>出网流量 ¥{{ pricing.fn_egress_price_per_gb_yuan }}/GB</span>
      <span>数据容量 ¥{{ pricing.db_storage_price_gb_day }}/GB·天</span>
      <span>读操作 ¥{{ pricing.db_ru_price_per_10k_yuan }}/万RU</span>
      <span>写操作 ¥{{ pricing.db_wu_price_per_10k_yuan }}/万WU</span>
    </div>

    <!-- Tab 栏 -->
    <div class="flex flex-wrap items-center justify-between gap-3 border-b pb-2" style="border-color: var(--border-line)">
      <div class="flex items-center gap-2">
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
          每日资源上限（防刷）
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

    <!-- Tab 1: 用量与账单明细 -->
    <div v-if="activeTab === 'usage'" class="space-y-4">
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

    <!-- Tab 2: 每日资源上限 -->
    <div v-else-if="activeTab === 'limits'" class="deck-card p-4">
      <div class="overflow-x-auto">
        <table class="deck-table w-full text-xs">
          <thead>
            <tr>
              <th>作用范围</th>
              <th>状态</th>
              <th>今日调用 / 上限</th>
              <th>今日 GBs / 上限</th>
              <th>今日流量 / 上限</th>
              <th>今日 RU / 上限</th>
              <th>今日 WU / 上限</th>
              <th>存储 / 上限</th>
              <th class="text-right">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="item in limits" :key="item.app_id">
              <td class="font-medium">{{ item.app_label }}</td>
              <td>
                <StatusBadge :value="item.enabled ? 'enabled' : 'disabled'" :label="item.enabled ? '启用' : '停用'" />
              </td>
              <td>{{ item.today.fn_invocations }} / {{ item.max_daily_invocations || '不限' }}</td>
              <td>{{ item.today.fn_gbs.toFixed(2) }} / {{ item.max_daily_gbs || '不限' }}</td>
              <td>
                {{ formatBytes(item.today.fn_egress_bytes) }} /
                {{ item.max_daily_egress_mb ? `${item.max_daily_egress_mb} MB` : '不限' }}
              </td>
              <td>{{ item.today.db_ru }} / {{ item.max_daily_ru || '不限' }}</td>
              <td>{{ item.today.db_wu }} / {{ item.max_daily_wu || '不限' }}</td>
              <td>
                {{ formatBytes(item.today.db_storage_bytes) }} /
                {{ item.max_storage_mb ? `${item.max_storage_mb} MB` : '不限' }}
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

    <!-- 编辑每日上限弹框 -->
    <BaseModal
      :open="limitModalOpen"
      title="配置每日资源上限（0 表示不限）"
      @close="limitModalOpen = false"
    >
      <div class="space-y-3">
        <FormField label="作用对象">
          <select v-model.number="limitForm.app_id" class="deck-select">
            <option :value="0">个人账号全局上限</option>
            <option v-for="app in workspaceApps" :key="app.id" :value="app.id">
              应用：{{ app.slug }} (#{{ app.id }})
            </option>
          </select>
        </FormField>

        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <FormField label="每日最大调用次数">
            <input v-model.number="limitForm.max_daily_invocations" type="number" min="0" class="deck-input" />
          </FormField>
          <FormField label="每日最大资源量（GBs）">
            <input v-model.number="limitForm.max_daily_gbs" type="number" min="0" step="0.1" class="deck-input" />
          </FormField>
          <FormField label="每日最大出网流量（MB）">
            <input v-model.number="limitForm.max_daily_egress_mb" type="number" min="0" class="deck-input" />
          </FormField>
          <FormField label="每日最大读操作（RU）">
            <input v-model.number="limitForm.max_daily_ru" type="number" min="0" class="deck-input" />
          </FormField>
          <FormField label="每日最大写操作（WU）">
            <input v-model.number="limitForm.max_daily_wu" type="number" min="0" class="deck-input" />
          </FormField>
          <FormField label="最大累计存储容量（MB）">
            <input v-model.number="limitForm.max_storage_mb" type="number" min="0" class="deck-input" />
          </FormField>
        </div>

        <label class="flex items-center gap-2 text-sm cursor-pointer">
          <input v-model="limitForm.enabled" type="checkbox" />
          <span>启用此防刷上限拦截（触及阈值自动返回 HTTP 429）</span>
        </label>
      </div>

      <template #footer>
        <button type="button" class="deck-btn" @click="limitModalOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="savingLimit" @click="submitLimit">
          {{ savingLimit ? '保存中...' : '保存并生效' }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>
