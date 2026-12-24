<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { Check, Crown } from 'lucide-vue-next';
import {
  downgradeAppSubscriptionApi,
  getBillingPlansApi,
  subscribeAppPlanApi,
  updateAppSubscriptionApi,
} from '@/api/billing';
import {
  MICRO_PER_YUAN,
  formatMicroYuan,
  type AppSubscriptionView,
  type BillingPlanItem,
} from '@/types/billing';
import { useToast } from '@/composables/useToast';
import BaseModal from '@/components/ui/BaseModal.vue';
import HelpTip from '@/components/ui/HelpTip.vue';

const props = defineProps<{
  open: boolean;
  appId: number;
  appSlug: string;
}>();

const emit = defineEmits<{
  (e: 'close'): void;
  (e: 'changed'): void;
}>();

const toast = useToast();
const loading = ref(false);
const plans = ref<BillingPlanItem[]>([]);
const subscription = ref<AppSubscriptionView | null>(null);
const submittingPlanId = ref<number | null>(null);
const updatingToggle = ref(false);
const downgrading = ref(false);

const currentPlanPrice = computed(() => {
  if (!subscription.value) return 0;
  const hit = plans.value.find((p) => p.id === subscription.value?.plan_id);
  return hit ? hit.price_month_micro : subscription.value.price_month_micro || 0;
});

const isFreePlan = computed(
  () => !subscription.value || subscription.value.plan_code === 'free' || currentPlanPrice.value <= 0,
);

async function loadData() {
  if (!props.appId) return;
  loading.value = true;
  try {
    const res = await getBillingPlansApi(props.appId);
    plans.value = res.plans || [];
    subscription.value = (res.subscriptions || [])[0] || null;
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载应用套餐信息失败');
  } finally {
    loading.value = false;
  }
}

watch(
  () => [props.open, props.appId],
  ([isOpen]) => {
    if (isOpen) void loadData();
  },
);

async function toggleOverage(checked: boolean) {
  if (!subscription.value) return;
  updatingToggle.value = true;
  try {
    const res = await updateAppSubscriptionApi(props.appId, {
      overage_payg: checked,
      auto_renew: subscription.value.auto_renew,
    });
    subscription.value = res.subscription;
    toast.success(checked ? '已开启超额自动转按量计费' : '已关闭超额转按量（用完套餐额度将直接拦截）');
    emit('changed');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '更新超额开关失败');
  } finally {
    updatingToggle.value = false;
  }
}

function getPlanActionVerb(plan: BillingPlanItem): 'upgrade' | 'downgrade' | 'switch' {
  if (plan.price_month_micro > currentPlanPrice.value) return 'upgrade';
  if (plan.price_month_micro < currentPlanPrice.value) return 'downgrade';
  return 'switch';
}

function getPlanActionLabel(plan: BillingPlanItem): string {
  const verb = getPlanActionVerb(plan);
  if (verb === 'upgrade') return `升级至${plan.name}`;
  if (verb === 'downgrade') return `降级至${plan.name}`;
  return `切换至${plan.name}`;
}

async function handleChangePlan(plan: BillingPlanItem) {
  if (!subscription.value) return;
  const verb = getPlanActionVerb(plan);
  let confirmMsg = `确定将应用「${props.appSlug}」切换至「${plan.name}」吗？`;
  if (verb === 'upgrade') {
    confirmMsg = `确定将应用「${props.appSlug}」升级至「${plan.name}」吗？将开启新的 30 天周期，原套餐剩余未到期金额自动按天抵扣差价，不足部分优先扣体验金与余额。`;
  } else if (verb === 'downgrade') {
    confirmMsg = `确定将应用「${props.appSlug}」降级至「${plan.name}」吗？将开启新的 30 天周期，原套餐剩余未到期金额自动按天折算，多退（退还至账户余额）少补。`;
  }
  if (!window.confirm(confirmMsg)) {
    return;
  }
  submittingPlanId.value = plan.id;
  try {
    const res = await subscribeAppPlanApi(props.appId, {
      plan_id: plan.id,
      overage_payg: subscription.value.overage_payg,
      auto_renew: plan.price_month_micro === 0 ? true : subscription.value.auto_renew,
    });
    subscription.value = res.subscription;
    const actionDone = verb === 'upgrade' ? '升级' : verb === 'downgrade' ? '降级' : '切换';
    let settleHint = '';
    if (res.refund_micro > 0) {
      settleHint = `，已退还差额 ${formatMicroYuan(res.refund_micro, 2)} 至账户余额`;
    } else if (res.charged_micro > 0) {
      settleHint = `，实付 ${formatMicroYuan(res.charged_micro, 2)}`;
    }
    toast.success(`应用「${props.appSlug}」已${actionDone}至「${plan.name}」${settleHint}`);
    emit('changed');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '变更应用套餐失败');
  } finally {
    submittingPlanId.value = null;
  }
}

async function handleDowngradeToFree() {
  if (!subscription.value || isFreePlan.value) return;
  if (
    !window.confirm(
      `确定将应用「${props.appSlug}」退订当前付费套餐「${subscription.value.plan_name}」并切回「免费版」吗？未使用的已付金额将按剩余天数折算退还至账户余额。`,
    )
  ) {
    return;
  }
  downgrading.value = true;
  try {
    const res = await downgradeAppSubscriptionApi(props.appId);
    subscription.value = res.subscription;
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
  return Number.isInteger(y) ? `¥${y}/月` : `¥${y.toFixed(2)}/月`;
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
</script>

<template>
  <BaseModal
    :open="open"
    :title="`应用套餐配置：${appSlug}`"
    subtitle="套餐独立绑定当前应用，支持随时升级（补差价）与降级（剩余天数折算多退少补），并可单独开关「超额转按量」"
    width="lg"
    @close="emit('close')"
  >
    <div v-if="loading && plans.length === 0" class="py-8 text-center text-xs" style="color: var(--text-muted)">
      正在加载应用套餐配置...
    </div>

    <div v-else class="space-y-4">
      <!-- 当前应用套餐摘要 + 超额开关 -->
      <div
        v-if="subscription"
        class="rounded-lg border p-3.5 flex flex-wrap items-center justify-between gap-3"
        style="border-color: var(--border-line); background: var(--bg-subtle)"
      >
        <div class="space-y-0.5 text-xs">
          <div class="flex items-center gap-1.5 font-semibold" style="color: var(--text-primary)">
            <Crown class="w-4 h-4 text-amber-500" />
            <span>当前生效：{{ subscription.plan_name }}</span>
          </div>
          <div style="color: var(--text-muted)">
            有效期：{{ subscription.period_start }} ~ {{ subscription.period_end }}（剩余 {{ subscription.days_left }} 天）
          </div>
        </div>

        <div class="flex flex-wrap items-center gap-3">
          <label class="flex items-center gap-1.5 text-xs cursor-pointer">
            <input
              type="checkbox"
              :checked="subscription.overage_payg"
              :disabled="updatingToggle"
              @change="toggleOverage(($event.target as HTMLInputElement).checked)"
            />
            <span>套餐用超后转按量计费</span>
          </label>
          <HelpTip
            title="套餐用超后转按量计费"
            :lines="[
              '勾选后：任一项套餐配额用满时自动转为按量计费，从个人账户体验金/余额扣减，业务不中断。',
              '关闭后：用完套餐额度即直接拦截对应请求（HTTP 429），不产生额外按量扣费。',
            ]"
            aria-label="查看超额转按量说明"
          />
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

      <!-- 计量单位快捷说明 -->
      <div class="flex flex-wrap items-center gap-x-4 gap-y-1 text-[11px]" style="color: var(--text-muted)">
        <span class="inline-flex items-center gap-1">
          <span>云函数 vCPUs / GBs</span>
          <HelpTip
            title="云函数双维度算力（vCPUs + GBs）"
            :lines="[
              'CPU 公式：有效活跃副本数 × 实例配置 CPU 核数（vCPU）× 容器活跃时长（秒）。',
              '内存公式：有效活跃副本数 × 实例配置内存（GB）× 容器活跃时长（秒）。',
              '同应用多条 HTTP / WebSocket 并发连接共享容器时只计 1 份，不按连接数叠加，且不计冷启动唤醒等待。',
            ]"
            example="例：0.5 核 / 256 MB 应用连续活跃 1 小时 = 1800 vCPUs + 900 GBs。"
            aria-label="查看 vCPUs 与 GBs 说明"
          />
        </span>
        <span class="inline-flex items-center gap-1">
          <span>数据库 RU / WU</span>
          <HelpTip
            title="数据库读写单位（RU / WU）"
            :lines="[
              'RU（读操作）：每 4 KB 向上取整计 1 RU，覆盖 KV/集合读取与只读 SQL。',
              'WU（写操作）：每 1 KB 向上取整计 1 WU，覆盖 KV/集合写入删除与写 SQL。',
              'RU 与 WU 额度均在每日 00:00 自动重置。',
            ]"
            aria-label="查看 RU 与 WU 说明"
          />
        </span>
        <span class="inline-flex items-center gap-1">
          <span>出网流量</span>
          <HelpTip
            title="出网流量说明"
            :lines="[
              '云函数、云存储、前端网页托管三类出网流量分开统计、各自独立抵扣套餐额度。',
              '仅统计服务端返回客户端的下行响应体积，入站上传流量不计入出网流量。',
            ]"
            aria-label="查看出网流量说明"
          />
        </span>
      </div>

      <!-- 套餐选配网格 -->
      <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3">
        <div
          v-for="plan in plans"
          :key="plan.id"
          class="rounded-lg border p-3.5 flex flex-col justify-between gap-3"
          :style="{
            borderColor: subscription?.plan_id === plan.id ? 'var(--accent)' : 'var(--border-line)',
          }"
        >
          <div class="space-y-2">
            <div class="flex items-start justify-between gap-2">
              <div>
                <div class="text-sm font-bold">{{ plan.name }}</div>
                <div class="text-[11px]" style="color: var(--text-muted)">{{ plan.description || plan.code }}</div>
              </div>
              <div class="text-sm font-bold font-mono-num shrink-0" style="color: var(--accent)">
                {{ formatPriceYuan(plan.price_month_micro) }}
              </div>
            </div>
            <div class="border-t pt-2 space-y-1 text-[11px] font-mono-num" style="border-color: var(--border-line); color: var(--text-muted)">
              <div>云函数：{{ formatQuotaCount(plan.quota_monthly_vcpu_sec) }} vCPUs · {{ formatQuotaCount(plan.quota_monthly_gbs) }} GBs · {{ formatQuotaCount(plan.quota_monthly_invocations) }}次 · {{ formatQuotaMB(plan.quota_monthly_fn_egress_mb) }}</div>
              <div>数据库：{{ formatQuotaMB(plan.quota_db_storage_mb) }} · 日 {{ formatQuotaCount(plan.quota_daily_ru) }}RU / {{ formatQuotaCount(plan.quota_daily_wu) }}WU</div>
              <div>云存储：{{ formatQuotaMB(plan.quota_cloud_storage_mb) }} · 流量 {{ formatQuotaMB(plan.quota_monthly_storage_egress_mb) }}</div>
              <div>静态托管：{{ formatQuotaMB(plan.quota_static_storage_mb) }} · 流量 {{ formatQuotaMB(plan.quota_monthly_static_egress_mb) }}</div>
            </div>
          </div>

          <button
            v-if="subscription?.plan_id === plan.id"
            type="button"
            class="deck-btn deck-btn-sm w-full justify-center"
            disabled
          >
            <Check class="w-3.5 h-3.5" />
            当前生效中
          </button>
          <button
            v-else-if="plan.price_month_micro < currentPlanPrice"
            type="button"
            class="deck-btn deck-btn-sm w-full justify-center"
            :disabled="submittingPlanId !== null || downgrading"
            @click="handleChangePlan(plan)"
          >
            {{ submittingPlanId === plan.id ? '处理中...' : getPlanActionLabel(plan) }}
          </button>
          <button
            v-else
            type="button"
            class="deck-btn deck-btn-sm deck-btn-primary w-full justify-center"
            :disabled="submittingPlanId !== null || downgrading"
            @click="handleChangePlan(plan)"
          >
            {{ submittingPlanId === plan.id ? '处理中...' : getPlanActionLabel(plan) }}
          </button>
        </div>
      </div>
    </div>

    <template #footer>
      <button type="button" class="deck-btn" @click="emit('close')">关闭</button>
    </template>
  </BaseModal>
</template>
