<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue';
import { useRoute } from 'vue-router';
import { appDetailPath } from '@/router';
import { Activity, Cpu, HardDrive, Network, RefreshCw, Server } from 'lucide-vue-next';
import type { EChartsCoreOption } from 'echarts/core';
import type { ComputeNodeDetailRes } from '@/types/api';
import { getComputeNodeDetailApi } from '@/api/nodes';
import { useToast } from '@/composables/useToast';
import PageHeader from '@/components/ui/PageHeader.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import MonitorChart from '@/components/monitor/MonitorChart.vue';

const route = useRoute();
const toast = useToast();

const nodeId = computed(() => Number(route.params.id || 0));
const minutes = ref<number>(60);
const detail = ref<ComputeNodeDetailRes | null>(null);
const loading = ref(false);

const windowOptions = [
  { value: 60, label: '最近 1 小时' },
  { value: 360, label: '最近 6 小时' },
  { value: 1440, label: '最近 24 小时' },
];

function formatBytes(bytes?: number) {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let idx = 0;
  let val = bytes;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val >= 100 ? val.toFixed(0) : val.toFixed(1)} ${units[idx]}`;
}

function formatRate(bps?: number) {
  if (!bps || bps <= 0) return '0 B/s';
  return `${formatBytes(bps)}/s`;
}

function formatPct(val?: number) {
  if (val === undefined || val === null || val < 0) return '-';
  return `${val.toFixed(1)}%`;
}

const chartOption = computed<EChartsCoreOption>(() => {
  const pts = detail.value?.history || [];
  const labels = pts.map((p) => {
    const d = new Date(p.time * 1000);
    return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
  });
  const pickSeries = (key: string) =>
    pts.map((p) => (p.metrics && typeof p.metrics[key] === 'number' ? Number(p.metrics[key].toFixed(1)) : null));

  return {
    tooltip: { trigger: 'axis' },
    legend: { top: 0, right: 0, textStyle: { color: 'var(--text-secondary)', fontSize: 11 } },
    grid: { left: 42, right: 16, top: 32, bottom: 26 },
    xAxis: {
      type: 'category',
      data: labels,
      axisLine: { lineStyle: { color: 'var(--border-line)' } },
      axisLabel: { color: 'var(--text-muted)', fontSize: 11 },
    },
    yAxis: {
      type: 'value',
      min: 0,
      max: 100,
      axisLabel: { color: 'var(--text-muted)', fontSize: 11, formatter: '{value}%' },
      splitLine: { lineStyle: { color: 'var(--border-line)', type: 'dashed' } },
    },
    series: [
      {
        name: 'CPU %',
        type: 'line',
        smooth: true,
        showSymbol: false,
        connectNulls: true,
        data: pickSeries('cpu_percent'),
        lineStyle: { width: 2, color: '#3b82f6' },
        itemStyle: { color: '#3b82f6' },
      },
      {
        name: '内存 %',
        type: 'line',
        smooth: true,
        showSymbol: false,
        connectNulls: true,
        data: pickSeries('mem_percent'),
        lineStyle: { width: 2, color: '#10b981' },
        itemStyle: { color: '#10b981' },
      },
      {
        name: '磁盘 %',
        type: 'line',
        smooth: true,
        showSymbol: false,
        connectNulls: true,
        data: pickSeries('disk_percent'),
        lineStyle: { width: 2, color: '#f59e0b' },
        itemStyle: { color: '#f59e0b' },
      },
    ],
  };
});

async function loadDetail() {
  if (!nodeId.value) return;
  loading.value = true;
  try {
    detail.value = await getComputeNodeDetailApi(nodeId.value, minutes.value);
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载算力节点详情失败');
  } finally {
    loading.value = false;
  }
}

watch([nodeId, minutes], () => void loadDetail());
onMounted(() => void loadDetail());
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <PageHeader
      :title="detail?.node.name || `算力节点 #${nodeId}`"
      :subtitle="
        detail
          ? `${detail.node.node_uid} · 计算池 ${detail.pool.name} (${detail.pool.slug}) · 架构 ${detail.node.arch || '-'}${detail.node.client_ip ? ` · IP ${detail.node.client_ip}` : ''}`
          : '正在加载算力节点详情...'
      "
      back-to="/nodes"
    >
      <template #badges>
        <StatusBadge v-if="detail" :value="detail.node.status" />
        <StatusBadge v-if="detail" :value="detail.node.driver_type" />
      </template>
      <template #actions>
        <div class="inline-flex items-center gap-1 rounded-md border p-0.5" style="border-color: var(--border-line)">
          <button
            v-for="opt in windowOptions"
            :key="opt.value"
            type="button"
            class="px-2.5 py-1 text-xs rounded cursor-pointer"
            :style="
              minutes === opt.value
                ? { background: 'var(--accent-soft)', color: 'var(--accent)' }
                : { color: 'var(--text-muted)' }
            "
            @click="minutes = opt.value"
          >
            {{ opt.label }}
          </button>
        </div>
        <button type="button" class="deck-btn" :disabled="loading" @click="loadDetail">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
      </template>
    </PageHeader>

    <template v-if="detail">
      <!-- 宿主机核心资源 KPI 卡 -->
      <section class="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-3.5">
        <div class="deck-panel p-4 flex flex-col gap-1.5">
          <div class="flex items-center justify-between text-xs" style="color: var(--text-muted)">
            <span>CPU 使用率</span>
            <Cpu class="w-4 h-4" />
          </div>
          <div class="text-xl font-semibold font-mono-num">
            {{ formatPct(detail.metrics.cpu_percent) }}
          </div>
          <div class="text-[11px] font-mono-num" style="color: var(--text-muted)">
            {{ detail.metrics.cpu_cores ? `${detail.metrics.cpu_cores} 核` : '核数未知' }}
            <template v-if="detail.metrics.load1 !== undefined">
              · Load {{ detail.metrics.load1.toFixed(2) }} / {{ (detail.metrics.load5 ?? 0).toFixed(2) }}
            </template>
          </div>
        </div>

        <div class="deck-panel p-4 flex flex-col gap-1.5">
          <div class="flex items-center justify-between text-xs" style="color: var(--text-muted)">
            <span>内存使用率</span>
            <Activity class="w-4 h-4" />
          </div>
          <div class="text-xl font-semibold font-mono-num">
            {{ formatPct(detail.metrics.mem_percent) }}
          </div>
          <div class="text-[11px] font-mono-num" style="color: var(--text-muted)">
            {{ formatBytes(detail.metrics.mem_used) }} / {{ formatBytes(detail.metrics.mem_total) }}
          </div>
        </div>

        <div class="deck-panel p-4 flex flex-col gap-1.5">
          <div class="flex items-center justify-between text-xs" style="color: var(--text-muted)">
            <span>磁盘使用率</span>
            <HardDrive class="w-4 h-4" />
          </div>
          <div class="text-xl font-semibold font-mono-num">
            {{ formatPct(detail.metrics.disk_percent) }}
          </div>
          <div class="text-[11px] font-mono-num" style="color: var(--text-muted)">
            {{ formatBytes(detail.metrics.disk_used) }} / {{ formatBytes(detail.metrics.disk_total) }}
          </div>
        </div>

        <div class="deck-panel p-4 flex flex-col gap-1.5">
          <div class="flex items-center justify-between text-xs" style="color: var(--text-muted)">
            <span>实时网络与磁盘 I/O</span>
            <Network class="w-4 h-4" />
          </div>
          <div class="text-sm font-semibold font-mono-num">
            ↓ {{ formatRate(detail.metrics.rx_bps) }} · ↑ {{ formatRate(detail.metrics.tx_bps) }}
          </div>
          <div class="text-[11px] font-mono-num" style="color: var(--text-muted)">
            读 {{ formatRate(detail.metrics.read_bps) }} · 写 {{ formatRate(detail.metrics.write_bps) }}
          </div>
        </div>
      </section>

      <!-- 资源历史趋势图 -->
      <section class="deck-panel p-4 flex flex-col gap-3">
        <div class="flex items-center justify-between gap-2">
          <div class="flex items-center gap-2">
            <Server class="w-4 h-4" style="color: var(--accent)" />
            <h2 class="text-sm font-semibold">宿主机资源趋势（CPU / 内存 / 磁盘）</h2>
          </div>
          <span class="text-xs font-mono-num" style="color: var(--text-muted)">
            隧道会话：{{ detail.tunnel_alive ? '在线' : '断开' }} · 最近心跳
            {{ detail.node.last_heartbeat_at ? detail.node.last_heartbeat_at.slice(0, 19).replace('T', ' ') : '-' }}
          </span>
        </div>
        <EmptyState
          v-if="detail.history.length === 0"
          title="暂无历史资源采样点"
          description="节点在线上报心跳后每分钟自动记录资源趋势曲线"
        />
        <MonitorChart v-else :option="chartOption" :height="240" />
      </section>

      <!-- 该节点池及当前节点托管应用列表 -->
      <section class="deck-panel overflow-hidden">
        <div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border-line)">
          <h2 class="text-sm font-semibold">归属计算池与当前节点托管应用</h2>
          <span class="text-xs" style="color: var(--text-muted)">
            池内共 {{ detail.hosted_apps.length }} 个应用（池在线 {{ detail.pool.online_nodes }}/{{ detail.pool.total_nodes }} 节点）
          </span>
        </div>
        <EmptyState
          v-if="detail.hosted_apps.length === 0"
          title="该计算池暂未调度任何应用"
          description="创建应用并选择此计算池后，将自动展示各应用在本节点的托管状态"
        />
        <div v-else class="deck-table-wrap">
          <table class="deck-table">
            <thead>
              <tr>
                <th>应用标识</th>
                <th>所属空间</th>
                <th>运行轨道</th>
                <th>应用状态</th>
                <th>本节点托管</th>
                <th>活跃副本</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="app in detail.hosted_apps" :key="app.app_id">
                <td class="font-mono-num text-xs font-medium">
                  <RouterLink
                    v-if="app.workspace_slug"
                    :to="appDetailPath(app.workspace_slug, app.app_slug)"
                    class="hover:underline"
                    style="color: var(--accent)"
                  >
                    {{ app.app_slug }}
                  </RouterLink>
                  <span v-else>{{ app.app_slug }}</span>
                </td>
                <td class="font-mono-num text-xs">{{ app.workspace_slug || '-' }}</td>
                <td class="font-mono-num text-xs">{{ app.mode }}</td>
                <td><StatusBadge :value="app.status" /></td>
                <td class="text-xs">
                  <StatusBadge
                    :value="app.hosted_on_node ? 'online' : 'disabled'"
                    :label="app.hosted_on_node ? '已承载' : '未激活'"
                  />
                </td>
                <td class="font-mono-num text-xs">{{ app.replicas }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>
    </template>
  </div>
</template>
