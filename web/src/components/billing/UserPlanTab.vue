<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import { Check, Crown, ShieldCheck } from 'lucide-vue-next';
import {
  cancelBillingSubscriptionApi,
  getBillingPlansApi,
  subscribeBillingPlanApi,
  updateBillingSubscriptionApi,
} from '@/api/billing';
import {
  MICRO_PER_YUAN,
  formatBytes,
  formatMicroYuan,
  type BillingPlanItem,
  type UserSubscriptionView,
} from '@/types/billing';
import { useToast } from '@/composables/useToast';
import BaseModal from '@/components/ui/BaseModal.vue';

const emit = defineEmits<{
  (e: 'changed'): void;
}>();

const toast = useToast();
const loading = ref(false);
const plans = ref<BillingPlanItem[]>([]);
const subscription = ref<UserSubscriptionView | null>(null);

const subscribingId = ref<number | null>(null);
const updatingSetting = ref(false);
const cancelling = ref(false);

// 开通/升配确认弹框
const confirmOpen = ref(false);
const targetPlan = ref<BillingPlanItem | null>(null);
const subscribeOveragePayg = ref(true);
const subscribeAutoRenew = ref(false);

const currentPlanPrice = computed(() => {
  if (!subscription.value) return -1;
  const hit = plans.value.find((p) => p.id === subscription.value?.plan_id);
  return hit ? hit.price_month_micro : subscription.value.paid_micro;
});

async function loadPlans() {
  loading.value = true;
  try {
    const res = await getBillingPlansApi();
    plans.value = res.plans || [];
    subscription.value = res.subscription || null;
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载包月套餐信息失败');
  } finally {
    loading.value = false;
  }
}

function openSubscribe(plan: BillingPlanItem) {
  targetPlan.value = plan;
  subscribeOveragePayg.value = subscription.value ? subscription.value.overage_payg : true;
  subscribeAutoRenew.value = subscription.value ? subscription.value.auto_renew : false;
  confirmOpen.value = true;
}

async function confirmSubscribe() {
  if (!targetPlan.value) return;
  subscribingId.value = targetPlan.value.id;
  try {
    const res = await subscribeBillingPlanApi({
      plan_id: targetPlan.value.id,
      overage_payg: subscribeOveragePayg.value,
      auto_renew: subscribeAutoRenew.value,
    });
    subscription.value = res.subscription;
    confirmOpen.value = false;
    toast.success(`已成功开通包月套餐「${targetPlan.value.name}」`);
    emit('changed');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '开通套餐失败');
  } finally {
    subscribingId.value = null;
  }
}

async function toggleSettings(overagePayg: boolean, autoRenew: boolean) {
  if (!subscription.value) return;
  updatingSetting.value = true;
  try {
    const res = await updateBillingSubscriptionApi({
      overage_payg: overagePayg,
      auto_renew: autoRenew,
    });
    subscription.value = res.subscription;
    toast.success('套餐超额与续费策略已更新并实时生效');
    emit('changed');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '更新套餐设置失败');
  } finally {
    updatingSetting.value = false;
  }
}

async function handleCancel() {
  if (!subscription.value) return;
  if (!window.confirm(`确定退订当前「${subscription.value.plan_name}」套餐吗？未使用的已付金额将按剩余天数折算退回您的账户余额，之后恢复纯按量计费。`)) {
    return;
  }
  cancelling.value = true;
  try {
    const res = await cancelBillingSubscriptionApi();
    const refundText = res.refund_micro > 0 ? `，已折算退还 ${formatMicroYuan(res.refund_micro, 2)} 至余额` : '';
    toast.success(`已退订当前套餐${refundText}`);
    await loadPlans();
    emit('changed');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '退订套餐失败');
  } finally {
    cancelling.value = false;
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
    <!-- 当前账号生效套餐卡片 -->
    <div class="deck-card p-5 space-y-4">
      <div class="flex flex-wrap items-start justify-between gap-4">
        <div class="space-y-1">
          <div class="flex items-center gap-2">
            <Crown class="size-4 text-amber-500" />
            <h3 class="text-sm font-semibold">
              当前生效套餐：
              <span v-if="subscription" class="text-blue-600 dark:text-blue-400">
                {{ subscription.plan_name }}
              </span>
              <span v-else style="color: var(--text-muted)">纯按量付费（未订阅包月套餐）</span>
            </h3>
          </div>
          <p v-if="subscription" class="text-xs" style="color: var(--text-muted)">
            账号级订阅（覆盖本人名下全部应用） · 有效期：{{ subscription.period_start }} ~ {{ subscription.period_end }}（剩余 {{ subscription.days_left }} 天）
          </p>
          <p v-else class="text-xs" style="color: var(--text-muted)">
            订阅包月套餐后，账号下全部应用优先免费抵扣套餐额度；超出部分可自由选择自动转按量付费或直接限流防花钱。
          </p>
        </div>

        <div v-if="subscription" class="flex flex-wrap items-center gap-3">
          <label class="flex items-center gap-1.5 text-xs cursor-pointer">
            <input
              type="checkbox"
              :checked="subscription.overage_payg"
              :disabled="updatingSetting"
              @change="toggleSettings(($event.target as HTMLInputElement).checked, subscription.auto_renew)"
            />
            <span>超额自动转按量付费</span>
          </label>
          <button
            type="button"
            class="deck-btn deck-btn-sm"
            :disabled="cancelling"
            @click="handleCancel"
          >
            {{ cancelling ? '退订中...' : '退订切回按量' }}
          </button>
        </div>
      </div>

      <!-- 本周期套餐额度四栏实时进度 -->
      <div v-if="subscription" class="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-4 gap-4 pt-3 border-t" style="border-color: var(--border-line)">
        <!-- 1. 云函数 -->
        <div class="rounded-lg border p-3 space-y-2 text-xs" style="border-color: var(--border-line)">
          <div class="font-semibold">云函数（周期累计）</div>
          <div>
            <div class="flex justify-between">
              <span style="color: var(--text-muted)">资源使用量</span>
              <span class="font-mono-num">{{ (subscription.period_usage.fn_gbs || 0).toFixed(2) }} / {{ formatQuotaCount(subscription.quota.quota_monthly_gbs) }} GBs</span>
            </div>
            <div class="h-1.5 rounded bg-slate-200 dark:bg-slate-700 mt-1 overflow-hidden">
              <div class="h-full bg-blue-500" :style="{ width: `${progressPct(subscription.period_usage.fn_gbs, subscription.quota.quota_monthly_gbs)}%` }" />
            </div>
          </div>
          <div>
            <div class="flex justify-between">
              <span style="color: var(--text-muted)">调用次数</span>
              <span class="font-mono-num">{{ formatQuotaCount(subscription.period_usage.fn_invocations) }} / {{ formatQuotaCount(subscription.quota.quota_monthly_invocations) }}</span>
            </div>
            <div class="h-1.5 rounded bg-slate-200 dark:bg-slate-700 mt-1 overflow-hidden">
              <div class="h-full bg-blue-500" :style="{ width: `${progressPct(subscription.period_usage.fn_invocations, subscription.quota.quota_monthly_invocations)}%` }" />
            </div>
          </div>
          <div>
            <div class="flex justify-between">
              <span style="color: var(--text-muted)">出网流量</span>
              <span class="font-mono-num">{{ formatBytes(subscription.period_usage.fn_egress_bytes) }} / {{ formatQuotaMB(subscription.quota.quota_monthly_fn_egress_mb) }}</span>
            </div>
            <div class="h-1.5 rounded bg-slate-200 dark:bg-slate-700 mt-1 overflow-hidden">
              <div class="h-full bg-blue-500" :style="{ width: `${progressPct(subscription.period_usage.fn_egress_bytes, subscription.quota.quota_monthly_fn_egress_mb * 1024 * 1024)}%` }" />
            </div>
          </div>
        </div>

        <!-- 2. 云数据库 -->
        <div class="rounded-lg border p-3 space-y-2 text-xs" style="border-color: var(--border-line)">
          <div class="font-semibold">云数据库（RU/WU 每日重置）</div>
          <div>
            <div class="flex justify-between">
              <span style="color: var(--text-muted)">当前容量</span>
              <span class="font-mono-num">{{ formatBytes(subscription.period_usage.db_storage_bytes) }} / {{ formatQuotaMB(subscription.quota.quota_db_storage_mb) }}</span>
            </div>
            <div class="h-1.5 rounded bg-slate-200 dark:bg-slate-700 mt-1 overflow-hidden">
              <div class="h-full bg-emerald-500" :style="{ width: `${progressPct(subscription.period_usage.db_storage_bytes, subscription.quota.quota_db_storage_mb * 1024 * 1024)}%` }" />
            </div>
          </div>
          <div>
            <div class="flex justify-between">
              <span style="color: var(--text-muted)">今日读操作 RU</span>
              <span class="font-mono-num">{{ subscription.today.db_ru }} / {{ formatQuotaCount(subscription.quota.quota_daily_ru) }}</span>
            </div>
            <div class="h-1.5 rounded bg-slate-200 dark:bg-slate-700 mt-1 overflow-hidden">
              <div class="h-full bg-emerald-500" :style="{ width: `${progressPct(subscription.today.db_ru, subscription.quota.quota_daily_ru)}%` }" />
            </div>
          </div>
          <div>
            <div class="flex justify-between">
              <span style="color: var(--text-muted)">今日写操作 WU</span>
              <span class="font-mono-num">{{ subscription.today.db_wu }} / {{ formatQuotaCount(subscription.quota.quota_daily_wu) }}</span>
            </div>
            <div class="h-1.5 rounded bg-slate-200 dark:bg-slate-700 mt-1 overflow-hidden">
              <div class="h-full bg-emerald-500" :style="{ width: `${progressPct(subscription.today.db_wu, subscription.quota.quota_daily_wu)}%` }" />
            </div>
          </div>
          <div class="flex justify-between pt-0.5" style="color: var(--text-muted)">
            <span>集合/表 {{ subscription.period_usage.db_collections }} / {{ subscription.quota.quota_db_collections || '不限' }}</span>
            <span>索引 {{ subscription.period_usage.db_indexes }} / {{ subscription.quota.quota_db_indexes || '不限' }}</span>
          </div>
        </div>

        <!-- 3. 内置云存储 -->
        <div class="rounded-lg border p-3 space-y-2 text-xs" style="border-color: var(--border-line)">
          <div class="font-semibold">内置云存储（周期累计）</div>
          <div>
            <div class="flex justify-between">
              <span style="color: var(--text-muted)">当前容量</span>
              <span class="font-mono-num">{{ formatBytes(subscription.period_usage.storage_bytes) }} / {{ formatQuotaMB(subscription.quota.quota_cloud_storage_mb) }}</span>
            </div>
            <div class="h-1.5 rounded bg-slate-200 dark:bg-slate-700 mt-1 overflow-hidden">
              <div class="h-full bg-indigo-500" :style="{ width: `${progressPct(subscription.period_usage.storage_bytes, subscription.quota.quota_cloud_storage_mb * 1024 * 1024)}%` }" />
            </div>
          </div>
          <div>
            <div class="flex justify-between">
              <span style="color: var(--text-muted)">下载 / 上传次数</span>
              <span class="font-mono-num">{{ subscription.period_usage.storage_download_ops }}/{{ formatQuotaCount(subscription.quota.quota_monthly_storage_download_ops) }} · {{ subscription.period_usage.storage_upload_ops }}/{{ formatQuotaCount(subscription.quota.quota_monthly_storage_upload_ops) }}</span>
            </div>
          </div>
          <div>
            <div class="flex justify-between">
              <span style="color: var(--text-muted)">出网流量</span>
              <span class="font-mono-num">{{ formatBytes(subscription.period_usage.storage_egress_bytes) }} / {{ formatQuotaMB(subscription.quota.quota_monthly_storage_egress_mb) }}</span>
            </div>
            <div class="h-1.5 rounded bg-slate-200 dark:bg-slate-700 mt-1 overflow-hidden">
              <div class="h-full bg-indigo-500" :style="{ width: `${progressPct(subscription.period_usage.storage_egress_bytes, subscription.quota.quota_monthly_storage_egress_mb * 1024 * 1024)}%` }" />
            </div>
          </div>
        </div>

        <!-- 4. 前端网页托管 -->
        <div class="rounded-lg border p-3 space-y-2 text-xs" style="border-color: var(--border-line)">
          <div class="font-semibold">前端网页托管（周期累计）</div>
          <div>
            <div class="flex justify-between">
              <span style="color: var(--text-muted)">当前容量</span>
              <span class="font-mono-num">{{ formatBytes(subscription.period_usage.static_bytes) }} / {{ formatQuotaMB(subscription.quota.quota_static_storage_mb) }}</span>
            </div>
            <div class="h-1.5 rounded bg-slate-200 dark:bg-slate-700 mt-1 overflow-hidden">
              <div class="h-full bg-amber-500" :style="{ width: `${progressPct(subscription.period_usage.static_bytes, subscription.quota.quota_static_storage_mb * 1024 * 1024)}%` }" />
            </div>
          </div>
          <div>
            <div class="flex justify-between">
              <span style="color: var(--text-muted)">托管出网流量</span>
              <span class="font-mono-num">{{ formatBytes(subscription.period_usage.static_egress_bytes) }} / {{ formatQuotaMB(subscription.quota.quota_monthly_static_egress_mb) }}</span>
            </div>
            <div class="h-1.5 rounded bg-slate-200 dark:bg-slate-700 mt-1 overflow-hidden">
              <div class="h-full bg-amber-500" :style="{ width: `${progressPct(subscription.period_usage.static_egress_bytes, subscription.quota.quota_monthly_static_egress_mb * 1024 * 1024)}%` }" />
            </div>
          </div>
          <div class="pt-1 flex items-center gap-1.5 text-[11px]" style="color: var(--text-muted)">
            <ShieldCheck class="size-3.5 text-emerald-500 shrink-0" />
            <span>{{ subscription.overage_payg ? '超额部分自动按量计费' : '用完即拦截（零超额扣费）' }}</span>
          </div>
        </div>
      </div>
    </div>

    <!-- 6 档包月套餐选配网格 -->
    <div v-if="loading && plans.length === 0" class="deck-card p-8 text-center text-xs" style="color: var(--text-muted)">
      正在加载包月套餐列表...
    </div>
    <div v-else class="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4">
      <div
        v-for="plan in plans"
        :key="plan.id"
        class="deck-card p-5 flex flex-col justify-between gap-4 border-2 transition-colors"
        :style="{
          borderColor: subscription?.plan_id === plan.id ? 'var(--accent-color, #2563eb)' : 'var(--border-line)',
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
              <div v-if="plan.price_month_micro > 0" class="text-[11px]" style="color: var(--text-muted)">元 / 月</div>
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
          v-if="subscription?.plan_id === plan.id"
          type="button"
          class="deck-btn w-full justify-center"
          disabled
        >
          <Check class="size-4" />
          当前生效中
        </button>
        <button
          v-else
          type="button"
          class="deck-btn w-full justify-center"
          :class="{ 'deck-btn-primary': !subscription || plan.price_month_micro >= currentPlanPrice }"
          :disabled="subscribingId === plan.id || (!!subscription && plan.price_month_micro < currentPlanPrice)"
          @click="openSubscribe(plan)"
        >
          <template v-if="subscription && plan.price_month_micro < currentPlanPrice">
            需先退订当前高档套餐
          </template>
          <template v-else-if="subscription">
            升级至{{ plan.name }}（补差价）
          </template>
          <template v-else>
            {{ plan.price_month_micro <= 0 ? '免费开通' : `立即开通（${formatPriceYuan(plan.price_month_micro)}/月）` }}
          </template>
        </button>
      </div>
    </div>

    <!-- 开通/升级确认弹框 -->
    <BaseModal
      :open="confirmOpen"
      :title="`确认开通套餐：${targetPlan?.name || ''}`"
      subtitle="按账号订阅，立即覆盖名下所有应用；扣费优先使用体验金，其次余额"
      width="sm"
      @close="confirmOpen = false"
    >
      <div v-if="targetPlan" class="space-y-3 text-sm">
        <div class="rounded-lg border p-3 space-y-1 text-xs" style="border-color: var(--border-line); background: var(--bg-subtle)">
          <div class="flex justify-between">
            <span>目标套餐</span>
            <span class="font-semibold">{{ targetPlan.name }}</span>
          </div>
          <div class="flex justify-between">
            <span>包月售价（30 天）</span>
            <span class="font-mono-num font-semibold">{{ formatPriceYuan(targetPlan.price_month_micro) }}</span>
          </div>
          <div v-if="subscription && subscription.paid_micro > 0" class="text-[11px]" style="color: var(--text-muted)">
            升级时将自动按原套餐剩余有效天数折算抵扣差价。
          </div>
        </div>

        <label class="flex items-start gap-2 text-xs cursor-pointer">
          <input v-model="subscribeOveragePayg" type="checkbox" class="mt-0.5" />
          <span>
            <strong>开启超额自动转按量付费</strong>（推荐）：套餐额度用完后按标准按量单价续费不中断服务；取消勾选则用完即返 429 拦截，零超额费用。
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
          {{ subscribingId !== null ? '处理中...' : '确认开通' }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>
