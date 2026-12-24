<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue';
import { Coins, Play, RefreshCw, Save, Search, Sliders } from 'lucide-vue-next';
import {
  adjustAdminBillingAccountApi,
  assignAdminAppSubscriptionApi,
  getAdminBillingConfigApi,
  getAdminBillingOverviewApi,
  listAdminAppSubscriptionsApi,
  listAdminBillingAccountsApi,
  listAdminBillingPlansApi,
  saveAdminBillingConfigApi,
  triggerAdminBillingSettleApi,
} from '@/api/billing';
import { listNodesApi } from '@/api/nodes';
import type { NodePoolItem } from '@/types/api';
import {
  MICRO_PER_YUAN,
  accountStatusText,
  formatMicroYuan,
  type AppSubscriptionView,
  type BillingAccountSummary,
  type BillingAdminOverview,
  type BillingConfig,
  type BillingPlanItem,
} from '@/types/billing';
import { useToast } from '@/composables/useToast';
import PageHeader from '@/components/ui/PageHeader.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';
import AdminPlanManager from '@/components/billing/AdminPlanManager.vue';

const toast = useToast();

const activeTab = ref<'overview' | 'accounts' | 'app_plans' | 'plans' | 'pricing'>('overview');
const loading = ref(false);
const savingCfg = ref(false);
const settling = ref(false);

const overview = ref<BillingAdminOverview | null>(null);
const accounts = ref<BillingAccountSummary[]>([]);
const appSubs = ref<AppSubscriptionView[]>([]);
const planOptions = ref<BillingPlanItem[]>([]);
const keyword = ref('');
const appSubKeyword = ref('');
const pools = ref<NodePoolItem[]>([]);

const cfgForm = reactive<BillingConfig>({
  enabled: true,
  enforce_mode: 'record_only',
  initial_free_credit_micro: 0,
  min_hourly_gbs: 0,
  fn_vcpu_sec_price_yuan: 0.000048,
  fn_idle_vcpu_sec_price_yuan: 0.000005,
  fn_gbs_price_yuan: 0.000016,
  fn_idle_gbs_price_yuan: 0.000002,
  fn_invoc_price_per_10k_yuan: 0.0133,
  fn_egress_price_per_gb_yuan: 0.8,
  db_storage_price_gb_day: 0.07,
  db_ru_price_per_10k_yuan: 0.015,
  db_wu_price_per_10k_yuan: 0.05,
  storage_price_gb_day: 0.0043,
  storage_download_price_per_10k_yuan: 0.01,
  storage_upload_price_per_10k_yuan: 0.01,
  storage_egress_price_per_gb_yuan: 0.18,
  static_price_gb_day: 0.0043,
  static_egress_price_per_gb_yuan: 0.18,
  pool_multipliers: {},
});
const initialFreeYuan = ref(0);

// 人工调账弹框
const adjustOpen = ref(false);
const adjusting = ref(false);
const adjustTarget = ref<BillingAccountSummary | null>(null);
const adjustForm = reactive({
  entry_type: 'admin_adjust' as 'admin_adjust' | 'grant_credit' | 'credit_limit',
  amount_yuan: 10,
  status: '',
  remark: '',
});

// 人工分配应用套餐弹框
const assignOpen = ref(false);
const assigning = ref(false);
const assignTarget = ref<AppSubscriptionView | null>(null);
const assignForm = reactive({
  plan_id: 0,
  duration_days: 30,
  overage_payg: false,
  remark: '',
});

async function loadAll() {
  loading.value = true;
  try {
    const [ovRes, acctRes, appSubRes, cfgRes, nodeRes, planRes] = await Promise.all([
      getAdminBillingOverviewApi(30),
      listAdminBillingAccountsApi(keyword.value),
      listAdminAppSubscriptionsApi(appSubKeyword.value).catch(() => ({ items: [] })),
      getAdminBillingConfigApi(),
      listNodesApi(),
      listAdminBillingPlansApi().catch(() => ({ items: [] })),
    ]);
    overview.value = ovRes.overview;
    accounts.value = acctRes.items || [];
    appSubs.value = appSubRes.items || [];
    pools.value = nodeRes.pools || [];
    planOptions.value = planRes.items || [];
    applyConfig(cfgRes.config);
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载平台计费管理数据失败');
  } finally {
    loading.value = false;
  }
}

function applyConfig(cfg: BillingConfig) {
  Object.assign(cfgForm, cfg);
  cfgForm.pool_multipliers = { ...(cfg.pool_multipliers || {}) };
  for (const p of pools.value) {
    const k = String(p.id);
    if (cfgForm.pool_multipliers[k] === undefined) {
      cfgForm.pool_multipliers[k] = 1.0;
    }
  }
  initialFreeYuan.value = Number(((cfg.initial_free_credit_micro || 0) / MICRO_PER_YUAN).toFixed(4));
}

async function searchAccounts() {
  try {
    const res = await listAdminBillingAccountsApi(keyword.value);
    accounts.value = res.items || [];
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '筛选计费账户失败');
  }
}

async function savePricingConfig() {
  savingCfg.value = true;
  try {
    const payload: BillingConfig = {
      ...cfgForm,
      initial_free_credit_micro: Math.round((Number(initialFreeYuan.value) || 0) * MICRO_PER_YUAN),
      pool_multipliers: { ...cfgForm.pool_multipliers },
    };
    const res = await saveAdminBillingConfigApi(payload);
    applyConfig(res.config);
    toast.success('按量计费全局定价与欠费策略已保存并热生效');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存计费配置失败');
  } finally {
    savingCfg.value = false;
  }
}

function openAdjust(acct: BillingAccountSummary) {
  adjustTarget.value = acct;
  adjustForm.entry_type = 'admin_adjust';
  adjustForm.amount_yuan = 10;
  adjustForm.status = '';
  adjustForm.remark = '';
  adjustOpen.value = true;
}

async function submitAdjust() {
  if (!adjustTarget.value) return;
  adjusting.value = true;
  try {
    const amountMicro = Math.round((Number(adjustForm.amount_yuan) || 0) * MICRO_PER_YUAN);
    await adjustAdminBillingAccountApi(adjustTarget.value.user_id, {
      entry_type: adjustForm.entry_type,
      amount_micro: amountMicro,
      status: adjustForm.status || undefined,
      remark: adjustForm.remark.trim() || undefined,
    });
    adjustOpen.value = false;
    toast.success(`已为 ${adjustTarget.value.username} 完成调账入账`);
    await searchAccounts();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '人工调账失败');
  } finally {
    adjusting.value = false;
  }
}

async function searchAppSubs() {
  try {
    const res = await listAdminAppSubscriptionsApi(appSubKeyword.value);
    appSubs.value = res.items || [];
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '筛选应用套餐列表失败');
  }
}

function openAssignPlan(sub: AppSubscriptionView) {
  assignTarget.value = sub;
  assignForm.plan_id = sub.plan_id || (planOptions.value[0]?.id ?? 0);
  assignForm.duration_days = 30;
  assignForm.overage_payg = sub.overage_payg;
  assignForm.remark = '';
  assignOpen.value = true;
}

async function submitAssignPlan() {
  if (!assignTarget.value) return;
  if (!assignForm.plan_id || assignForm.plan_id <= 0) {
    toast.error('必须为应用选择一个有效套餐');
    return;
  }
  assigning.value = true;
  try {
    await assignAdminAppSubscriptionApi(assignTarget.value.app_id, {
      plan_id: Number(assignForm.plan_id),
      duration_days: Number(assignForm.duration_days) || 30,
      overage_payg: assignForm.overage_payg,
      remark: assignForm.remark.trim() || undefined,
    });
    assignOpen.value = false;
    toast.success(`已更新应用 ${assignTarget.value.app_label} 的包月套餐`);
    await searchAppSubs();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '分配应用套餐失败');
  } finally {
    assigning.value = false;
  }
}

async function runSettle(includeCurrent: boolean) {
  settling.value = true;
  try {
    const res = await triggerAdminBillingSettleApi(includeCurrent);
    const r = res.result;
    if (r.skipped_already) {
      toast.info(`目标小时 ${r.hour_bucket} 正在结算中，已跳过重复执行`);
    } else {
      toast.success(
        `结算完成（${r.hour_bucket}）：处理 ${r.settled_apps} 个应用、${r.settled_users} 位用户，出账 ${formatMicroYuan(r.total_cost_micro, 4)}`,
      );
    }
    await loadAll();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '手动触发结算失败');
  } finally {
    settling.value = false;
  }
}

function statusValue(st: string): string {
  return st || 'disabled';
}

onMounted(() => {
  void loadAll();
});
</script>

<template>
  <div class="space-y-5">
    <PageHeader
      title="平台计费管理"
      subtitle="配置全局按量计费单价与节点池倍率、查看全平台消费总览、管理个人账户调账与手动出账。"
    >
      <template #actions>
        <button type="button" class="deck-btn" :disabled="settling" @click="runSettle(false)">
          <Play class="size-4" />
          结算上一小时
        </button>
        <button type="button" class="deck-btn" :disabled="settling" @click="runSettle(true)">
          <Play class="size-4" />
          立即结算当前小时
        </button>
        <button type="button" class="deck-btn" :disabled="loading" @click="loadAll">
          <RefreshCw class="size-4" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
      </template>
    </PageHeader>

    <!-- Tab 栏 -->
    <div class="flex flex-wrap items-center gap-2 border-b pb-2" style="border-color: var(--border-line)">
      <button
        type="button"
        class="deck-btn deck-btn-sm"
        :class="{ 'deck-btn-primary': activeTab === 'overview' }"
        @click="activeTab = 'overview'"
      >
        <Coins class="size-3.5" />
        全平台消费总览
      </button>
      <button
        type="button"
        class="deck-btn deck-btn-sm"
        :class="{ 'deck-btn-primary': activeTab === 'accounts' }"
        @click="activeTab = 'accounts'"
      >
        个人计费账户 ({{ accounts.length }})
      </button>
      <button
        type="button"
        class="deck-btn deck-btn-sm"
        :class="{ 'deck-btn-primary': activeTab === 'app_plans' }"
        @click="activeTab = 'app_plans'"
      >
        应用套餐分配 ({{ appSubs.length }})
      </button>
      <button
        type="button"
        class="deck-btn deck-btn-sm"
        :class="{ 'deck-btn-primary': activeTab === 'plans' }"
        @click="activeTab = 'plans'"
      >
        套餐模板管理 ({{ planOptions.length }})
      </button>
      <button
        type="button"
        class="deck-btn deck-btn-sm"
        :class="{ 'deck-btn-primary': activeTab === 'pricing' }"
        @click="activeTab = 'pricing'"
      >
        <Sliders class="size-3.5" />
        单价与策略配置
      </button>
    </div>

    <!-- Tab 1: 全平台消费总览 -->
    <div v-if="activeTab === 'overview' && overview" class="space-y-4">
      <div class="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-4">
        <div class="deck-card p-4 space-y-1">
          <div class="text-xs" style="color: var(--text-muted)">近 30 天全平台总消费</div>
          <div class="text-2xl font-bold">{{ formatMicroYuan(overview.total_cost_micro, 4) }}</div>
          <div class="text-xs" style="color: var(--text-muted)">
            云函数 {{ formatMicroYuan(overview.cost_fn_micro, 4) }} · 数据层
            {{ formatMicroYuan(overview.cost_db_micro, 4) }}
          </div>
        </div>
        <div class="deck-card p-4 space-y-1">
          <div class="text-xs" style="color: var(--text-muted)">近 30 天有效函数调用</div>
          <div class="text-2xl font-bold">{{ overview.total_invocations }}</div>
          <div class="text-xs" style="color: var(--text-muted)">仅统计已出账有效调用</div>
        </div>
        <div class="deck-card p-4 space-y-1">
          <div class="text-xs" style="color: var(--text-muted)">正常计费账户</div>
          <div class="text-2xl font-bold">{{ overview.active_account_count }}</div>
          <div class="text-xs" style="color: var(--text-muted)">已初始化的个人账户</div>
        </div>
        <div class="deck-card p-4 space-y-1">
          <div class="text-xs" style="color: var(--text-muted)">欠费 / 冻结账户</div>
          <div class="text-2xl font-bold">{{ overview.overdue_account_count }}</div>
          <div class="text-xs" style="color: var(--text-muted)">
            当前模式：{{ cfgForm.enforce_mode === 'enforce' ? '强制拦截 402' : '仅记账' }}
          </div>
        </div>
      </div>

      <div class="grid grid-cols-1 lg:grid-cols-2 gap-4">
        <div class="deck-card p-4">
          <h3 class="text-sm font-semibold mb-3">高消费用户排行（近 30 天）</h3>
          <table v-if="overview.top_users.length > 0" class="deck-table w-full text-xs">
            <thead>
              <tr>
                <th>用户</th>
                <th class="text-right">调用次数</th>
                <th class="text-right">总消费</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="u in overview.top_users" :key="u.user_id">
                <td class="font-medium">{{ u.username }} (#{{ u.user_id }})</td>
                <td class="text-right">{{ u.fn_invocations }}</td>
                <td class="text-right font-semibold">{{ formatMicroYuan(u.cost_total_micro, 4) }}</td>
              </tr>
            </tbody>
          </table>
          <EmptyState v-else title="暂无已结算消费排行" />
        </div>

        <div class="deck-card p-4">
          <h3 class="text-sm font-semibold mb-3">高消费应用排行（近 30 天）</h3>
          <table v-if="overview.top_apps.length > 0" class="deck-table w-full text-xs">
            <thead>
              <tr>
                <th>应用</th>
                <th class="text-right">调用次数</th>
                <th class="text-right">活跃 vCPUs</th>
                <th class="text-right">活跃 GBs</th>
                <th class="text-right">总消费</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="a in overview.top_apps" :key="a.app_id">
                <td class="font-medium">{{ a.app_label }}</td>
                <td class="text-right">{{ a.fn_invocations }}</td>
                <td class="text-right">{{ (a.fn_vcpu_sec || 0).toFixed(3) }}</td>
                <td class="text-right">{{ a.fn_gbs.toFixed(3) }}</td>
                <td class="text-right font-semibold">{{ formatMicroYuan(a.cost_total_micro, 4) }}</td>
              </tr>
            </tbody>
          </table>
          <EmptyState v-else title="暂无已结算应用消费" />
        </div>
      </div>
    </div>

    <!-- Tab 2: 个人计费账户与人工调账 -->
    <div v-else-if="activeTab === 'accounts'" class="deck-card p-4 space-y-4">
      <div class="flex flex-wrap items-center gap-2">
        <div class="relative flex-1 max-w-xs">
          <input
            v-model="keyword"
            type="text"
            class="deck-input !pl-8"
            placeholder="搜索用户名 / 邮箱 / 昵称"
            @keyup.enter="searchAccounts"
          />
          <Search class="size-4 absolute left-2.5 top-2.5" style="color: var(--text-muted)" />
        </div>
        <button type="button" class="deck-btn deck-btn-sm" @click="searchAccounts">查询</button>
      </div>

      <div class="overflow-x-auto">
        <table class="deck-table w-full text-xs">
          <thead>
            <tr>
              <th>用户</th>
              <th>状态</th>
              <th class="text-right">可用余额</th>
              <th class="text-right">体验金</th>
              <th class="text-right">信用额度</th>
              <th class="text-right">本月已出账</th>
              <th class="text-right">当前小时预估</th>
              <th class="text-right">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="a in accounts" :key="a.user_id">
              <td class="font-medium">{{ a.username }} <span style="color: var(--text-muted)">(#{{ a.user_id }})</span></td>
              <td><StatusBadge :value="statusValue(a.status)" :label="accountStatusText(a.status)" /></td>
              <td class="text-right font-mono">{{ formatMicroYuan(a.balance_micro, 4) }}</td>
              <td class="text-right font-mono">{{ formatMicroYuan(a.free_credit_micro, 4) }}</td>
              <td class="text-right font-mono">{{ formatMicroYuan(a.credit_limit_micro, 2) }}</td>
              <td class="text-right font-mono">{{ formatMicroYuan(a.month_consumed_micro, 4) }}</td>
              <td class="text-right font-mono">{{ formatMicroYuan(a.current_hour_est_micro, 4) }}</td>
              <td class="text-right">
                <button type="button" class="deck-btn deck-btn-sm" @click="openAdjust(a)">
                  人工调账
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Tab 2.5: 应用套餐分配 -->
    <div v-else-if="activeTab === 'app_plans'" class="deck-card p-4 space-y-4">
      <div class="flex flex-wrap items-center gap-2">
        <div class="relative flex-1 max-w-xs">
          <input
            v-model="appSubKeyword"
            type="text"
            class="deck-input !pl-8"
            placeholder="搜索应用名 / 空间 / 所属用户"
            @keyup.enter="searchAppSubs"
          />
          <Search class="size-4 absolute left-2.5 top-2.5" style="color: var(--text-muted)" />
        </div>
        <button type="button" class="deck-btn deck-btn-sm" @click="searchAppSubs">查询</button>
      </div>

      <div v-if="appSubs.length > 0" class="overflow-x-auto">
        <table class="deck-table w-full text-xs">
          <thead>
            <tr>
              <th>应用（空间/标识）</th>
              <th>所属用户</th>
              <th>当前套餐</th>
              <th>超额策略</th>
              <th>有效期截止</th>
              <th class="text-right">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="s in appSubs" :key="s.app_id">
              <td class="font-mono font-medium">{{ s.app_label }} <span style="color: var(--text-muted)">(#{{ s.app_id }})</span></td>
              <td>{{ s.username || `#${s.user_id}` }}</td>
              <td class="font-medium text-blue-600 dark:text-blue-400">{{ s.plan_name }}</td>
              <td>
                <StatusBadge
                  :value="s.overage_payg ? 'enabled' : 'disabled'"
                  :label="s.overage_payg ? '超额转按量' : '超额拦截 429'"
                />
              </td>
              <td class="font-mono">{{ s.period_end }}（剩 {{ s.days_left }} 天）</td>
              <td class="text-right">
                <button type="button" class="deck-btn deck-btn-sm" @click="openAssignPlan(s)">
                  分配套餐
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <EmptyState v-else title="暂无匹配的应用套餐记录" />
    </div>

    <!-- Tab 3: 套餐模板管理 -->
    <AdminPlanManager v-else-if="activeTab === 'plans'" />

    <!-- Tab 4: 全局单价与策略配置 -->
    <div v-else class="deck-card p-5 space-y-5">
      <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
        <FormField label="按量计费总开关">
          <label class="flex items-center gap-2 text-sm cursor-pointer pt-1">
            <input v-model="cfgForm.enabled" type="checkbox" />
            <span>开启全平台按量计量与小时自动出账</span>
          </label>
        </FormField>

        <FormField label="欠费管控模式">
          <select v-model="cfgForm.enforce_mode" class="deck-select">
            <option value="record_only">纯记账模式（记录账单与扣余额，不拦截业务）</option>
            <option value="enforce">强制拦截模式（可用额度 ≤ 0 返回 402 并休眠常驻应用）</option>
          </select>
        </FormField>

        <FormField label="新用户默认初始体验金（元）">
          <input v-model.number="initialFreeYuan" type="number" min="0" step="0.01" class="deck-input" />
        </FormField>

        <FormField label="单应用每小时最低保底 GBs（默认 0 不收保底）">
          <input v-model.number="cfgForm.min_hourly_gbs" type="number" min="0" step="1" class="deck-input" />
        </FormField>
      </div>

      <div class="border-t pt-4 space-y-4" style="border-color: var(--border-line)">
        <h3 class="text-sm font-semibold">全维度按量单价（填 0 即免费）</h3>

        <div class="space-y-2">
          <div class="text-xs font-medium" style="color: var(--text-muted)">云函数（vCPU·秒 + 内存 GB·秒 双维度算力）</div>
          <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-4">
            <FormField label="活跃 CPU（元 / vCPUs）">
              <input v-model.number="cfgForm.fn_vcpu_sec_price_yuan" type="number" min="0" step="0.000001" class="deck-input" />
            </FormField>
            <FormField label="常驻保活 CPU（元 / vCPUs）">
              <input v-model.number="cfgForm.fn_idle_vcpu_sec_price_yuan" type="number" min="0" step="0.000001" class="deck-input" />
            </FormField>
            <FormField label="活跃内存（元 / GBs）">
              <input v-model.number="cfgForm.fn_gbs_price_yuan" type="number" min="0" step="0.000001" class="deck-input" />
            </FormField>
            <FormField label="常驻保活内存（元 / GBs）">
              <input v-model.number="cfgForm.fn_idle_gbs_price_yuan" type="number" min="0" step="0.000001" class="deck-input" />
            </FormField>
            <FormField label="调用次数（元 / 万次）">
              <input v-model.number="cfgForm.fn_invoc_price_per_10k_yuan" type="number" min="0" step="0.0001" class="deck-input" />
            </FormField>
            <FormField label="出网流量（元 / GB）">
              <input v-model.number="cfgForm.fn_egress_price_per_gb_yuan" type="number" min="0" step="0.01" class="deck-input" />
            </FormField>
          </div>
        </div>

        <div class="space-y-2">
          <div class="text-xs font-medium" style="color: var(--text-muted)">云数据库</div>
          <div class="grid grid-cols-1 sm:grid-cols-3 gap-4">
            <FormField label="容量（元 / GB·天）">
              <input v-model.number="cfgForm.db_storage_price_gb_day" type="number" min="0" step="0.001" class="deck-input" />
            </FormField>
            <FormField label="读操作使用量（元 / 万 RU）">
              <input v-model.number="cfgForm.db_ru_price_per_10k_yuan" type="number" min="0" step="0.001" class="deck-input" />
            </FormField>
            <FormField label="写操作使用量（元 / 万 WU）">
              <input v-model.number="cfgForm.db_wu_price_per_10k_yuan" type="number" min="0" step="0.001" class="deck-input" />
            </FormField>
          </div>
        </div>

        <div class="space-y-2">
          <div class="text-xs font-medium" style="color: var(--text-muted)">内置云存储</div>
          <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-4">
            <FormField label="容量（元 / GB·天）">
              <input v-model.number="cfgForm.storage_price_gb_day" type="number" min="0" step="0.0001" class="deck-input" />
            </FormField>
            <FormField label="下载操作次数（元 / 万次）">
              <input v-model.number="cfgForm.storage_download_price_per_10k_yuan" type="number" min="0" step="0.001" class="deck-input" />
            </FormField>
            <FormField label="上传操作次数（元 / 万次）">
              <input v-model.number="cfgForm.storage_upload_price_per_10k_yuan" type="number" min="0" step="0.001" class="deck-input" />
            </FormField>
            <FormField label="出网流量（元 / GB）">
              <input v-model.number="cfgForm.storage_egress_price_per_gb_yuan" type="number" min="0" step="0.01" class="deck-input" />
            </FormField>
          </div>
        </div>

        <div class="space-y-2">
          <div class="text-xs font-medium" style="color: var(--text-muted)">前端网站托管</div>
          <div class="grid grid-cols-1 sm:grid-cols-2 gap-4">
            <FormField label="容量（元 / GB·天）">
              <input v-model.number="cfgForm.static_price_gb_day" type="number" min="0" step="0.0001" class="deck-input" />
            </FormField>
            <FormField label="托管流量（元 / GB）">
              <input v-model.number="cfgForm.static_egress_price_per_gb_yuan" type="number" min="0" step="0.01" class="deck-input" />
            </FormField>
          </div>
        </div>
      </div>

      <div v-if="pools.length > 0" class="border-t pt-4 space-y-3" style="border-color: var(--border-line)">
        <h3 class="text-sm font-semibold">节点池费率倍率（0 = 免费测试池，1 = 标准单价，2 = 高配倍率）</h3>
        <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3">
          <div
            v-for="p in pools"
            :key="p.id"
            class="flex items-center justify-between gap-3 p-3 rounded-lg border"
            style="border-color: var(--border-line)"
          >
            <div class="min-w-0">
              <div class="text-xs font-medium truncate">{{ p.name }}</div>
              <div class="text-[11px]" style="color: var(--text-muted)">{{ p.slug }} · {{ p.driver_type }}</div>
            </div>
            <input
              v-model.number="cfgForm.pool_multipliers[String(p.id)]"
              type="number"
              min="0"
              step="0.1"
              class="deck-input !w-24 text-right"
            />
          </div>
        </div>
      </div>

      <div class="flex justify-end pt-2">
        <button type="button" class="deck-btn deck-btn-primary" :disabled="savingCfg" @click="savePricingConfig">
          <Save class="size-4" />
          {{ savingCfg ? '保存中...' : '保存配置并热生效' }}
        </button>
      </div>
    </div>

    <!-- 人工调账弹框 -->
    <BaseModal
      :open="adjustOpen"
      :title="`人工调账：${adjustTarget?.username || ''}`"
      @close="adjustOpen = false"
    >
      <div class="space-y-3">
        <FormField label="操作类型">
          <select v-model="adjustForm.entry_type" class="deck-select">
            <option value="admin_adjust">人工增减正式余额（正数加款，负数扣减）</option>
            <option value="grant_credit">发放/扣减赠送体验金</option>
            <option value="credit_limit">设置允许透支信用额度（直接覆盖为目标值）</option>
          </select>
        </FormField>

        <FormField label="金额（元）">
          <input v-model.number="adjustForm.amount_yuan" type="number" step="0.01" class="deck-input" />
        </FormField>

        <FormField label="可选：人工更改账户状态">
          <select v-model="adjustForm.status" class="deck-select">
            <option value="">保持自动状态（欠费补足后自动恢复正常）</option>
            <option value="active">恢复正常（active）</option>
            <option value="frozen">人工冻结（frozen）</option>
          </select>
        </FormField>

        <FormField label="备注说明">
          <input v-model="adjustForm.remark" type="text" class="deck-input" placeholder="例如：测试阶段发放 50 元体验金" />
        </FormField>
      </div>

      <template #footer>
        <button type="button" class="deck-btn" @click="adjustOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="adjusting" @click="submitAdjust">
          {{ adjusting ? '提交中...' : '确认入账' }}
        </button>
      </template>
    </BaseModal>

    <!-- 人工分配应用套餐弹框 -->
    <BaseModal
      :open="assignOpen"
      :title="`分配应用套餐：${assignTarget?.app_label || ''}`"
      subtitle="后台直接生效不扣余额；每个应用必须归属明确套餐（不支持无套餐纯按量模式）"
      @close="assignOpen = false"
    >
      <div class="space-y-3">
        <FormField label="目标套餐" required>
          <select v-model.number="assignForm.plan_id" class="deck-select">
            <option v-for="p in planOptions" :key="p.id" :value="p.id">
              {{ p.name }}（{{ p.price_month_micro > 0 ? `¥${(p.price_month_micro / MICRO_PER_YUAN).toFixed(0)}/月` : '免费' }}）
            </option>
          </select>
        </FormField>
        <FormField label="有效天数">
          <input v-model.number="assignForm.duration_days" type="number" min="1" max="3650" class="deck-input" />
        </FormField>
        <label class="flex items-center gap-2 text-xs cursor-pointer">
          <input v-model="assignForm.overage_payg" type="checkbox" />
          <span>超额后自动转按量付费（取消勾选则用完套餐额度直接 429 拦截）</span>
        </label>
        <FormField label="备注说明">
          <input v-model="assignForm.remark" type="text" class="deck-input" placeholder="例如：测试阶段为应用开通基础版体验" />
        </FormField>
      </div>
      <template #footer>
        <button type="button" class="deck-btn" @click="assignOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="assigning" @click="submitAssignPlan">
          {{ assigning ? '提交中...' : '确认生效' }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>
