<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import { Check, Crown, ShieldCheck } from 'lucide-vue-next';
import {
  downgradeAppSubscriptionApi,
  getBillingPlansApi,
  subscribeAppPlanApi,
  updateAppSubscriptionApi,
} from '@/api/billing';
import {
  MICRO_PER_YUAN,
  formatBytes,
  formatMicroYuan,
  type AppSubscriptionView,
  type BillingPlanItem,
} from '@/types/billing';
import { useToast } from '@/composables/useToast';
import BaseModal from '@/components/ui/BaseModal.vue';
import EmptyState from '@/components/ui/EmptyState.vue';

const emit = defineEmits<{
  (e: 'changed'): void;
}>();

const toast = useToast();
const loading = ref(false);
const plans = ref<BillingPlanItem[]>([]);
const subscriptions = ref<AppSubscriptionView[]>([]);
const selectedAppId = ref<number>(0);

const subscribingId = ref<number | null>(null);
const updatingSetting = ref(false);
const downgrading = ref(false);

// 升级/切换确认弹框
const confirmOpen = ref(false);
const targetPlan = ref<BillingPlanItem | null>(null);
const subscribeOveragePayg = ref(false);
const subscribeAutoRenew = ref(false);

const activeSub = computed(() => {
  if (subscriptions.value.length === 0) return null;
  return subscriptions.value.find((s) => s.app_id === selectedAppId.value) || subscriptions.value[0];
});

const currentPlanPrice = computed(() => {
  if (!activeSub.value) return 0;
  const hit = plans.value.find((p) => p.id === activeSub.value?.plan_id);
  return hit ? hit.price_month_micro : activeSub.value.price_month_micro || 0;
});

const isFreePlan = computed(
  () => !activeSub.value || activeSub.value.plan_code === 'free' || currentPlanPrice.value <= 0,
);

async function loadPlans() {
  loading.value = true;
  try {
    const res = await getBillingPlansApi();
    plans.value = res.plans || [];
    subscriptions.value = res.subscriptions || [];
    if (
      subscriptions.value.length > 0 &&
      !subscriptions.value.some((s) => s.app_id === selectedAppId.value)
    ) {
      selectedAppId.value = subscriptions.value[0].app_id;
    }
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载应用套餐信息失败');
  } finally {
    loading.value = false;
  }
}

function replaceSub(updated: AppSubscriptionView | null) {
  if (!updated) return;
  const idx = subscriptions.value.findIndex((s) => s.app_id === updated.app_id);
  if (idx >= 0) {
    subscriptions.value[idx] = updated;
  } else {
    subscriptions.value.unshift(updated);
  }
  selectedAppId.value = updated.app_id;
}

function openSubscribe(plan: BillingPlanItem) {
  if (!activeSub.value) {
    toast.error('请先在「应用管理」页面创建应用并选择套餐');
    return;
  }
  targetPlan.value = plan;
  subscribeOveragePayg.value = activeSub.value.overage_payg;
  subscribeAutoRenew.value = plan.price_month_micro === 0 ? true : activeSub.value.auto_renew;
  confirmOpen.value = true;
}

async function confirmSubscribe() {
  if (!targetPlan.value || !activeSub.value) return;
  submittingGuard: {
    subscribingId.value = targetPlan.value.id;
    try {
      const res = await subscribeAppPlanApi(activeSub.value.app_id, {
        plan_id: targetPlan.value.id,
        overage_payg: subscribeOveragePayg.value,
        auto_renew: subscribeAutoRenew.value,
      });
      replaceSub(res.subscription);
      confirmOpen.value = false;
      toast.success(`应用「${activeSub.value.app_label}」已生效套餐「${targetPlan.value.name}」`);
      emit('changed');
    } catch (err) {
      toast.error(err instanceof Error ? err.message : '切换应用套餐失败');
    } finally {
      subscribingId.value = null;
    }
    break submittingGuard;
  }
}

async function toggleSettings(overagePayg: boolean, autoRenew: boolean) {
  if (!activeSub.value) return;
  updatingSetting.value = true;
  try {
    const res = await updateAppSubscriptionApi(activeSub.value.app_id, {
      overage_payg: overagePayg,
      auto_renew: autoRenew,
    });
    replaceSub(res.subscription);
    toast.success('该应用套餐的超额转按量开关已更新并实时生效');
    emit('changed');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '更新应用套餐设置失败');
  } finally {
    updatingSetting.value = false;
  }
}

async function handleDowngradeToFree() {
  if (!activeSub.value || isFreePlan.value) return;
  if (
    !window.confirm(
      `确定将应用「${activeSub.value.app_label}」退订当前付费套餐「${activeSub.value.plan_name}」并切回「免费版」吗？未使用的已付金额将按剩余天数折算退回账户余额。`,
    )
  ) {
    return;
  }
  downgrading.value = true;
  try {
    const res = await downgradeAppSubscriptionApi(activeSub.value.app_id);
    if (res.subscription) {
      replaceSub(res.subscription);
    } else {
      await loadPlans();
    }
    const refundText = res.refund_micro > 0 ? `，已折算退还 ${formatMicroYuan(res.refund_micro, 2)} 至余额` : '';
    toast.success(`已切回免费版套餐${refundText}`);
    emit('changed');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '退订切回免费版失败');
  } finally {
    downgrading.value = false;
  }
}

function formatPriceYuan(micro: number): string {
  if (!micro || micro <= 0) return '免费';
  const y = micro / MICRO_PER_YUAN;
  return Number.isInteger(y) ? `¥${y}` : `¥${y.toFixed(2)}`;
}

function formatQuotaCount(n: number): string {
  if (!n || n <= 0) return '不限';
  if (n >= 10000) return `${(n / 10000).toFixed(2).replace(/\.?0+$/, '')}万`;
  return n.toLocaleString('zh-CN');
}

function formatQuotaMB(mb: number): string {
  if (!mb || mb <= 0) return '不限';
  if (mb >= 1024) return `${(mb / 1024).toFixed(2).replace(/\.?0+$/, '')} GB`;
  return `${mb} MB`;
}

function progressPct(used: number, total: number): number {
  if (!total || total <= 0) return 0;
  return Math.min(100, Math.round((used / total) * 100));
}

onMounted(() => {
  void loadPlans();
});

defineExpose({ reload: loadPlans });
</script>

<template>
  <div class="space-y-5">
    <!-- 名下应用套餐总览与切换选择器 -->
    <div class="deck-card p-5 space-y-4">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h3 class="text-sm font-semibold">应用级包月套餐（每个应用独立绑定）</h3>
          <p class="text-xs mt-0.5" style="color: var(--text-muted)">
            平台不存在纯按量计费套餐，所有应用须选择具体套餐（默认免费版）；可为每个应用单独开关「套餐用超后转按量计费」。
          </p>
        </div>

        <div v-if="subscriptions.length > 0" class="flex items-center gap-2 text-xs">
          <span style="color: var(--text-muted)">当前查看应用：</span>
          <select v-model.number="selectedAppId" class="deck-select !w-auto !py-1.5 text-xs">
            <option v-for="s in subscriptions" :key="s.app_id" :value="s.app_id">
              {{ s.app_label }} · {{ s.plan_name }}（{{ s.overage_payg ? '超额按量' : '超额拦截' }}）
            </option>
          </select>
        </div>
      </div>

      <EmptyState
        v-if="!loading && subscriptions.length === 0"
        title="名下暂无应用"
        description="请前往「应用管理」页面选择套餐并新建应用，创建后即可在此管理每个应用的套餐额度与超额转按量开关。"
      >
        <RouterLink to="/apps" class="deck-btn deck-btn-primary">
          前往应用管理新建应用
        </RouterLink>
      </EmptyState>

      <!-- 当前选中应用的套餐详情与本周期配额四栏实时进度 -->
      <template v-else-if="activeSub">
        <div
          class="flex flex-wrap items-start justify-between gap-4 pt-3 border-t"
          style="border-color: var(--border-line)"
        >
          <div class="space-y-1">
            <div class="flex items-center gap-2">
              <Crown class="size-4 text-amber-500" />
              <h4 class="text-sm font-semibold">
                应用 <span class="font-mono-num">{{ activeSub.app_label }}</span> 当前套餐：
                <span class="text-blue-600 dark:text-blue-400">{{ activeSub.plan_name }}</span>
              </h4>
            </div>
            <p class="text-xs" style="color: var(--text-muted)">
              当前周期：{{ activeSub.period_start }} ~ {{ activeSub.period_end }}（剩余 {{ activeSub.days_left }} 天{{ isFreePlan ? '，免费版到期自动顺延' : '' }}）
            </p>
          </div>

          <div class="flex flex-wrap items-center gap-3">
            <label class="flex items-center gap-1.5 text-xs cursor-pointer">
              <input
                type="checkbox"
                :checked="activeSub.overage_payg"
                :disabled="updatingSetting"
                @change="toggleSettings(($event.target as HTMLInputElement).checked, activeSub.auto_renew)"
              />
              <span>套餐用超后自动转按量计费</span>
            </label>
            <button
              v-if="!isFreePlan"
              type="button"
              class="deck-btn deck-btn-sm"
              :disabled="downgrading"
              @click="handleDowngradeToFree"
            >
              {{ downgrading ? '处理中...' : '退订切回免费版' }}
            </button>
          </div>
        </div>

        <div class="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-4 gap-4 pt-2">
          <!-- 1. 云函数 -->
          <div class="rounded-lg border p-3 space-y-2 text-xs" style="border-color: var(--border-line)">
            <div class="font-semibold">云函数（周期累计）</div>
            <div>
              <div class="flex justify-between">
                <span style="color: var(--text-muted)">资源使用量</span>
                <span class="font-mono-num">{{ (activeSub.period_usage.fn_gbs || 0).toFixed(2) }} / {{ formatQuotaCount(activeSub.quota.quota_monthly_gbs) }} GBs</span>
              </div>
              <div class="h-1.5 rounded bg-slate-200 dark:bg-slate-700 mt-1 overflow-hidden">
                <div class="h-full bg-blue-500" :style="{ width: `${progressPct(activeSub.period_usage.fn_gbs, activeSub.quota.quota_monthly_gbs)}%` }" />
              </div>
            </div>
            <div>
              <div class="flex justify-between">
                <span style="color: var(--text-muted)">调用次数</span>
                <span class="font-mono-num">{{ formatQuotaCount(activeSub.period_usage.fn_invocations) }} / {{ formatQuotaCount(activeSub.quota.quota_monthly_invocations) }}</span>
              </div>
              <div class="h-1.5 rounded bg-slate-200 dark:bg-slate-700 mt-1 overflow-hidden">
                <div class="h-full bg-blue-500" :style="{ width: `${progressPct(activeSub.period_usage.fn_invocations, activeSub.quota.quota_monthly_invocations)}%` }" />
              </div>
            </div>
            <div>
              <div class="flex justify-between">
                <span style="color: var(--text-muted)">出网流量</span>
                <span class="font-mono-num">{{ formatBytes(activeSub.period_usage.fn_egress_bytes) }} / {{ formatQuotaMB(activeSub.quota.quota_monthly_fn_egress_mb) }}</span>
              </div>
              <div class="h-1.5 rounded bg-slate-200 dark:bg-slate-700 mt-1 overflow-hidden">
                <div class="h-full bg-blue-500" :style="{ width: `${progressPct(activeSub.period_usage.fn_egress_bytes, activeSub.quota.quota_monthly_fn_egress_mb * 1024 * 1024)}%` }" />
              </div>
            </div>
          </div>

          <!-- 2. 云数据库 -->
          <div class="rounded-lg border p-3 space-y-2 text-xs" style="border-color: var(--border-line)">
            <div class="font-semibold">云数据库（RU/WU 每日重置）</div>
            <div>
              <div class="flex justify-between">
                <span style="color: var(--text-muted)">当前容量</span>
                <span class="font-mono-num">{{ formatBytes(activeSub.period_usage.db_storage_bytes) }} / {{ formatQuotaMB(activeSub.quota.quota_db_storage_mb) }}</span>
              </div>
              <div class="h-1.5 rounded bg-slate-200 dark:bg-slate-700 mt-1 overflow-hidden">
                <div class="h-full bg-emerald-500" :style="{ width: `${progressPct(activeSub.period_usage.db_storage_bytes, activeSub.quota.quota_db_storage_mb * 1024 * 1024)}%` }" />
              </div>
            </div>
            <div>
              <div class="flex justify-between">
                <span style="color: var(--text-muted)">今日读操作 RU</span>
                <span class="font-mono-num">{{ activeSub.today.db_ru }} / {{ formatQuotaCount(activeSub.quota.quota_daily_ru) }}</span>
              </div>
              <div class="h-1.5 rounded bg-slate-200 dark:bg-slate-700 mt-1 overflow-hidden">
                <div class="h-full bg-emerald-500" :style="{ width: `${progressPct(activeSub.today.db_ru, activeSub.quota.quota_daily_ru)}%` }" />
              </div>
            </div>
            <div>
              <div class="flex justify-between">
                <span style="color: var(--text-muted)">今日写操作 WU</span>
                <span class="font-mono-num">{{ activeSub.today.db_wu }} / {{ formatQuotaCount(activeSub.quota.quota_daily_wu) }}</span>
              </div>
              <div class="h-1.5 rounded bg-slate-200 dark:bg-slate-700 mt-1 overflow-hidden">
                <div class="h-full bg-emerald-500" :style="{ width: `${progressPct(activeSub.today.db_wu, activeSub.quota.quota_daily_wu)}%` }" />
              </div>
            </div>
            <div class="flex justify-between pt-0.5" style="color: var(--text-muted)">
              <span>集合/表 {{ activeSub.period_usage.db_collections }} / {{ activeSub.quota.quota_db_collections || '不限' }}</span>
              <span>索引 {{ activeSub.period_usage.db_indexes }} / {{ activeSub.quota.quota_db_indexes || '不限' }}</span>
            </div>
          </div>

          <!-- 3. 内置云存储 -->
          <div class="rounded-lg border p-3 space-y-2 text-xs" style="border-color: var(--border-line)">
            <div class="font-semibold">内置云存储（周期累计）</div>
            <div>
              <div class="flex justify-between">
                <span style="color: var(--text-muted)">当前容量</span>
                <span class="font-mono-num">{{ formatBytes(activeSub.period_usage.storage_bytes) }} / {{ formatQuotaMB(activeSub.quota.quota_cloud_storage_mb) }}</span>
              </div>
              <div class="h-1.5 rounded bg-slate-200 dark:bg-slate-700 mt-1 overflow-hidden">
                <div class="h-full bg-indigo-500" :style="{ width: `${progressPct(activeSub.period_usage.storage_bytes, activeSub.quota.quota_cloud_storage_mb * 1024 * 1024)}%` }" />
              </div>
            </div>
            <div>
              <div class="flex justify-between">
                <span style="color: var(--text-muted)">下载 / 上传次数</span>
                <span class="font-mono-num">{{ activeSub.period_usage.storage_download_ops }}/{{ formatQuotaCount(activeSub.quota.quota_monthly_storage_download_ops) }} · {{ activeSub.period_usage.storage_upload_ops }}/{{ formatQuotaCount(activeSub.quota.quota_monthly_storage_upload_ops) }}</span>
              </div>
            </div>
            <div>
              <div class="flex justify-between">
                <span style="color: var(--text-muted)">出网流量</span>
                <span class="font-mono-num">{{ formatBytes(activeSub.period_usage.storage_egress_bytes) }} / {{ formatQuotaMB(activeSub.quota.quota_monthly_storage_egress_mb) }}</span>
              </div>
              <div class="h-1.5 rounded bg-slate-200 dark:bg-slate-700 mt-1 overflow-hidden">
                <div class="h-full bg-indigo-500" :style="{ width: `${progressPct(activeSub.period_usage.storage_egress_bytes, activeSub.quota.quota_monthly_storage_egress_mb * 1024 * 1024)}%` }" />
              </div>
            </div>
          </div>

          <!-- 4. 前端网页托管 -->
          <div class="rounded-lg border p-3 space-y-2 text-xs" style="border-color: var(--border-line)">
            <div class="font-semibold">前端网页托管（周期累计）</div>
            <div>
              <div class="flex justify-between">
                <span style="color: var(--text-muted)">当前容量</span>
                <span class="font-mono-num">{{ formatBytes(activeSub.period_usage.static_bytes) }} / {{ formatQuotaMB(activeSub.quota.quota_static_storage_mb) }}</span>
              </div>
              <div class="h-1.5 rounded bg-slate-200 dark:bg-slate-700 mt-1 overflow-hidden">
                <div class="h-full bg-amber-500" :style="{ width: `${progressPct(activeSub.period_usage.static_bytes, activeSub.quota.quota_static_storage_mb * 1024 * 1024)}%` }" />
              </div>
            </div>
            <div>
              <div class="flex justify-between">
                <span style="color: var(--text-muted)">托管出网流量</span>
                <span class="font-mono-num">{{ formatBytes(activeSub.period_usage.static_egress_bytes) }} / {{ formatQuotaMB(activeSub.quota.quota_monthly_static_egress_mb) }}</span>
              </div>
              <div class="h-1.5 rounded bg-slate-200 dark:bg-slate-700 mt-1 overflow-hidden">
                <div class="h-full bg-amber-500" :style="{ width: `${progressPct(activeSub.period_usage.static_egress_bytes, activeSub.quota.quota_monthly_static_egress_mb * 1024 * 1024)}%` }" />
              </div>
            </div>
            <div class="pt-1 flex items-center gap-1.5 text-[11px]" style="color: var(--text-muted)">
              <ShieldCheck class="size-3.5 text-emerald-500 shrink-0" />
              <span>{{ activeSub.overage_payg ? '超额部分自动按量计费' : '用完即拦截（零超额扣费）' }}</span>
            </div>
          </div>
        </div>
      </template>
    </div>

    <!-- 6 档应用包月套餐选配网格 -->
    <div v-if="loading && plans.length === 0" class="deck-card p-8 text-center text-xs" style="color: var(--text-muted)">
      正在加载应用套餐列表...
    </div>
    <div v-else class="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4">
      <div
        v-for="plan in plans"
        :key="plan.id"
        class="deck-card p-5 flex flex-col justify-between gap-4 border-2 transition-colors"
        :style="{
          borderColor: activeSub?.plan_id === plan.id ? 'var(--accent-color, #2563eb)' : 'var(--border-line)',
        }"
      >
        <div class="space-y-3">
          <div class="flex items-start justify-between gap-2">
            <div>
              <h4 class="text-base font-bold">{{ plan.name }}</h4>
              <p class="text-xs mt-0.5" style="color: var(--text-muted)">{{ plan.description || plan.code }}</p>
            </div>
            <div class="text-right shrink-0">
              <div class="text-xl font-bold font-mono-num">
                {{ formatPriceYuan(plan.price_month_micro) }}
              </div>
              <div v-if="plan.price_month_micro > 0" class="text-[11px]" style="color: var(--text-muted)">元 / 月 / 应用</div>
            </div>
          </div>

          <div class="border-t pt-3 space-y-2 text-xs" style="border-color: var(--border-line)">
            <div class="font-medium" style="color: var(--text-muted)">云函数</div>
            <div class="grid grid-cols-3 gap-1 font-mono-num">
              <div>{{ formatQuotaCount(plan.quota_monthly_gbs) }} GBs</div>
              <div>{{ formatQuotaCount(plan.quota_monthly_invocations) }}次</div>
              <div>{{ formatQuotaMB(plan.quota_monthly_fn_egress_mb) }}出网</div>
            </div>

            <div class="font-medium pt-1" style="color: var(--text-muted)">云数据库</div>
            <div class="space-y-0.5 font-mono-num">
              <div>容量 {{ formatQuotaMB(plan.quota_db_storage_mb) }} · 集合 {{ plan.quota_db_collections }} · 索引 {{ plan.quota_db_indexes }}</div>
              <div>每日读 {{ formatQuotaCount(plan.quota_daily_ru) }} RU · 每日写 {{ formatQuotaCount(plan.quota_daily_wu) }} WU</div>
            </div>

            <div class="font-medium pt-1" style="color: var(--text-muted)">内置云存储</div>
            <div class="space-y-0.5 font-mono-num">
              <div>容量 {{ formatQuotaMB(plan.quota_cloud_storage_mb) }} · 出网 {{ formatQuotaMB(plan.quota_monthly_storage_egress_mb) }}</div>
              <div>下载 {{ formatQuotaCount(plan.quota_monthly_storage_download_ops) }}次 · 上传 {{ formatQuotaCount(plan.quota_monthly_storage_upload_ops) }}次</div>
            </div>

            <div class="font-medium pt-1" style="color: var(--text-muted)">前端网页托管</div>
            <div class="font-mono-num">
              容量 {{ formatQuotaMB(plan.quota_static_storage_mb) }} · 流量 {{ formatQuotaMB(plan.quota_monthly_static_egress_mb) }}
            </div>
          </div>
        </div>

        <button
          v-if="!activeSub"
          type="button"
          class="deck-btn w-full justify-center"
          disabled
        >
          创建应用时可选用
        </button>
        <button
          v-else-if="activeSub.plan_id === plan.id"
          type="button"
          class="deck-btn w-full justify-center"
          disabled
        >
          <Check class="size-4" />
          当前应用生效中
        </button>
        <button
          v-else
          type="button"
          class="deck-btn w-full justify-center"
          :class="{ 'deck-btn-primary': plan.price_month_micro >= currentPlanPrice }"
          :disabled="subscribingId === plan.id || plan.price_month_micro < currentPlanPrice"
          @click="openSubscribe(plan)"
        >
          <template v-if="plan.price_month_micro < currentPlanPrice">
            {{ plan.code === 'free' ? '请点上方「退订切回免费版」' : '周期内不支持直接降配' }}
          </template>
          <template v-else>
            升级当前应用至{{ plan.name }}{{ activeSub.paid_micro > 0 ? '（补差价）' : '' }}
          </template>
        </button>
      </div>
    </div>

    <!-- 升级/切换确认弹框 -->
    <BaseModal
      :open="confirmOpen"
      :title="`确认升级应用套餐：${targetPlan?.name || ''}`"
      :subtitle="`目标应用 ${activeSub?.app_label || ''} · 扣费优先使用体验金，其次余额`"
      width="sm"
      @close="confirmOpen = false"
    >
      <div v-if="targetPlan && activeSub" class="space-y-3 text-sm">
        <div class="rounded-lg border p-3 space-y-1 text-xs" style="border-color: var(--border-line); background: var(--bg-subtle)">
          <div class="flex justify-between">
            <span>目标应用</span>
            <span class="font-mono-num font-semibold">{{ activeSub.app_label }}</span>
          </div>
          <div class="flex justify-between">
            <span>目标套餐</span>
            <span class="font-semibold">{{ targetPlan.name }}</span>
          </div>
          <div class="flex justify-between">
            <span>包月售价（30 天）</span>
            <span class="font-mono-num font-semibold">{{ formatPriceYuan(targetPlan.price_month_micro) }}</span>
          </div>
          <div v-if="activeSub.paid_micro > 0" class="text-[11px]" style="color: var(--text-muted)">
            升级时将自动按原套餐剩余有效天数折算抵扣差价。
          </div>
        </div>

        <label class="flex items-start gap-2 text-xs cursor-pointer">
          <input v-model="subscribeOveragePayg" type="checkbox" class="mt-0.5" />
          <span>
            <strong>开启套餐用超后自动转按量计费</strong>：套餐额度用完后按标准按量单价续费不中断服务；取消勾选则用完即返 429 拦截，零超额费用。
          </span>
        </label>
      </div>

      <template #footer>
        <button type="button" class="deck-btn" @click="confirmOpen = false">取消</button>
        <button
          type="button"
          class="deck-btn deck-btn-primary"
          :disabled="subscribingId !== null"
          @click="confirmSubscribe"
        >
          {{ subscribingId !== null ? '处理中...' : '确认升级' }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>
