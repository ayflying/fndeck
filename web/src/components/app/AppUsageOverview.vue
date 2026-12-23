<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue';
import { Crown, RefreshCw, SlidersHorizontal } from 'lucide-vue-next';
import type { AppItem } from '@/types/api';
import {
  emptyResourceLimitValues,
  formatBytes,
  formatMicroYuan,
  type AppUsageOverview,
  type ResourceLimitValues,
} from '@/types/billing';
import { getAppUsageOverviewApi } from '@/api/apps';
import {
  saveBillingLimitApi,
  updateAppSubscriptionApi,
  type SaveBillingLimitPayload,
} from '@/api/billing';
import { useToast } from '@/composables/useToast';
import ResourceLimitModal from '@/components/billing/ResourceLimitModal.vue';
import AppPlanModal from '@/components/app/AppPlanModal.vue';
import UsageRingGauge from './UsageRingGauge.vue';
import UsageMetricBar from './UsageMetricBar.vue';

const props = defineProps<{
  workspace: string;
  app: AppItem;
}>();

const toast = useToast();
const loading = ref(false);
const overview = ref<AppUsageOverview | null>(null);

// 应用级资源上限快速配置弹框（复用通用四大类十四项组件）
const limitModalOpen = ref(false);
const savingLimit = ref(false);
const limitInitialEnabled = ref(true);
const limitInitialValues = ref<Partial<ResourceLimitValues>>(emptyResourceLimitValues());

// 应用套餐管理弹窗与超额转按量实时开关
const planModalOpen = ref(false);
const togglingOverage = ref(false);

async function toggleOveragePayg(checked: boolean) {
  const plan = overview.value?.active_plan;
  if (!plan || !props.app?.id) return;
  togglingOverage.value = true;
  try {
    await updateAppSubscriptionApi(props.app.id, {
      overage_payg: checked,
      auto_renew: plan.auto_renew,
    });
    toast.success(checked ? '已开启超额自动转按量计费' : '已关闭超额转按量（用完套餐额度直接拦截）');
    await loadOverview();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '更新超额转按量开关失败');
  } finally {
    togglingOverage.value = false;
  }
}

async function loadOverview() {
  if (!props.workspace || !props.app?.slug) return;
  loading.value = true;
  try {
    const res = await getAppUsageOverviewApi(props.workspace, props.app.slug);
    overview.value = res.overview;
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载应用资源概况失败');
  } finally {
    loading.value = false;
  }
}

function openLimitModal() {
  const lim = overview.value?.limits;
  if (lim && lim.scope === 'app') {
    limitInitialValues.value = { ...lim };
    limitInitialEnabled.value = lim.enabled;
  } else {
    limitInitialValues.value = emptyResourceLimitValues();
    limitInitialEnabled.value = true;
  }
  limitModalOpen.value = true;
}

async function submitLimit(payload: SaveBillingLimitPayload) {
  savingLimit.value = true;
  try {
    await saveBillingLimitApi({
      ...payload,
      app_id: props.app.id,
    });
    toast.success('应用资源上限已保存并实时生效');
    limitModalOpen.value = false;
    await loadOverview();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存资源上限失败');
  } finally {
    savingLimit.value = false;
  }
}

function formatGBs(v: number): string {
  const n = v || 0;
  if (n >= 1000) return `${n.toFixed(1)} GBs`;
  return `${n.toFixed(2)} GBs`;
}

function formatCount(n: number): string {
  const v = n || 0;
  if (v >= 10000) return `${(v / 10000).toFixed(2).replace(/\.?0+$/, '')}万`;
  return v.toLocaleString('zh-CN');
}

function formatMB(mb: number): string {
  if (mb >= 1024) return `${(mb / 1024).toFixed(2).replace(/\.?0+$/, '')} GB`;
  return `${mb} MB`;
}

function pct(used: number, max: number): number | null {
  if (!max || max <= 0) return null;
  return (used / max) * 100;
}

const activeLimits = computed(() => {
  const l = overview.value?.limits;
  if (!l || !l.enabled) return null;
  return l;
});

const limitScopeLabel = computed(() => {
  const l = activeLimits.value;
  if (!l) return '';
  if (l.scope === 'default_plan') {
    return `默认防刷（最高套餐「${l.ceiling_plan_name || '旗舰版'}」）`;
  }
  return l.scope === 'account' ? '账号全局' : '应用自定义';
});

const maxDBBytes = computed(() => {
  const mb = activeLimits.value?.max_db_storage_mb || activeLimits.value?.max_storage_mb || 0;
  return mb > 0 ? mb * 1024 * 1024 : 0;
});

const maxCloudStorageBytes = computed(() => {
  const mb = activeLimits.value?.max_cloud_storage_mb || 0;
  return mb > 0 ? mb * 1024 * 1024 : 0;
});

const maxStaticBytes = computed(() => {
  const mb = activeLimits.value?.max_static_storage_mb || 0;
  return mb > 0 ? mb * 1024 * 1024 : 0;
});

watch(
  () => [props.workspace, props.app?.id, props.app?.slug],
  () => void loadOverview(),
);
onMounted(() => void loadOverview());
</script>

<template>
  <section class="deck-panel p-5 flex flex-col gap-5">
    <!-- 顶部标题栏：资源周期与操作入口 -->
    <div class="flex flex-wrap items-center justify-between gap-3 border-b pb-3.5" style="border-color: var(--border-line)">
      <div class="flex flex-wrap items-baseline gap-x-2.5 gap-y-1 min-w-0">
        <h2 class="text-sm font-semibold" style="color: var(--text-primary)">资源概况</h2>
        <span class="text-xs" style="color: var(--text-muted)">
          按自然月累计计量（含当前小时实时增量），读写操作 RU/WU 每日零点自动重置
        </span>
      </div>

      <div class="flex flex-wrap items-center gap-2 text-xs">
        <span
          v-if="overview"
          class="font-mono-num px-2.5 py-1 rounded border"
          style="border-color: var(--border-line); background: var(--bg-subtle); color: var(--text-secondary)"
        >
          资源周期：{{ overview.period_start }} ~ {{ overview.period_end }}
        </span>
        <span
          v-if="overview?.active_plan"
          class="inline-flex items-center gap-2 px-2.5 py-1 rounded border font-medium"
          style="border-color: var(--border-line); background: var(--bg-subtle); color: var(--text-primary)"
        >
          <Crown class="w-3.5 h-3.5 text-amber-500" />
          <span>套餐：{{ overview.active_plan.plan_name }}</span>
          <label class="inline-flex items-center gap-1 font-normal cursor-pointer pl-1 border-l" style="border-color: var(--border-line); color: var(--text-secondary)">
            <input
              type="checkbox"
              :checked="overview.active_plan.overage_payg"
              :disabled="togglingOverage"
              @change="toggleOveragePayg(($event.target as HTMLInputElement).checked)"
            />
            <span>超额转按量</span>
          </label>
        </span>
        <button type="button" class="deck-btn deck-btn-sm" @click="planModalOpen = true">
          <Crown class="w-3.5 h-3.5 text-amber-500" />
          修改套餐
        </button>
        <span
          v-if="overview && overview.billing_enabled"
          class="font-mono-num px-2.5 py-1 rounded border"
          style="border-color: var(--border-line); color: var(--text-secondary)"
        >
          本月预估 {{ formatMicroYuan(overview.month_cost_micro, 4) }}
        </span>
        <button type="button" class="deck-btn deck-btn-sm" @click="openLimitModal">
          <SlidersHorizontal class="w-3.5 h-3.5" />
          配置上限
        </button>
        <button type="button" class="deck-btn deck-btn-sm" :disabled="loading" @click="loadOverview">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
      </div>
    </div>

    <!-- 加载骨架 -->
    <div v-if="!overview && loading" class="py-10 text-center text-xs" style="color: var(--text-muted)">
      正在统计应用实时资源用量…
    </div>

    <!-- 四栏资源概况网格 -->
    <div
      v-else-if="overview"
      class="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-4 gap-6"
    >
      <!-- 第 1 栏：云函数 -->
      <div class="flex flex-col gap-4 min-w-0">
        <UsageRingGauge
          title="云函数使用量"
          caption="本月已用"
          :value-text="formatGBs(overview.fn_month_gbs)"
          :limit-text="
            activeLimits?.max_monthly_gbs
              ? `总限额 ${formatCount(activeLimits.max_monthly_gbs)} GBs`
              : activeLimits?.max_daily_gbs
                ? `日限 ${formatGBs(activeLimits.max_daily_gbs)}`
                : overview.fn_month_idle_gbs > 0
                  ? `常驻 ${formatGBs(overview.fn_month_idle_gbs)}`
                  : '按量 · 不限额'
          "
          :percent="
            activeLimits?.max_monthly_gbs
              ? pct(overview.fn_month_gbs, activeLimits.max_monthly_gbs)
              : pct(overview.fn_today_gbs, activeLimits?.max_daily_gbs || 0)
          "
        />
        <div class="flex flex-col gap-3.5 pt-2 border-t" style="border-color: var(--border-line)">
          <UsageMetricBar
            label="调用次数"
            period-tag="本月"
            :percent="
              activeLimits?.max_monthly_invocations
                ? pct(overview.fn_month_invocations, activeLimits.max_monthly_invocations)
                : pct(overview.fn_today_invocations, activeLimits?.max_daily_invocations || 0)
            "
            :summary-text="
              activeLimits?.max_monthly_invocations
                ? `本月已用 ${formatCount(overview.fn_month_invocations)}次，总限额 ${formatCount(activeLimits.max_monthly_invocations)}次`
                : activeLimits?.max_daily_invocations
                  ? `本月 ${formatCount(overview.fn_month_invocations)}次 · 今日 ${formatCount(overview.fn_today_invocations)} / ${formatCount(activeLimits.max_daily_invocations)}次`
                  : `本月已用 ${formatCount(overview.fn_month_invocations)}次，按量不限额`
            "
          />
          <UsageMetricBar
            label="出网流量"
            period-tag="本月"
            :percent="
              activeLimits?.max_monthly_fn_egress_mb
                ? pct(overview.fn_month_egress_bytes, activeLimits.max_monthly_fn_egress_mb * 1024 * 1024)
                : pct(overview.fn_today_egress_bytes, (activeLimits?.max_daily_egress_mb || 0) * 1024 * 1024)
            "
            :summary-text="
              activeLimits?.max_monthly_fn_egress_mb
                ? `本月已用 ${formatBytes(overview.fn_month_egress_bytes)}，总限额 ${formatMB(activeLimits.max_monthly_fn_egress_mb)}`
                : activeLimits?.max_daily_egress_mb
                  ? `本月 ${formatBytes(overview.fn_month_egress_bytes)} · 今日上限 ${formatMB(activeLimits.max_daily_egress_mb)}`
                  : `本月已用 ${formatBytes(overview.fn_month_egress_bytes)}，按量不限额`
            "
          />
        </div>
      </div>

      <!-- 第 2 栏：云数据库（KV + Collections + PG Schema） -->
      <div class="flex flex-col gap-4 min-w-0">
        <UsageRingGauge
          title="云数据库容量"
          caption="当前容量"
          :value-text="formatBytes(overview.db_storage_bytes)"
          :limit-text="
            maxDBBytes > 0
              ? `总限额 ${formatMB(activeLimits!.max_db_storage_mb || activeLimits!.max_storage_mb)}`
              : app.enable_postgres
                ? 'KV + PG · 按量'
                : 'KV / 集合 · 按量'
          "
          :percent="pct(overview.db_storage_bytes, maxDBBytes)"
        />
        <div class="flex flex-col gap-3.5 pt-2 border-t" style="border-color: var(--border-line)">
          <UsageMetricBar
            label="读操作使用量"
            period-tag="每日"
            :percent="pct(overview.db_today_ru, activeLimits?.max_daily_ru || 0)"
            :summary-text="
              activeLimits?.max_daily_ru
                ? `今日已用 ${formatCount(overview.db_today_ru)} RU，今日总限额 ${formatCount(activeLimits.max_daily_ru)} RU`
                : `今日已用 ${formatCount(overview.db_today_ru)} RU（本月 ${formatCount(overview.db_month_ru)} RU）`
            "
          />
          <UsageMetricBar
            label="写操作使用量"
            period-tag="每日"
            :percent="pct(overview.db_today_wu, activeLimits?.max_daily_wu || 0)"
            :summary-text="
              activeLimits?.max_daily_wu
                ? `今日已用 ${formatCount(overview.db_today_wu)} WU，今日总限额 ${formatCount(activeLimits.max_daily_wu)} WU`
                : `今日已用 ${formatCount(overview.db_today_wu)} WU（本月 ${formatCount(overview.db_month_wu)} WU）`
            "
          />
          <UsageMetricBar
            v-if="activeLimits?.max_db_collections || activeLimits?.max_db_indexes || overview.db_collections_count > 0 || overview.db_indexes_count > 0"
            label="集合与索引"
            period-tag="当前"
            :percent="
              activeLimits?.max_db_collections
                ? pct(overview.db_collections_count, activeLimits.max_db_collections)
                : activeLimits?.max_db_indexes
                  ? pct(overview.db_indexes_count, activeLimits.max_db_indexes)
                  : null
            "
            :summary-text="`集合/表 ${overview.db_collections_count}${activeLimits?.max_db_collections ? ' / ' + activeLimits.max_db_collections : ''} · 索引 ${overview.db_indexes_count}${activeLimits?.max_db_indexes ? ' / ' + activeLimits.max_db_indexes : ''}`"
          />
        </div>
      </div>

      <!-- 第 3 栏：内置云存储 -->
      <div class="flex flex-col gap-4 min-w-0">
        <UsageRingGauge
          title="内置云存储容量"
          caption="当前容量"
          :value-text="formatBytes(overview.storage_bytes)"
          :limit-text="
            maxCloudStorageBytes > 0
              ? `总限额 ${formatMB(activeLimits!.max_cloud_storage_mb)}`
              : overview.storage_file_count > 0
                ? `共 ${overview.storage_file_count} 个文件`
                : '暂无存储文件'
          "
          :percent="pct(overview.storage_bytes, maxCloudStorageBytes)"
        />
        <div class="flex flex-col gap-3.5 pt-2 border-t" style="border-color: var(--border-line)">
          <UsageMetricBar
            label="存储上传请求"
            period-tag="本月"
            :percent="pct(overview.storage_month_upload_ops, activeLimits?.max_monthly_storage_upload_ops || 0)"
            :summary-text="
              activeLimits?.max_monthly_storage_upload_ops
                ? `本月已用 ${formatCount(overview.storage_month_upload_ops)}次，总限额 ${formatCount(activeLimits.max_monthly_storage_upload_ops)}次`
                : `本月已用 ${formatCount(overview.storage_month_upload_ops)}次，按量不限额`
            "
          />
          <UsageMetricBar
            label="存储下载请求"
            period-tag="本月"
            :percent="pct(overview.storage_month_download_ops, activeLimits?.max_monthly_storage_download_ops || 0)"
            :summary-text="
              activeLimits?.max_monthly_storage_download_ops
                ? `本月已用 ${formatCount(overview.storage_month_download_ops)}次，总限额 ${formatCount(activeLimits.max_monthly_storage_download_ops)}次`
                : `本月已用 ${formatCount(overview.storage_month_download_ops)}次，按量不限额`
            "
          />
          <UsageMetricBar
            label="下载出网流量"
            period-tag="本月"
            :percent="pct(overview.storage_month_egress_bytes, (activeLimits?.max_monthly_storage_egress_mb || 0) * 1024 * 1024)"
            :summary-text="
              activeLimits?.max_monthly_storage_egress_mb
                ? `本月已用 ${formatBytes(overview.storage_month_egress_bytes)}，总限额 ${formatMB(activeLimits.max_monthly_storage_egress_mb)}`
                : `本月已用 ${formatBytes(overview.storage_month_egress_bytes)}，按量不限额`
            "
          />
        </div>
      </div>

      <!-- 第 4 栏：前端网页托管 -->
      <div class="flex flex-col gap-4 min-w-0">
        <UsageRingGauge
          title="前端网页托管"
          caption="当前容量"
          :value-text="formatBytes(overview.static_bytes)"
          :limit-text="
            maxStaticBytes > 0
              ? `总限额 ${formatMB(activeLimits!.max_static_storage_mb)}`
              : overview.static_file_count > 0
                ? `生效 ${overview.static_file_count} 个文件`
                : '暂未发布站点'
          "
          :percent="pct(overview.static_bytes, maxStaticBytes)"
        />
        <div class="flex flex-col gap-3.5 pt-2 border-t" style="border-color: var(--border-line)">
          <UsageMetricBar
            label="托管出网流量"
            period-tag="本月"
            :percent="pct(overview.static_month_egress_bytes, (activeLimits?.max_monthly_static_egress_mb || 0) * 1024 * 1024)"
            :summary-text="
              activeLimits?.max_monthly_static_egress_mb
                ? `本月已用 ${formatBytes(overview.static_month_egress_bytes)}，总限额 ${formatMB(activeLimits.max_monthly_static_egress_mb)}`
                : `本月已用 ${formatBytes(overview.static_month_egress_bytes)}，按量不限额`
            "
          />
          <UsageMetricBar
            label="静态访问次数"
            period-tag="本月"
            :summary-text="`本月已用 ${formatCount(overview.static_month_requests)}次`"
            :hint="limitScopeLabel ? `当前生效防刷规则：${limitScopeLabel}资源上限` : ''"
          />
        </div>
      </div>
    </div>

    <!-- 应用级资源上限快捷配置弹窗（四大类十四项） -->
    <ResourceLimitModal
      :open="limitModalOpen"
      :saving="savingLimit"
      title="配置应用防刷资源上限"
      :subtitle="`应用 ${app.slug} · 默认上限与最高套餐「${overview?.limits?.ceiling_plan_name || '旗舰版'}」一致，填 0 表示沿用最高套餐上限`"
      :show-scope-selector="false"
      :initial-app-id="app.id"
      :initial-enabled="limitInitialEnabled"
      :initial-values="limitInitialValues"
      @close="limitModalOpen = false"
      @submit="submitLimit"
    />

    <!-- 应用级套餐切换与超额策略管理弹窗 -->
    <AppPlanModal
      :open="planModalOpen"
      :app-id="app.id"
      :app-slug="app.slug"
      @close="planModalOpen = false"
      @changed="loadOverview"
    />
  </section>
</template>
