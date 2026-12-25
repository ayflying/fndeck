<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue';
import { Crown, RefreshCw } from 'lucide-vue-next';
import type { AppItem } from '@/types/api';
import {
  formatBytes,
  formatMicroYuan,
  formatQuotaCount,
  formatQuotaMB,
  type AppUsageOverview,
} from '@/types/billing';
import { getAppUsageOverviewApi } from '@/api/apps';
import { updateAppSubscriptionApi } from '@/api/billing';
import { useToast } from '@/composables/useToast';
import AppPlanModal from '@/components/app/AppPlanModal.vue';
import HelpTip from '@/components/ui/HelpTip.vue';
import UsageRingGauge from './UsageRingGauge.vue';
import UsageMetricBar from './UsageMetricBar.vue';

const props = defineProps<{
  workspace: string;
  app: AppItem;
}>();

const toast = useToast();
const loading = ref(false);
const overview = ref<AppUsageOverview | null>(null);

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

function formatGBs(v: number): string {
  const n = v || 0;
  if (n >= 1000) return `${n.toFixed(1)} GBs`;
  return `${n.toFixed(2)} GBs`;
}

function formatVCPUs(v: number): string {
  const n = v || 0;
  if (n >= 1000) return `${n.toFixed(1)} vCPUs`;
  return `${n.toFixed(2)} vCPUs`;
}

const formatCount = (n: number) => formatQuotaCount(n, '0');
const formatMB = (mb: number) => formatQuotaMB(mb, '0 MB');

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
  const plan = overview.value?.active_plan;
  const name = activeLimits.value?.ceiling_plan_name || plan?.plan_name || '免费版';
  if (plan?.overage_payg) {
    return `套餐「${name}」配额（超额自动转按量计费）`;
  }
  return `套餐「${name}」配额（用完即拦截）`;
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
          <label
            class="inline-flex items-center gap-1 font-normal cursor-pointer pl-1 border-l"
            style="border-color: var(--border-line); color: var(--text-secondary)"
          >
            <input
              type="checkbox"
              :checked="overview.active_plan.overage_payg"
              :disabled="togglingOverage"
              @change="toggleOveragePayg(($event.target as HTMLInputElement).checked)"
            />
            <span>超额转按量</span>
          </label>
          <HelpTip
            title="超额转按量计费"
            :lines="[
              '勾选后：当应用某项套餐额度用满时，超出部分自动按量计费（从账户体验金或余额扣减），服务不中断。',
              '取消勾选：达到套餐限额后直接拦截请求（返回 429），避免产生计划外按量费用。',
            ]"
            aria-label="查看超额转按量说明"
          />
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

    <template v-else-if="overview">
      <!-- 上半区：6 项核心动态消耗统一采用圆环图形展示（手机 2×3 / 平板 3×2 / 桌面 6×1） -->
      <div class="grid grid-cols-2 md:grid-cols-3 xl:grid-cols-6 gap-4">
        <!-- 1. CPU 使用量 -->
        <UsageRingGauge
          title="CPU 使用量"
          caption="本月已用"
          :value-text="formatVCPUs(overview.fn_month_vcpu_sec)"
          tip-title="云函数 CPU 使用量（vCPUs）如何计算？"
          :tip-lines="[
            '公式：有效活跃副本数 × 实例配置 CPU 核数（vCPU）× 容器实际活跃时长（秒）。',
            '与内存 GBs 共享同应用并发去重与冷启动剔除机制，前端静态网页直出不消耗本项额度。',
          ]"
          tip-example="例：0.5 核应用活跃 10 分钟 = 0.5 × 600 = 300 vCPUs；若调高至 2 核则为 1200 vCPUs。"
          :limit-text="
            activeLimits?.max_monthly_vcpu_sec
              ? `总限额 ${formatCount(activeLimits.max_monthly_vcpu_sec)} vCPUs`
              : activeLimits?.max_daily_vcpu_sec
                ? `日限 ${formatVCPUs(activeLimits.max_daily_vcpu_sec)}`
                : '按量 · 不限额'
          "
          :percent="
            activeLimits?.max_monthly_vcpu_sec
              ? pct(overview.fn_month_vcpu_sec, activeLimits.max_monthly_vcpu_sec)
              : pct(overview.fn_today_vcpu_sec, activeLimits?.max_daily_vcpu_sec || 0)
          "
        />

        <!-- 2. 内存使用量 -->
        <UsageRingGauge
          title="内存使用量"
          caption="本月已用"
          :value-text="formatGBs(overview.fn_month_gbs)"
          tip-title="云函数内存使用量（GBs）如何计算？"
          :tip-lines="[
            '云函数算力采用标准 Serverless 容器双维度计费：CPU（vCPUs）与内存（GBs）分别按配置规格独立计量。',
            '内存公式：有效活跃副本数 × 实例配置内存（GB）× 容器实际活跃时长（秒）。',
            '同应用并发去重：同一容器同时承载多条 HTTP / WebSocket / SSE 并发连接时，只按容器活跃并集计 1 份，不按连接数叠加，且剔除冷启动等待。',
          ]"
          tip-example="例：0.5 核 / 256 MB 应用 10 人同时在线 10 分钟 = 内存 0.25×600 = 150 GBs，CPU 0.5×600 = 300 vCPUs。"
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

        <!-- 3. 函数调用次数 -->
        <UsageRingGauge
          title="函数调用次数"
          caption="本月已用"
          :value-text="`${formatCount(overview.fn_month_invocations)} 次`"
          :tip-lines="[
            '每次成功转发至后端应用容器的 HTTP 请求或 WebSocket 握手记为 1 次调用。',
            '前端静态网页直出、以及被网关限流/鉴权拦截的请求均不计入调用次数。',
          ]"
          :limit-text="
            activeLimits?.max_monthly_invocations
              ? `总限额 ${formatCount(activeLimits.max_monthly_invocations)} 次`
              : activeLimits?.max_daily_invocations
                ? `今日 ${formatCount(overview.fn_today_invocations)} / ${formatCount(activeLimits.max_daily_invocations)}`
                : '按量 · 不限额'
          "
          :percent="
            activeLimits?.max_monthly_invocations
              ? pct(overview.fn_month_invocations, activeLimits.max_monthly_invocations)
              : pct(overview.fn_today_invocations, activeLimits?.max_daily_invocations || 0)
          "
        />

        <!-- 4. 函数出网流量 -->
        <UsageRingGauge
          title="函数出网流量"
          caption="本月已用"
          :value-text="formatBytes(overview.fn_month_egress_bytes)"
          :tip-lines="[
            '统计后端云函数返回给客户端的响应体下行流量（1 GB = 1024 MB）。',
            '请求入站流量不计费；内置云存储与前端网页托管的流量单独核算，不重复计入此处。',
          ]"
          :limit-text="
            activeLimits?.max_monthly_fn_egress_mb
              ? `总限额 ${formatMB(activeLimits.max_monthly_fn_egress_mb)}`
              : activeLimits?.max_daily_egress_mb
                ? `日限 ${formatMB(activeLimits.max_daily_egress_mb)}`
                : '按量 · 不限额'
          "
          :percent="
            activeLimits?.max_monthly_fn_egress_mb
              ? pct(overview.fn_month_egress_bytes, activeLimits.max_monthly_fn_egress_mb * 1024 * 1024)
              : pct(overview.fn_today_egress_bytes, (activeLimits?.max_daily_egress_mb || 0) * 1024 * 1024)
          "
        />

        <!-- 5. 托管出网流量 -->
        <UsageRingGauge
          title="托管出网流量"
          caption="本月已用"
          :value-text="formatBytes(overview.static_month_egress_bytes)"
          :tip-lines="[
            '统计前端静态网页托管资源（HTML / JS / CSS / 图片等）返回给访问者的下行出网流量。',
            '静态资源由网关直接输出，与后端云函数流量独立计量，不启动应用容器。',
          ]"
          :limit-text="
            activeLimits?.max_monthly_static_egress_mb
              ? `总限额 ${formatMB(activeLimits.max_monthly_static_egress_mb)}`
              : '按量 · 不限额'
          "
          :percent="pct(overview.static_month_egress_bytes, (activeLimits?.max_monthly_static_egress_mb || 0) * 1024 * 1024)"
        />

        <!-- 6. 静态访问次数 -->
        <UsageRingGauge
          title="静态访问次数"
          caption="本月访问"
          :value-text="`${formatCount(overview.static_month_requests)} 次`"
          :tip-lines="[
            '统计前端静态网页托管的月度请求次数（包含页面与静态资源文件访问）。',
            '不消耗云函数调用次数与容器算力，当前不设次数上限。',
          ]"
          limit-text="不计函数额度"
          :percent="null"
        />
      </div>

      <!-- 下半区：容量与数据/存储明细进度条（三栏紧凑分组，不与上方 6 项重复） -->
      <div
        class="grid grid-cols-1 md:grid-cols-3 gap-6 pt-4 border-t"
        style="border-color: var(--border-line)"
      >
        <!-- 第 1 栏：云数据库（KV + Collections + PG Schema） -->
        <div class="flex flex-col gap-3.5 min-w-0">
          <div class="text-xs font-semibold" style="color: var(--text-primary)">云数据库</div>
          <UsageMetricBar
            label="数据库容量"
            period-tag="当前"
            :tip-lines="[
              '实时汇总当前应用在内置数据层的磁盘占用，包含：KV 键值存储、轻量集合文档（Collections）及已开通的独立 PostgreSQL Schema。',
              '清理无用表数据或过期 KV 后，当前占用容量会自动下降。',
            ]"
            :percent="pct(overview.db_storage_bytes, maxDBBytes)"
            :summary-text="
              maxDBBytes > 0
                ? `当前已用 ${formatBytes(overview.db_storage_bytes)}，总限额 ${formatMB(activeLimits!.max_db_storage_mb || activeLimits!.max_storage_mb)}`
                : `当前已用 ${formatBytes(overview.db_storage_bytes)}（${app.enable_postgres ? 'KV + PG' : 'KV / 集合'} · 按量）`
            "
          />
          <UsageMetricBar
            label="读操作使用量"
            period-tag="每日"
            tip-title="读操作使用量（RU）说明"
            :tip-lines="[
              'RU（Read Unit）为内置数据库读操作计量单位：按单次读取返回数据量每 4 KB 向上取整（不足 4 KB 计 1 RU）。',
              '覆盖 KV 读取/列表、集合查询以及经网关执行的只读 SQL（SELECT / SHOW / EXPLAIN）；每日 00:00 自动清零重置。',
            ]"
            tip-example="例：读取 1 条 6 KB 文档计 2 RU；读取 500 B 键值计 1 RU。"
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
            tip-title="写操作使用量（WU）说明"
            :tip-lines="[
              'WU（Write Unit）为内置数据库写操作计量单位：按单次写入数据量每 1 KB 向上取整（不足 1 KB 计 1 WU）。',
              '覆盖 KV 写入/删除、集合增删改以及经网关执行的写入 SQL；每日 00:00 自动清零重置。',
            ]"
            tip-example="例：写入 2.5 KB 数据计 3 WU；写入或删除 200 B 计 1 WU。"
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

        <!-- 第 2 栏：内置云存储 -->
        <div class="flex flex-col gap-3.5 min-w-0">
          <div class="text-xs font-semibold" style="color: var(--text-primary)">内置云存储</div>
          <UsageMetricBar
            label="云存储容量"
            period-tag="当前"
            :tip-lines="[
              '存放应用运行期与控制台上传的业务文件（图片、音视频、导出附件等）的实际体积。',
              '支持公开直链或签名访问，与「前端网页托管」相互独立、各自计量。',
            ]"
            :percent="pct(overview.storage_bytes, maxCloudStorageBytes)"
            :summary-text="
              maxCloudStorageBytes > 0
                ? `当前已用 ${formatBytes(overview.storage_bytes)}，总限额 ${formatMB(activeLimits!.max_cloud_storage_mb)}（共 ${overview.storage_file_count} 个文件）`
                : overview.storage_file_count > 0
                  ? `当前已用 ${formatBytes(overview.storage_bytes)}（共 ${overview.storage_file_count} 个文件）`
                  : '暂无存储文件'
            "
          />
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

        <!-- 第 3 栏：前端网页托管容量与生效策略 -->
        <div class="flex flex-col gap-3.5 min-w-0">
          <div class="text-xs font-semibold" style="color: var(--text-primary)">前端网页托管</div>
          <UsageMetricBar
            label="静态站点容量"
            period-tag="当前"
            :tip-lines="[
              '仅统计当前生效静态站点的文件总大小（单活目录，重新发布自动替换旧文件，不保留历史副本占空间）。',
              '访问静态页面由网关直接输出，不启动后端容器，不消耗云函数 GBs 与调用次数。',
            ]"
            :percent="pct(overview.static_bytes, maxStaticBytes)"
            :summary-text="
              maxStaticBytes > 0
                ? `当前已用 ${formatBytes(overview.static_bytes)}，总限额 ${formatMB(activeLimits!.max_static_storage_mb)}（生效 ${overview.static_file_count} 个文件）`
                : overview.static_file_count > 0
                  ? `当前已用 ${formatBytes(overview.static_bytes)}（生效 ${overview.static_file_count} 个文件）`
                  : '暂未发布站点'
            "
            :hint="limitScopeLabel ? `当前生效限额：${limitScopeLabel}` : ''"
          />
        </div>
      </div>
    </template>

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
