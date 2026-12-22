<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue';
import { RefreshCw, SlidersHorizontal } from 'lucide-vue-next';
import type { AppItem } from '@/types/api';
import {
  formatBytes,
  formatMicroYuan,
  type AppUsageOverview,
} from '@/types/billing';
import { getAppUsageOverviewApi } from '@/api/apps';
import { saveBillingLimitApi } from '@/api/billing';
import { useToast } from '@/composables/useToast';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';
import UsageRingGauge from './UsageRingGauge.vue';
import UsageMetricBar from './UsageMetricBar.vue';

const props = defineProps<{
  workspace: string;
  app: AppItem;
}>();

const toast = useToast();
const loading = ref(false);
const overview = ref<AppUsageOverview | null>(null);

// 应用级每日上限快速配置弹框
const limitModalOpen = ref(false);
const savingLimit = ref(false);
const limitForm = reactive({
  max_daily_gbs: 0,
  max_daily_invocations: 0,
  max_daily_egress_mb: 0,
  max_daily_ru: 0,
  max_daily_wu: 0,
  max_storage_mb: 0,
  enabled: true,
});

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
    limitForm.max_daily_gbs = lim.max_daily_gbs;
    limitForm.max_daily_invocations = lim.max_daily_invocations;
    limitForm.max_daily_egress_mb = lim.max_daily_egress_mb;
    limitForm.max_daily_ru = lim.max_daily_ru;
    limitForm.max_daily_wu = lim.max_daily_wu;
    limitForm.max_storage_mb = lim.max_storage_mb;
    limitForm.enabled = lim.enabled;
  } else {
    limitForm.max_daily_gbs = 0;
    limitForm.max_daily_invocations = 0;
    limitForm.max_daily_egress_mb = 0;
    limitForm.max_daily_ru = 0;
    limitForm.max_daily_wu = 0;
    limitForm.max_storage_mb = 0;
    limitForm.enabled = true;
  }
  limitModalOpen.value = true;
}

async function submitLimit() {
  savingLimit.value = true;
  try {
    await saveBillingLimitApi({
      app_id: props.app.id,
      max_daily_gbs: Number(limitForm.max_daily_gbs) || 0,
      max_daily_invocations: Number(limitForm.max_daily_invocations) || 0,
      max_daily_egress_mb: Number(limitForm.max_daily_egress_mb) || 0,
      max_daily_ru: Number(limitForm.max_daily_ru) || 0,
      max_daily_wu: Number(limitForm.max_daily_wu) || 0,
      max_storage_mb: Number(limitForm.max_storage_mb) || 0,
      enabled: limitForm.enabled,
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
  return l.scope === 'account' ? '账号全局' : '应用';
});

const totalCapacityBytes = computed(() => {
  const o = overview.value;
  if (!o) return 0;
  return (o.db_storage_bytes || 0) + (o.storage_bytes || 0) + (o.static_bytes || 0);
});

const maxStorageBytes = computed(() => {
  const mb = activeLimits.value?.max_storage_mb || 0;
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
            activeLimits?.max_daily_gbs
              ? `每日上限 ${formatGBs(activeLimits.max_daily_gbs)}`
              : overview.fn_month_idle_gbs > 0
                ? `常驻保活 ${formatGBs(overview.fn_month_idle_gbs)}`
                : '按量计费 · 不限额'
          "
          :percent="pct(overview.fn_today_gbs, activeLimits?.max_daily_gbs || 0)"
        />
        <div class="flex flex-col gap-3.5 pt-2 border-t" style="border-color: var(--border-line)">
          <UsageMetricBar
            label="调用次数"
            period-tag="本月"
            :percent="pct(overview.fn_today_invocations, activeLimits?.max_daily_invocations || 0)"
            :summary-text="
              activeLimits?.max_daily_invocations
                ? `本月 ${formatCount(overview.fn_month_invocations)}次 · 今日 ${formatCount(overview.fn_today_invocations)} / ${formatCount(activeLimits.max_daily_invocations)}次`
                : `本月已用 ${formatCount(overview.fn_month_invocations)}次，按量不限额`
            "
          />
          <UsageMetricBar
            label="出网流量"
            period-tag="本月"
            :percent="pct(overview.fn_today_egress_bytes, (activeLimits?.max_daily_egress_mb || 0) * 1024 * 1024)"
            :summary-text="
              activeLimits?.max_daily_egress_mb
                ? `本月 ${formatBytes(overview.fn_month_egress_bytes)} · 今日合计上限 ${formatMB(activeLimits.max_daily_egress_mb)}`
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
            maxStorageBytes > 0
              ? `总存储上限 ${formatMB(activeLimits!.max_storage_mb)}`
              : app.enable_postgres
                ? 'KV + 独立 PG · 按量'
                : '内置 KV / 集合 · 按量'
          "
          :percent="pct(totalCapacityBytes, maxStorageBytes)"
        />
        <div class="flex flex-col gap-3.5 pt-2 border-t" style="border-color: var(--border-line)">
          <UsageMetricBar
            label="读操作使用量"
            period-tag="每日"
            :percent="pct(overview.db_today_ru, activeLimits?.max_daily_ru || 0)"
            :summary-text="
              activeLimits?.max_daily_ru
                ? `今日已用 ${formatCount(overview.db_today_ru)} RU，今日上限 ${formatCount(activeLimits.max_daily_ru)} RU`
                : `今日已用 ${formatCount(overview.db_today_ru)} RU（本月 ${formatCount(overview.db_month_ru)} RU）`
            "
          />
          <UsageMetricBar
            label="写操作使用量"
            period-tag="每日"
            :percent="pct(overview.db_today_wu, activeLimits?.max_daily_wu || 0)"
            :summary-text="
              activeLimits?.max_daily_wu
                ? `今日已用 ${formatCount(overview.db_today_wu)} WU，今日上限 ${formatCount(activeLimits.max_daily_wu)} WU`
                : `今日已用 ${formatCount(overview.db_today_wu)} WU（本月 ${formatCount(overview.db_month_wu)} WU）`
            "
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
            overview.storage_file_count > 0
              ? `共 ${overview.storage_file_count} 个文件`
              : '暂无存储文件'
          "
          :percent="pct(overview.storage_bytes, maxStorageBytes)"
        />
        <div class="flex flex-col gap-3.5 pt-2 border-t" style="border-color: var(--border-line)">
          <UsageMetricBar
            label="存储上传请求"
            period-tag="本月"
            :summary-text="`本月已用 ${formatCount(overview.storage_month_upload_ops)}次，按量不限额`"
          />
          <UsageMetricBar
            label="存储下载请求"
            period-tag="本月"
            :summary-text="`本月已用 ${formatCount(overview.storage_month_download_ops)}次，按量不限额`"
          />
          <UsageMetricBar
            label="下载出网流量"
            period-tag="本月"
            :summary-text="`本月已用 ${formatBytes(overview.storage_month_egress_bytes)}，按量不限额`"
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
            overview.static_file_count > 0
              ? `生效 ${overview.static_file_count} 个静态文件`
              : '尚未发布静态站点'
          "
          :percent="pct(overview.static_bytes, maxStorageBytes)"
        />
        <div class="flex flex-col gap-3.5 pt-2 border-t" style="border-color: var(--border-line)">
          <UsageMetricBar
            label="托管出网流量"
            period-tag="本月"
            :summary-text="`本月已用 ${formatBytes(overview.static_month_egress_bytes)}，按量不限额`"
          />
          <UsageMetricBar
            label="静态访问次数"
            period-tag="本月"
            :summary-text="`本月已用 ${formatCount(overview.static_month_requests)}次，按量不限额`"
            :hint="limitScopeLabel ? `当前生效防刷规则：${limitScopeLabel}每日上限` : ''"
          />
        </div>
      </div>
    </div>

    <!-- 应用级每日资源上限快捷配置弹窗 -->
    <BaseModal
      :open="limitModalOpen"
      title="配置应用资源上限（防刷护栏）"
      :subtitle="`应用 ${app.slug} · 填 0 表示不限制，每日零点自动重置`"
      width="md"
      @close="limitModalOpen = false"
    >
      <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
        <FormField label="云函数每日资源上限 (GBs)" hint="0 表示不限">
          <input v-model.number="limitForm.max_daily_gbs" type="number" min="0" step="1" class="deck-input font-mono-num" />
        </FormField>
        <FormField label="云函数每日调用上限 (次)" hint="0 表示不限">
          <input v-model.number="limitForm.max_daily_invocations" type="number" min="0" step="100" class="deck-input font-mono-num" />
        </FormField>
        <FormField label="每日总出网流量上限 (MB)" hint="含函数、云存储与静态托管">
          <input v-model.number="limitForm.max_daily_egress_mb" type="number" min="0" step="10" class="deck-input font-mono-num" />
        </FormField>
        <FormField label="总存储容量上限 (MB)" hint="含数据库、云存储与静态站点">
          <input v-model.number="limitForm.max_storage_mb" type="number" min="0" step="10" class="deck-input font-mono-num" />
        </FormField>
        <FormField label="每日读操作上限 (RU)" hint="每日零点重置，0 表示不限">
          <input v-model.number="limitForm.max_daily_ru" type="number" min="0" step="100" class="deck-input font-mono-num" />
        </FormField>
        <FormField label="每日写操作上限 (WU)" hint="每日零点重置，0 表示不限">
          <input v-model.number="limitForm.max_daily_wu" type="number" min="0" step="100" class="deck-input font-mono-num" />
        </FormField>
      </div>
      <label class="mt-3 flex items-center gap-2 text-xs cursor-pointer">
        <input v-model="limitForm.enabled" type="checkbox" />
        <span>启用该应用防刷上限保护</span>
      </label>

      <template #footer>
        <button type="button" class="deck-btn" @click="limitModalOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="savingLimit" @click="submitLimit">
          {{ savingLimit ? '保存中...' : '保存上限' }}
        </button>
      </template>
    </BaseModal>
  </section>
</template>
