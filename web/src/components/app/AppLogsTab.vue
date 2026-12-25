<script setup lang="ts">
import { computed, nextTick, onMounted, ref, shallowRef, watch } from 'vue';
import type { EChartsCoreOption } from 'echarts/core';
import { ExternalLink, RefreshCw, Search, X } from 'lucide-vue-next';
import {
  getAppAccessLogsApi,
  getAppAccessStatsApi,
  getAppLogsApi,
  type LogCategoryFilter,
  type LogStatusFilter,
  type LogTimeRange,
} from '@/api/apps';
import type { AppCostAnalysis, CategorySummary } from '@/types/api';
import MonitorChart from '@/components/monitor/MonitorChart.vue';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';

const props = defineProps<{
  workspace: string;
  appSlug: string;
  otlpExternalUrlTpl?: string;
}>();

const { isSuperAdmin } = useSession();
const toast = useToast();

const activePanel = ref<'analysis' | 'console'>('analysis');

// 费用去向与访问日志（全部直连 Hub 代理的 OpenObserve SQL，无前端自动轮询）
const timeRange = ref<LogTimeRange>('1h');
const categoryFilter = ref<LogCategoryFilter>('all');
const statusFilter = ref<LogStatusFilter>('all');
const accessKeyword = ref('');
const chartMetric = ref<'events' | 'egress' | 'data'>('events');
const rankTab = ref<'egress' | 'latency' | 'data'>('egress');
const analysis = shallowRef<AppCostAnalysis | null>(null);
const analysisLoading = ref(false);
const accessLogs = shallowRef<Array<Record<string, unknown>>>([]);
const accessLogsLoading = ref(false);
const loadingMore = ref(false);
const hasMore = ref(false);
const expandedRow = ref<number | null>(null);
const selectedBucket = ref<{ label: string; from: string; to: string } | null>(null);
const logsSectionRef = ref<HTMLElement | null>(null);
const pageSize = 50;

// 实时运行 / 构建日志
const logType = ref<'runtime' | 'build'>('runtime');
const consoleLines = shallowRef<string[]>([]);
const consoleLoading = ref(false);
const consoleKeyword = ref('');

const rangeOptions: ReadonlyArray<{ key: LogTimeRange; label: string }> = [
  { key: '15m', label: '15 分钟' },
  { key: '1h', label: '1 小时' },
  { key: '6h', label: '6 小时' },
  { key: '24h', label: '24 小时' },
  { key: '7d', label: '7 天' },
];

const categoryOptions: ReadonlyArray<{ key: LogCategoryFilter; label: string }> = [
  { key: 'all', label: '全部分类' },
  { key: 'fn', label: '云函数' },
  { key: 'cron', label: '定时任务' },
  { key: 'static', label: '静态托管' },
  { key: 'data', label: '数据读写' },
  { key: 'storage', label: '云存储' },
];

const statusOptions: ReadonlyArray<{ key: LogStatusFilter; label: string }> = [
  { key: 'all', label: '全部状态' },
  { key: 'error', label: '异常 4xx/5xx' },
  { key: '5xx', label: '仅 5xx' },
];

const categoryMeta: Record<string, { label: string; color: string }> = {
  fn: { label: '云函数', color: '#2563eb' },
  cron: { label: '定时任务', color: '#7c3aed' },
  static: { label: '静态托管', color: '#0d9488' },
  data: { label: '数据读写', color: '#d97706' },
  storage: { label: '云存储', color: '#0284c7' },
};

const filteredConsoleLines = computed(() => {
  const kw = consoleKeyword.value.trim().toLowerCase();
  if (!kw) return consoleLines.value;
  return consoleLines.value.filter((l) => l.toLowerCase().includes(kw));
});

// 外部观测台直链仅对超级管理员展示，普通租户只在控制台内按应用隔离查看
const externalObserveUrl = computed(() => {
  if (!isSuperAdmin.value || !props.otlpExternalUrlTpl) return '';
  return props.otlpExternalUrlTpl
    .replace('{app}', encodeURIComponent(props.appSlug))
    .replace('{workspace}', encodeURIComponent(props.workspace));
});

const categoryMap = computed(() => {
  const map: Record<string, CategorySummary> = {};
  for (const item of analysis.value?.categories || []) {
    map[item.category] = item;
  }
  return map;
});

const fnTotal = computed(() => {
  const fn = categoryMap.value.fn;
  const cron = categoryMap.value.cron;
  const count = (fn?.count || 0) + (cron?.count || 0);
  const errors = (fn?.errors || 0) + (cron?.errors || 0);
  const egress = (fn?.egress_bytes || 0) + (cron?.egress_bytes || 0);
  const avgMs =
    count > 0
      ? Math.round((((fn?.avg_ms || 0) * (fn?.count || 0) + (cron?.avg_ms || 0) * (cron?.count || 0)) / count) * 10) /
        10
      : 0;
  return { count, errors, egress, avgMs };
});

const trendChartOption = computed<EChartsCoreOption>(() => {
  const list = analysis.value?.series || [];
  const labels = list.map((pt) => pt.time);

  const tooltip = {
    trigger: 'axis',
    axisPointer: { type: 'shadow' },
    backgroundColor: 'var(--bg-surface)',
    borderColor: 'var(--border-line)',
    textStyle: { color: 'var(--text-primary)', fontSize: 12 },
    formatter: (params: unknown) => {
      const items = Array.isArray(params) ? params : [params];
      const idx = (items[0] as { dataIndex?: number })?.dataIndex ?? -1;
      const pt = list[idx];
      if (!pt) return '';
      const okCount = Math.max(0, pt.count - pt.errors);
      return [
        `<div style="font-weight:600;margin-bottom:4px">${pt.time}</div>`,
        `<div>总事件：<b>${pt.count}</b>（正常 ${okCount} · 异常 <span style="color:${pt.errors > 0 ? '#dc2626' : 'inherit'}">${pt.errors}</span>）</div>`,
        `<div>出网流量：<b>${formatBytes(pt.egress_bytes)}</b></div>`,
        `<div>读写单元：<b>${pt.data_units}</b>（RU+WU）</div>`,
        pt.count > 0 ? `<div style="margin-top:4px;font-size:11px;opacity:0.75">点击柱子定位该时段明细</div>` : '',
      ].join('');
    },
  };

  const baseAxis = {
    grid: { left: 50, right: 16, top: 30, bottom: 26 },
    xAxis: {
      type: 'category',
      data: labels,
      axisLine: { lineStyle: { color: 'var(--border-line)' } },
      axisTick: { show: false },
      axisLabel: { color: 'var(--text-muted)', fontSize: 11, hideOverlap: true },
    },
  };

  if (chartMetric.value === 'egress') {
    const maxBytes = Math.max(0, ...list.map((p) => p.egress_bytes));
    const useMB = maxBytes >= 1024 * 1024;
    const useKB = !useMB && maxBytes >= 1024;
    const divisor = useMB ? 1024 * 1024 : useKB ? 1024 : 1;
    const unit = useMB ? 'MB' : useKB ? 'KB' : 'B';
    return {
      ...baseAxis,
      tooltip,
      legend: { top: 0, right: 8, textStyle: { color: 'var(--text-secondary)', fontSize: 11 } },
      yAxis: {
        type: 'value',
        minInterval: 1,
        splitLine: { lineStyle: { color: 'var(--border-line)', type: 'dashed' } },
        axisLabel: { color: 'var(--text-muted)', fontSize: 11, formatter: (v: number) => `${v} ${unit}` },
      },
      series: [
        {
          name: `出网流量 (${unit})`,
          type: 'bar',
          barMaxWidth: 20,
          cursor: 'pointer',
          itemStyle: { color: '#0284c7', borderRadius: [3, 3, 0, 0] },
          data: list.map((pt) => Number((pt.egress_bytes / divisor).toFixed(useMB ? 2 : useKB ? 1 : 0))),
        },
      ],
    };
  }

  if (chartMetric.value === 'data') {
    return {
      ...baseAxis,
      tooltip,
      legend: { top: 0, right: 8, textStyle: { color: 'var(--text-secondary)', fontSize: 11 } },
      yAxis: {
        type: 'value',
        minInterval: 1,
        splitLine: { lineStyle: { color: 'var(--border-line)', type: 'dashed' } },
        axisLabel: { color: 'var(--text-muted)', fontSize: 11 },
      },
      series: [
        {
          name: '读写单元 (RU+WU)',
          type: 'bar',
          barMaxWidth: 20,
          cursor: 'pointer',
          itemStyle: { color: '#d97706', borderRadius: [3, 3, 0, 0] },
          data: list.map((pt) => pt.data_units),
        },
      ],
    };
  }

  return {
    ...baseAxis,
    tooltip,
    legend: { top: 0, right: 8, textStyle: { color: 'var(--text-secondary)', fontSize: 11 } },
    yAxis: {
      type: 'value',
      minInterval: 1,
      splitLine: { lineStyle: { color: 'var(--border-line)', type: 'dashed' } },
      axisLabel: { color: 'var(--text-muted)', fontSize: 11 },
    },
    series: [
      {
        name: '正常事件',
        type: 'bar',
        stack: 'events',
        barMaxWidth: 20,
        barMinHeight: 3,
        cursor: 'pointer',
        itemStyle: { color: 'var(--accent)', borderRadius: [2, 2, 0, 0] },
        data: list.map((pt) => {
          const ok = Math.max(0, pt.count - pt.errors);
          return ok > 0 ? ok : null;
        }),
      },
      {
        name: '异常事件',
        type: 'bar',
        stack: 'events',
        barMaxWidth: 20,
        barMinHeight: 4,
        cursor: 'pointer',
        itemStyle: { color: 'var(--danger)', borderRadius: [3, 3, 0, 0] },
        data: list.map((pt) => (pt.errors > 0 ? pt.errors : null)),
      },
    ],
  };
});

function formatBytes(bytes: unknown): string {
  const n = Number(bytes || 0);
  if (!Number.isFinite(n) || n <= 0) return '0 B';
  if (n < 1024) return `${Math.round(n)} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  if (n < 1024 * 1024 * 1024) return `${(n / 1024 / 1024).toFixed(2)} MB`;
  return `${(n / 1024 / 1024 / 1024).toFixed(2)} GB`;
}

function formatMs(ms: unknown): string {
  const n = Number(ms || 0);
  if (!Number.isFinite(n) || n <= 0) return '-';
  if (n >= 1000) return `${(n / 1000).toFixed(2)} s`;
  return `${n.toFixed(1)} ms`;
}

function formatLogTime(raw: unknown): string {
  if (raw == null || raw === '') return '-';
  const num = Number(raw);
  let date: Date;
  if (Number.isFinite(num) && num > 1e11) {
    // OpenObserve _timestamp 为微秒（16 位），也兼容毫秒（13 位）与纳秒（19 位）
    let ms = num;
    if (num > 1e17) ms = Math.floor(num / 1e6);
    else if (num > 1e14) ms = Math.floor(num / 1e3);
    date = new Date(ms);
  } else {
    date = new Date(String(raw));
  }
  if (Number.isNaN(date.getTime())) return String(raw);
  const pad = (v: number) => String(v).padStart(2, '0');
  return `${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
}

function statusClass(code: unknown): string {
  const n = Number(code || 0);
  if (n >= 500) return 'text-red-500 font-semibold';
  if (n >= 400) return 'text-amber-500 font-semibold';
  if (n >= 200) return 'text-emerald-600 dark:text-emerald-400';
  return '';
}

function categoryBadge(cat: unknown): { label: string; color: string } {
  const key = String(cat || 'fn').toLowerCase();
  return categoryMeta[key] || { label: key || '访问', color: '#64748b' };
}

async function loadAnalysis() {
  analysisLoading.value = true;
  try {
    analysis.value = (await getAppAccessStatsApi(props.workspace, props.appSlug, timeRange.value)).stats;
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载费用与访问分析失败');
  } finally {
    analysisLoading.value = false;
  }
}

function isErrorStatus(code: unknown): boolean {
  const n = Number(code || 0);
  return Number.isFinite(n) && n >= 400;
}

function formatBucketRangeLabel(startISO: string, endISO: string, fallback: string): string {
  const s = new Date(startISO);
  const e = new Date(endISO);
  if (Number.isNaN(s.getTime()) || Number.isNaN(e.getTime())) return fallback;
  const pad = (v: number) => String(v).padStart(2, '0');
  const fmt = (d: Date) =>
    timeRange.value === '24h' || timeRange.value === '7d'
      ? `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
      : `${pad(d.getHours())}:${pad(d.getMinutes())}`;
  return `${fmt(s)} ~ ${fmt(e)}`;
}

async function scrollToLogsSection() {
  await nextTick();
  logsSectionRef.value?.scrollIntoView({ behavior: 'smooth', block: 'start' });
}

async function loadAccessLogs(append = false, autoExpandFirst = false) {
  if (append) {
    loadingMore.value = true;
  } else {
    accessLogsLoading.value = true;
    expandedRow.value = null;
  }
  try {
    const offset = append ? accessLogs.value.length : 0;
    const res = await getAppAccessLogsApi(props.workspace, props.appSlug, {
      range: timeRange.value,
      from: selectedBucket.value?.from,
      to: selectedBucket.value?.to,
      category: categoryFilter.value,
      statusGroup: statusFilter.value,
      keyword: accessKeyword.value,
      limit: pageSize,
      offset,
    });
    const batch = res.items || [];
    accessLogs.value = append ? [...accessLogs.value, ...batch] : batch;
    hasMore.value = batch.length >= pageSize;
    if (!append && autoExpandFirst && accessLogs.value.length > 0) {
      expandedRow.value = 0;
    }
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '查询历史日志明细失败');
  } finally {
    accessLogsLoading.value = false;
    loadingMore.value = false;
  }
}

// 一键查看当前时间窗内的异常明细（点击顶部“异常 N”或趋势区异常标签触发）
async function inspectErrors(category: LogCategoryFilter = 'all') {
  selectedBucket.value = null;
  categoryFilter.value = category;
  statusFilter.value = 'error';
  accessKeyword.value = '';
  await loadAccessLogs(false, true);
  await scrollToLogsSection();
}

// 点击趋势图柱子，按精确时间桶下钻并自动展开首条明细
async function handleTrendBarClick(params: { dataIndex?: number; seriesName?: string }) {
  const list = analysis.value?.series || [];
  const idx = params.dataIndex;
  if (idx == null || idx < 0 || idx >= list.length) return;
  const pt = list[idx];
  if (!pt || pt.count <= 0) return;

  if (pt.start && pt.end) {
    selectedBucket.value = {
      label: formatBucketRangeLabel(pt.start, pt.end, pt.time),
      from: pt.start,
      to: pt.end,
    };
  } else {
    selectedBucket.value = null;
  }

  // 点击红色“异常事件”柱子，或该时段全部都是异常时，自动切到异常筛选
  const clickedError = params.seriesName === '异常事件' || (pt.errors > 0 && pt.count === pt.errors);
  statusFilter.value = clickedError ? 'error' : 'all';
  categoryFilter.value = chartMetric.value === 'data' ? 'data' : 'all';
  accessKeyword.value = '';
  await loadAccessLogs(false, true);
  await scrollToLogsSection();
}

// 点击 Top 10 消耗排行或异常数，按路径/目标快速下钻查看对应明细
async function inspectRankTarget(target: string, onlyError = false) {
  selectedBucket.value = null;
  categoryFilter.value = 'all';
  statusFilter.value = onlyError ? 'error' : 'all';
  accessKeyword.value = target === '/' ? '' : target;
  await loadAccessLogs(false, true);
  await scrollToLogsSection();
}

async function clearBucketFilter() {
  selectedBucket.value = null;
  await loadAccessLogs(false);
}

async function resetDetailFilters() {
  selectedBucket.value = null;
  categoryFilter.value = 'all';
  statusFilter.value = 'all';
  accessKeyword.value = '';
  await loadAccessLogs(false);
}

async function refreshAnalysisView() {
  await Promise.all([loadAnalysis(), loadAccessLogs(false)]);
}

async function loadConsoleLogs() {
  consoleLoading.value = true;
  try {
    const res = await getAppLogsApi(props.workspace, props.appSlug, logType.value, 200);
    consoleLines.value = res.lines || [];
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '拉取容器日志失败');
  } finally {
    consoleLoading.value = false;
  }
}

watch(timeRange, () => {
  selectedBucket.value = null;
  void refreshAnalysisView();
});
watch(logType, () => {
  void loadConsoleLogs();
});
watch(activePanel, (tab) => {
  if (tab === 'console' && consoleLines.value.length === 0) {
    void loadConsoleLogs();
  }
});

onMounted(() => {
  void refreshAnalysisView();
});
</script>

<template>
  <div class="w-full deck-panel overflow-hidden flex flex-col">
    <!-- 顶部主视图切换 -->
    <div
      class="px-4 py-3 border-b flex flex-wrap items-center justify-between gap-3"
      style="border-color: var(--border-line)"
    >
      <div class="inline-flex rounded-md border overflow-hidden text-xs" style="border-color: var(--border-strong)">
        <button
          type="button"
          class="px-3.5 py-1.5 cursor-pointer font-medium"
          :style="
            activePanel === 'analysis'
              ? { background: 'var(--accent)', color: '#fff' }
              : { background: 'var(--bg-surface)', color: 'var(--text-secondary)' }
          "
          @click="activePanel = 'analysis'"
        >
          费用去向与访问日志
        </button>
        <button
          type="button"
          class="px-3.5 py-1.5 cursor-pointer font-medium"
          :style="
            activePanel === 'console'
              ? { background: 'var(--accent)', color: '#fff' }
              : { background: 'var(--bg-surface)', color: 'var(--text-secondary)' }
          "
          @click="activePanel = 'console'"
        >
          实时运行 / 构建日志
        </button>
      </div>

      <div class="flex items-center gap-2">
        <a
          v-if="externalObserveUrl"
          :href="externalObserveUrl"
          target="_blank"
          rel="noreferrer"
          class="deck-btn deck-btn-sm"
        >
          <ExternalLink class="w-3.5 h-3.5" />
          打开 OTLP 观测台
        </a>
        <button
          v-if="activePanel === 'analysis'"
          type="button"
          class="deck-btn deck-btn-sm"
          :disabled="analysisLoading || accessLogsLoading"
          @click="refreshAnalysisView"
        >
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': analysisLoading || accessLogsLoading }" />
          刷新分析
        </button>
        <button
          v-else
          type="button"
          class="deck-btn deck-btn-sm"
          :disabled="consoleLoading"
          @click="loadConsoleLogs"
        >
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': consoleLoading }" />
          刷新日志
        </button>
      </div>
    </div>

    <!-- 面板 1：基于 OpenObserve 的费用归因与历史明细 -->
    <template v-if="activePanel === 'analysis'">
      <!-- 时间窗切换 -->
      <div
        class="px-4 py-2.5 border-b flex flex-wrap items-center justify-between gap-2 text-xs"
        style="border-color: var(--border-line); background: var(--bg-surface)"
      >
        <div class="flex items-center gap-1.5 flex-wrap">
          <span style="color: var(--text-secondary)">统计范围：</span>
          <button
            v-for="opt in rangeOptions"
            :key="opt.key"
            type="button"
            class="px-2.5 py-1 rounded cursor-pointer border transition-colors"
            :style="
              timeRange === opt.key
                ? { background: 'var(--accent)', color: '#fff', borderColor: 'var(--accent)' }
                : { background: 'var(--bg-panel)', color: 'var(--text-secondary)', borderColor: 'var(--border-line)' }
            "
            @click="timeRange = opt.key"
          >
            {{ opt.label }}
          </button>
        </div>
        <span style="color: var(--text-muted)">数据由日志观测引擎实时聚合，仅展示当前应用</span>
      </div>

      <!-- 未开启 OTLP 引导 -->
      <div v-if="analysis && !analysis.enabled" class="p-8 text-center text-sm" style="color: var(--text-secondary)">
        平台管理员尚未开启 OTLP 日志观测，开启后即可在此查看云函数、静态托管、数据库读写与云存储的消耗去向与明细。
      </div>

      <template v-else>
        <div
          v-if="analysis?.warning"
          class="mx-4 mt-3 px-3 py-2 rounded text-xs border"
          style="border-color: var(--border-line); background: var(--bg-surface); color: var(--text-secondary)"
        >
          {{ analysis.warning }}
        </div>

        <!-- 四大计费维度消耗总览卡 -->
        <section class="p-4 border-b" style="border-color: var(--border-line)">
          <div class="grid grid-cols-2 lg:grid-cols-4 gap-3 text-sm">
            <div class="rounded-lg p-3 border" style="background: var(--bg-surface); border-color: var(--border-line)">
              <div class="flex items-center justify-between text-xs mb-1" style="color: var(--text-secondary)">
                <span>云函数（含定时）</span>
                <button
                  v-if="fnTotal.errors > 0"
                  type="button"
                  class="px-1.5 py-0.5 rounded bg-red-500/10 text-red-500 hover:bg-red-500/20 font-medium cursor-pointer transition-colors"
                  title="点击查看异常请求明细"
                  @click="inspectErrors('all')"
                >
                  异常 {{ fnTotal.errors }} · 查看
                </button>
              </div>
              <div class="text-lg font-semibold font-mono-num">{{ fnTotal.count }} 次</div>
              <div class="text-xs mt-1 font-mono-num" style="color: var(--text-muted)">
                均耗时 {{ formatMs(fnTotal.avgMs) }} · 出网 {{ formatBytes(fnTotal.egress) }}
              </div>
            </div>

            <div class="rounded-lg p-3 border" style="background: var(--bg-surface); border-color: var(--border-line)">
              <div class="text-xs mb-1" style="color: var(--text-secondary)">前端静态托管</div>
              <div class="text-lg font-semibold font-mono-num">{{ categoryMap.static?.count || 0 }} 次</div>
              <div class="text-xs mt-1 font-mono-num" style="color: var(--text-muted)">
                静态出网 {{ formatBytes(categoryMap.static?.egress_bytes || 0) }}
              </div>
            </div>

            <div class="rounded-lg p-3 border" style="background: var(--bg-surface); border-color: var(--border-line)">
              <div class="text-xs mb-1" style="color: var(--text-secondary)">数据库 & KV 读写</div>
              <div class="text-lg font-semibold font-mono-num">
                {{ analysis?.total_db_ru || 0 }} RU / {{ analysis?.total_db_wu || 0 }} WU
              </div>
              <div class="text-xs mt-1 font-mono-num" style="color: var(--text-muted)">
                读写操作 {{ categoryMap.data?.count || 0 }} 次
              </div>
            </div>

            <div class="rounded-lg p-3 border" style="background: var(--bg-surface); border-color: var(--border-line)">
              <div class="text-xs mb-1" style="color: var(--text-secondary)">云存储与总出网</div>
              <div class="text-lg font-semibold font-mono-num">{{ formatBytes(analysis?.total_egress_bytes || 0) }}</div>
              <div class="text-xs mt-1 font-mono-num" style="color: var(--text-muted)">
                文件操作 {{ categoryMap.storage?.count || 0 }} 次 · 文件出网
                {{ formatBytes(categoryMap.storage?.egress_bytes || 0) }}
              </div>
            </div>
          </div>

          <!-- 趋势图：复用全局 ECharts MonitorChart，后端已按时间窗补全连续等距时间轴 -->
          <div v-if="(analysis?.series?.length || 0) > 0" class="mt-4">
            <div class="flex flex-wrap items-center justify-between gap-2 text-xs mb-2">
              <div class="flex items-center gap-2 flex-wrap" style="color: var(--text-secondary)">
                <span class="font-medium" style="color: var(--text-primary)">消耗与事件趋势</span>
                <span>总计 {{ analysis?.total_events || 0 }} 条 · 错误率 {{ analysis?.error_rate || 0 }}%</span>
                <button
                  v-if="(analysis?.total_errors || 0) > 0"
                  type="button"
                  class="px-2 py-0.5 rounded bg-red-500/10 text-red-500 hover:bg-red-500/20 font-medium cursor-pointer transition-colors"
                  @click="inspectErrors('all')"
                >
                  只看 {{ analysis?.total_errors }} 条异常
                </button>
                <span class="text-[11px]" style="color: var(--text-muted)">点击任意柱子可定位该时段明细</span>
              </div>
              <div class="inline-flex rounded-md border overflow-hidden text-xs" style="border-color: var(--border-strong)">
                <button
                  type="button"
                  class="px-2.5 py-1 cursor-pointer"
                  :style="
                    chartMetric === 'events'
                      ? { background: 'var(--accent)', color: '#fff' }
                      : { background: 'var(--bg-surface)', color: 'var(--text-secondary)' }
                  "
                  @click="chartMetric = 'events'"
                >
                  事件 / 异常
                </button>
                <button
                  type="button"
                  class="px-2.5 py-1 cursor-pointer"
                  :style="
                    chartMetric === 'egress'
                      ? { background: 'var(--accent)', color: '#fff' }
                      : { background: 'var(--bg-surface)', color: 'var(--text-secondary)' }
                  "
                  @click="chartMetric = 'egress'"
                >
                  出网流量
                </button>
                <button
                  type="button"
                  class="px-2.5 py-1 cursor-pointer"
                  :style="
                    chartMetric === 'data'
                      ? { background: 'var(--accent)', color: '#fff' }
                      : { background: 'var(--bg-surface)', color: 'var(--text-secondary)' }
                  "
                  @click="chartMetric = 'data'"
                >
                  读写 RU/WU
                </button>
              </div>
            </div>
            <div
              class="rounded-lg border px-2 pt-2 pb-1"
              style="background: var(--bg-surface); border-color: var(--border-line)"
            >
              <MonitorChart :option="trendChartOption" :height="190" @chart-click="handleTrendBarClick" />
            </div>
          </div>
        </section>

        <!-- 钱花在哪：Top 10 消耗排行 -->
        <section class="p-4 border-b" style="border-color: var(--border-line)">
          <div class="flex flex-wrap items-center justify-between gap-2 mb-3">
            <div>
              <h3 class="text-sm font-semibold">消耗去向 Top 10</h3>
              <p class="text-xs" style="color: var(--text-secondary)">快速定位最耗流量、最耗算力与最耗读写的来源</p>
            </div>
            <div class="inline-flex rounded-md border overflow-hidden text-xs" style="border-color: var(--border-strong)">
              <button
                type="button"
                class="px-3 py-1 cursor-pointer"
                :style="
                  rankTab === 'egress'
                    ? { background: 'var(--accent)', color: '#fff' }
                    : { background: 'var(--bg-surface)', color: 'var(--text-secondary)' }
                "
                @click="rankTab = 'egress'"
              >
                流量消耗 Top 10
              </button>
              <button
                type="button"
                class="px-3 py-1 cursor-pointer"
                :style="
                  rankTab === 'latency'
                    ? { background: 'var(--accent)', color: '#fff' }
                    : { background: 'var(--bg-surface)', color: 'var(--text-secondary)' }
                "
                @click="rankTab = 'latency'"
              >
                算力耗时 Top 10
              </button>
              <button
                type="button"
                class="px-3 py-1 cursor-pointer"
                :style="
                  rankTab === 'data'
                    ? { background: 'var(--accent)', color: '#fff' }
                    : { background: 'var(--bg-surface)', color: 'var(--text-secondary)' }
                "
                @click="rankTab = 'data'"
              >
                数据读写 Top 10
              </button>
            </div>
          </div>

          <div v-if="rankTab === 'egress'" class="overflow-auto">
            <table v-if="(analysis?.top_egress?.length || 0) > 0" class="deck-table text-xs">
              <thead>
                <tr>
                  <th>分类</th>
                  <th>路径 / 文件</th>
                  <th class="text-right">次数</th>
                  <th class="text-right">累计出网</th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="(item, idx) in analysis?.top_egress || []"
                  :key="idx"
                  class="cursor-pointer"
                  title="点击按此路径筛选明细"
                  @click="inspectRankTarget(item.target, false)"
                >
                  <td>
                    <span
                      class="px-1.5 py-0.5 rounded text-[11px] text-white"
                      :style="{ background: categoryBadge(item.category).color }"
                    >
                      {{ categoryBadge(item.category).label }}
                    </span>
                  </td>
                  <td class="font-mono break-all">{{ item.target }}</td>
                  <td class="text-right font-mono-num">{{ item.count }}</td>
                  <td class="text-right font-mono-num font-semibold">{{ formatBytes(item.egress_bytes) }}</td>
                </tr>
              </tbody>
            </table>
            <div v-else class="text-xs py-3" style="color: var(--text-muted)">当前时间窗暂无出网流量消耗记录</div>
          </div>

          <div v-else-if="rankTab === 'latency'" class="overflow-auto">
            <table v-if="(analysis?.top_latency?.length || 0) > 0" class="deck-table text-xs">
              <thead>
                <tr>
                  <th>分类</th>
                  <th>接口路径</th>
                  <th class="text-right">调用次数</th>
                  <th class="text-right">异常</th>
                  <th class="text-right">平均耗时</th>
                  <th class="text-right">累计耗时</th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="(item, idx) in analysis?.top_latency || []"
                  :key="idx"
                  class="cursor-pointer"
                  title="点击按此接口筛选明细"
                  @click="inspectRankTarget(item.target, false)"
                >
                  <td>
                    <span
                      class="px-1.5 py-0.5 rounded text-[11px] text-white"
                      :style="{ background: categoryBadge(item.category).color }"
                    >
                      {{ categoryBadge(item.category).label }}
                    </span>
                  </td>
                  <td class="font-mono break-all">{{ item.target }}</td>
                  <td class="text-right font-mono-num">{{ item.count }}</td>
                  <td class="text-right font-mono-num">
                    <button
                      v-if="(item.errors || 0) > 0"
                      type="button"
                      class="px-1.5 py-0.5 rounded bg-red-500/10 text-red-500 hover:bg-red-500/20 font-semibold cursor-pointer"
                      title="点击仅看此接口的异常明细"
                      @click.stop="inspectRankTarget(item.target, true)"
                    >
                      {{ item.errors }}
                    </button>
                    <span v-else>0</span>
                  </td>
                  <td class="text-right font-mono-num">{{ formatMs(item.avg_ms) }}</td>
                  <td class="text-right font-mono-num font-semibold">{{ formatMs(item.total_ms) }}</td>
                </tr>
              </tbody>
            </table>
            <div v-else class="text-xs py-3" style="color: var(--text-muted)">当前时间窗暂无云函数耗时记录</div>
          </div>

          <div v-else class="overflow-auto">
            <table v-if="(analysis?.top_data_ops?.length || 0) > 0" class="deck-table text-xs">
              <thead>
                <tr>
                  <th>操作</th>
                  <th>目标（SQL 摘要 / KV 键）</th>
                  <th class="text-right">次数</th>
                  <th class="text-right">读单元 RU</th>
                  <th class="text-right">写单元 WU</th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="(item, idx) in analysis?.top_data_ops || []"
                  :key="idx"
                  class="cursor-pointer"
                  title="点击按此 SQL/KV 目标筛选明细"
                  @click="inspectRankTarget(item.target, false)"
                >
                  <td class="font-mono">{{ item.operation || 'data' }}</td>
                  <td class="font-mono break-all max-w-md">{{ item.target }}</td>
                  <td class="text-right font-mono-num">{{ item.count }}</td>
                  <td class="text-right font-mono-num font-semibold">{{ item.db_ru || 0 }}</td>
                  <td class="text-right font-mono-num font-semibold">{{ item.db_wu || 0 }}</td>
                </tr>
              </tbody>
            </table>
            <div v-else class="text-xs py-3" style="color: var(--text-muted)">当前时间窗暂无数据库或 KV 读写记录</div>
          </div>
        </section>

        <!-- 历史扣费与访问明细 -->
        <section ref="logsSectionRef" class="p-4">
          <div class="flex flex-wrap items-center justify-between gap-2 mb-2">
            <div class="flex flex-wrap items-center gap-2">
              <h3 class="text-sm font-semibold">历史访问与异常明细</h3>
              <span
                v-if="selectedBucket"
                class="inline-flex items-center gap-1 px-2 py-0.5 rounded text-xs font-medium"
                style="background: color-mix(in srgb, var(--accent) 14%, transparent); color: var(--accent)"
              >
                时段：{{ selectedBucket.label }}
                <button
                  type="button"
                  class="cursor-pointer hover:opacity-75"
                  title="清除时段锁定"
                  @click="clearBucketFilter"
                >
                  <X class="w-3 h-3" />
                </button>
              </span>
              <span
                v-if="statusFilter !== 'all'"
                class="inline-flex items-center gap-1 px-2 py-0.5 rounded text-xs font-medium bg-red-500/10 text-red-500"
              >
                {{ statusFilter === '5xx' ? '仅 5xx' : '仅看异常 4xx/5xx' }}
              </span>
              <button
                v-if="selectedBucket || categoryFilter !== 'all' || statusFilter !== 'all' || accessKeyword.trim()"
                type="button"
                class="text-xs underline cursor-pointer"
                style="color: var(--text-muted)"
                @click="resetDetailFilters"
              >
                重置筛选
              </button>
            </div>
            <span class="text-xs font-mono-num" style="color: var(--text-muted)">
              已加载 {{ accessLogs.length }} 条（点击行展开完整日志）
            </span>
          </div>

          <div class="flex flex-wrap items-center justify-between gap-2 mb-3">
            <div class="flex flex-wrap items-center gap-2 text-xs">
              <select v-model="categoryFilter" class="deck-input !w-auto !py-1.5" @change="loadAccessLogs(false)">
                <option v-for="opt in categoryOptions" :key="opt.key" :value="opt.key">{{ opt.label }}</option>
              </select>
              <select v-model="statusFilter" class="deck-input !w-auto !py-1.5" @change="loadAccessLogs(false)">
                <option v-for="opt in statusOptions" :key="opt.key" :value="opt.key">{{ opt.label }}</option>
              </select>
              <div class="flex items-center gap-1">
                <input
                  v-model="accessKeyword"
                  class="deck-input !w-56 !py-1.5"
                  placeholder="搜索路径、SQL 摘要、KV 键..."
                  @keyup.enter="loadAccessLogs(false)"
                />
                <button
                  type="button"
                  class="deck-btn deck-btn-sm"
                  :disabled="accessLogsLoading"
                  @click="loadAccessLogs(false)"
                >
                  <Search class="w-3.5 h-3.5" />
                  筛选
                </button>
              </div>
            </div>
          </div>

          <div v-if="accessLogs.length > 0" class="overflow-auto max-h-[520px]">
            <table class="deck-table text-xs">
              <thead>
                <tr>
                  <th>时间</th>
                  <th>分类</th>
                  <th>操作 / 目标</th>
                  <th>状态</th>
                  <th class="text-right">耗时</th>
                  <th class="text-right">出网</th>
                  <th class="text-right">RU / WU</th>
                </tr>
              </thead>
              <tbody>
                <template v-for="(item, idx) in accessLogs" :key="idx">
                  <tr
                    class="cursor-pointer"
                    :style="
                      isErrorStatus(item.http_response_status_code || item.status)
                        ? { background: 'rgba(239, 68, 68, 0.06)' }
                        : undefined
                    "
                    @click="expandedRow = expandedRow === idx ? null : idx"
                  >
                    <td class="whitespace-nowrap font-mono-num">
                      {{ formatLogTime(item._timestamp || item.timestamp) }}
                    </td>
                    <td class="whitespace-nowrap">
                      <span
                        class="px-1.5 py-0.5 rounded text-[11px] text-white"
                        :style="{ background: categoryBadge(item.fndeck_category).color }"
                      >
                        {{ categoryBadge(item.fndeck_category).label }}
                      </span>
                    </td>
                    <td class="font-mono break-all max-w-md">
                      <span v-if="item.fndeck_operation" class="mr-1.5 opacity-75">{{ item.fndeck_operation }}</span>
                      <span>{{ String(item.fndeck_target || item.url_path || item.body || '-') }}</span>
                    </td>
                    <td class="font-mono-num" :class="statusClass(item.http_response_status_code || item.status)">
                      {{ String(item.http_response_status_code || item.status || '-') }}
                    </td>
                    <td class="text-right font-mono-num whitespace-nowrap">
                      {{ formatMs(item.fndeck_latency_ms || item.duration_ms) }}
                    </td>
                    <td class="text-right font-mono-num whitespace-nowrap">
                      {{ Number(item.fndeck_egress_bytes || 0) > 0 ? formatBytes(item.fndeck_egress_bytes) : '-' }}
                    </td>
                    <td class="text-right font-mono-num whitespace-nowrap">
                      <template v-if="Number(item.fndeck_db_ru || 0) > 0 || Number(item.fndeck_db_wu || 0) > 0">
                        {{ Number(item.fndeck_db_ru || 0) }} / {{ Number(item.fndeck_db_wu || 0) }}
                      </template>
                      <template v-else>-</template>
                    </td>
                  </tr>
                  <tr v-if="expandedRow === idx">
                    <td colspan="7" class="p-3" style="background: var(--bg-surface)">
                      <div
                        v-if="item.body"
                        class="mb-2 px-2.5 py-1.5 rounded text-xs font-mono break-all border"
                        :style="
                          isErrorStatus(item.http_response_status_code || item.status)
                            ? { borderColor: 'rgba(239, 68, 68, 0.35)', background: 'rgba(239, 68, 68, 0.08)' }
                            : { borderColor: 'var(--border-line)', background: 'var(--bg-panel)' }
                        "
                      >
                        {{ String(item.body) }}
                      </div>
                      <pre class="text-[11px] font-mono whitespace-pre-wrap break-all m-0">{{ JSON.stringify(item, null, 2) }}</pre>
                    </td>
                  </tr>
                </template>
              </tbody>
            </table>
          </div>
          <div v-else-if="!accessLogsLoading" class="text-xs py-6 text-center" style="color: var(--text-muted)">
            当前筛选条件下暂无日志记录
          </div>

          <div v-if="hasMore" class="mt-3 text-center">
            <button
              type="button"
              class="deck-btn deck-btn-sm"
              :disabled="loadingMore"
              @click="loadAccessLogs(true)"
            >
              {{ loadingMore ? '加载中...' : '加载更多' }}
            </button>
          </div>
        </section>
      </template>
    </template>

    <!-- 面板 2：容器实时运行 / 构建日志 -->
    <template v-else>
      <div
        class="px-4 py-3 border-b flex flex-wrap items-center justify-between gap-3"
        style="border-color: var(--border-line)"
      >
        <div class="flex items-center gap-2">
          <div class="inline-flex rounded-md border overflow-hidden text-xs" style="border-color: var(--border-strong)">
            <button
              type="button"
              class="px-3 py-1.5 cursor-pointer"
              :style="
                logType === 'runtime'
                  ? { background: 'var(--accent)', color: '#fff' }
                  : { background: 'var(--bg-surface)', color: 'var(--text-secondary)' }
              "
              @click="logType = 'runtime'"
            >
              运行日志
            </button>
            <button
              type="button"
              class="px-3 py-1.5 cursor-pointer"
              :style="
                logType === 'build'
                  ? { background: 'var(--accent)', color: '#fff' }
                  : { background: 'var(--bg-surface)', color: 'var(--text-secondary)' }
              "
              @click="logType = 'build'"
            >
              构建装包日志
            </button>
          </div>
          <input v-model="consoleKeyword" class="deck-input !w-56 !py-1.5" placeholder="关键词过滤日志..." />
        </div>
        <span class="text-xs" style="color: var(--text-muted)">实时拉取容器最近 200 行（敏感环境变量已脱敏）</span>
      </div>

      <div
        class="p-4 font-mono-num text-xs leading-relaxed overflow-auto min-h-[380px] max-h-[65vh]"
        style="background: #0b1221; color: #e2e8f0"
      >
        <div v-if="filteredConsoleLines.length === 0" class="text-slate-400">
          {{ consoleLoading ? '正在拉取日志...' : '暂无匹配日志（所有敏感环境变量已自动脱敏）' }}
        </div>
        <div v-for="(line, idx) in filteredConsoleLines" :key="idx" class="whitespace-pre-wrap break-all py-0.5">
          <span class="text-slate-500 select-none mr-3">{{ String(idx + 1).padStart(3, ' ') }}</span>{{ line }}
        </div>
      </div>
    </template>
  </div>
</template>
