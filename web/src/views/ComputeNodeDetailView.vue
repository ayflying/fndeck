<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { useRoute } from 'vue-router';
import { appDetailPath } from '@/router';
import { Activity, ArrowUpCircle, Cpu, HardDrive, Network, PauseCircle, PlayCircle, RefreshCw, Server } from 'lucide-vue-next';
import type { EChartsCoreOption } from 'echarts/core';
import type { ComputeNodeDetailRes, NodeItem } from '@/types/api';
import { drainNodeApi, getComputeNodeDetailApi, listNodesApi, upgradeNodeApi } from '@/api/nodes';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';
import PageHeader from '@/components/ui/PageHeader.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import HelpTip from '@/components/ui/HelpTip.vue';
import MonitorChart from '@/components/monitor/MonitorChart.vue';
import ComputeNodeDrainModal from '@/components/nodes/ComputeNodeDrainModal.vue';

const route = useRoute();
const { isSuperAdmin } = useSession();
const toast = useToast();

const nodeId = computed(() => Number(route.params.id || 0));
const minutes = ref<number>(60);
const detail = ref<ComputeNodeDetailRes | null>(null);
const allNodes = ref<NodeItem[]>([]);
const loading = ref(false);
const upgrading = ref(false);
const drainModalOpen = ref(false);
const undraining = ref(false);
let updatePollTimer: ReturnType<typeof setInterval> | null = null;

async function openDrainModal() {
  if (!detail.value) return;
  try {
    const listRes = await listNodesApi();
    allNodes.value = listRes.nodes || [];
  } catch {
    allNodes.value = [detail.value.node];
  }
  drainModalOpen.value = true;
}

async function handleUndrainNode() {
  if (!detail.value) return;
  undraining.value = true;
  try {
    const res = await drainNodeApi(detail.value.node.id, { draining: false });
    toast.success(res.message || '已取消排空维护状态');
    await loadDetail(true);
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '恢复节点调度失败');
  } finally {
    undraining.value = false;
  }
}

function formatVersion(ver?: string) {
  const raw = (ver || '').trim();
  if (!raw) return '-';
  return raw.startsWith('v') ? raw : `v${raw}`;
}

const versionTipLines = computed(() => {
  const d = detail.value;
  if (!d) return [];
  const lines: string[] = [];
  if (d.hub_version) {
    lines.push(
      `当前 Hub 版本：${formatVersion(d.hub_version)}${d.hub_build_commit ? ` (${d.hub_build_commit})` : ''}`,
    );
  }
  if (d.node.running_image) {
    lines.push(`当前镜像：${d.node.running_image}`);
  }
  if (d.node.self_update_capable) {
    lines.push(`自更新方式：${d.node.self_update_method || 'docker'}（保留原镜像源前缀，不中断宿主机业务容器）`);
  } else if (d.node.self_update_hint) {
    lines.push(`未启用自更新：${d.node.self_update_hint}`);
  }
  if (d.node.update_message) {
    lines.push(`最近状态：${d.node.update_message}`);
  }
  return lines;
});

function stopUpdatePolling() {
  if (updatePollTimer) {
    clearInterval(updatePollTimer);
    updatePollTimer = null;
  }
}

function ensureUpdatePolling() {
  if (updatePollTimer) return;
  updatePollTimer = setInterval(() => {
    void loadDetail(true);
  }, 4000);
}

async function handleUpgradeNode() {
  if (!detail.value) return;
  upgrading.value = true;
  try {
    const res = await upgradeNodeApi(detail.value.node.id);
    if (res.status === 'updating') {
      toast.success(res.message || '已下发 Agent 在线更新指令');
      ensureUpdatePolling();
    } else if (res.status === 'up_to_date') {
      toast.info(res.message || 'Agent 已是最新镜像');
    } else {
      toast.error(res.message || '当前节点暂不支持在线更新');
    }
    await loadDetail(true);
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '触发 Agent 更新失败');
  } finally {
    upgrading.value = false;
  }
}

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

async function loadDetail(silent = false) {
  if (!nodeId.value) return;
  if (!silent) {
    loading.value = true;
  }
  try {
    detail.value = await getComputeNodeDetailApi(nodeId.value, minutes.value);
    if (detail.value?.node.update_status === 'updating') {
      ensureUpdatePolling();
    } else {
      stopUpdatePolling();
    }
  } catch (err) {
    if (!silent) {
      toast.error(err instanceof Error ? err.message : '加载算力节点详情失败');
    }
  } finally {
    if (!silent) {
      loading.value = false;
    }
  }
}

watch([nodeId, minutes], () => void loadDetail());
onMounted(() => void loadDetail());
onBeforeUnmount(() => stopUpdatePolling());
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
      back-to="/nodes/compute"
    >
      <template #badges>
        <StatusBadge v-if="detail" :value="detail.node.status" />
        <StatusBadge v-if="detail" :value="detail.node.driver_type" />
        <span
          v-if="detail?.node.agent_version"
          class="inline-flex items-center gap-1 px-2 py-0.5 rounded text-xs font-mono-num"
          style="background: var(--bg-subtle); color: var(--text-primary); border: 1px solid var(--border-line)"
        >
          <span>Agent {{ formatVersion(detail.node.agent_version) }}</span>
          <span v-if="detail.node.build_commit" style="color: var(--text-muted)">{{ detail.node.build_commit }}</span>
          <HelpTip v-if="versionTipLines.length > 0" title="Agent 版本与自动更新" :lines="versionTipLines" />
        </span>
        <span
          v-if="detail?.node.update_status === 'updating'"
          class="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium"
          style="background: var(--accent-soft); color: var(--accent)"
        >
          更新中
        </span>
        <span
          v-else-if="detail?.node.update_available"
          class="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium"
          style="background: var(--warn-soft); color: var(--warn)"
        >
          有新版本
        </span>
        <span
          v-else-if="detail?.node.update_status === 'failed'"
          class="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium"
          style="background: var(--danger-soft); color: var(--danger)"
        >
          更新失败
        </span>
        <span
          v-else-if="detail && (detail.tunnel_alive || detail.node.status === 'online')"
          class="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium"
          style="background: var(--ok-soft); color: var(--ok)"
        >
          已是最新
        </span>
      </template>
      <template #actions>
        <button
          v-if="isSuperAdmin && detail && (detail.node.status === 'draining' || detail.node.draining)"
          type="button"
          class="deck-btn deck-btn-primary"
          :disabled="undraining"
          @click="handleUndrainNode"
        >
          <PlayCircle class="w-3.5 h-3.5" />
          <span>{{ undraining ? '恢复中...' : '恢复调度' }}</span>
        </button>
        <button
          v-if="isSuperAdmin && detail"
          type="button"
          class="deck-btn"
          @click="openDrainModal"
        >
          <PauseCircle class="w-3.5 h-3.5" />
          <span>{{ detail.node.status === 'draining' || detail.node.draining ? '驱逐本节点应用' : '排空维护' }}</span>
        </button>
        <button
          v-if="isSuperAdmin && detail && (detail.tunnel_alive || detail.node.status === 'online')"
          type="button"
          class="deck-btn"
          :disabled="upgrading || detail.node.update_status === 'updating' || detail.node.self_update_capable === false"
          :title="
            detail.node.self_update_capable === false
              ? detail.node.self_update_hint || '当前节点不支持在线自更新'
              : '在线拉取最新镜像并更新 Agent'
          "
          @click="handleUpgradeNode"
        >
          <ArrowUpCircle
            class="w-3.5 h-3.5"
            :class="{ 'animate-pulse': upgrading || detail.node.update_status === 'updating' }"
          />
          <span>{{ detail.node.update_status === 'updating' ? '更新中...' : '更新 Agent' }}</span>
        </button>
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
        <button type="button" class="deck-btn" :disabled="loading" @click="loadDetail()">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
      </template>
    </PageHeader>

    <template v-if="detail">
      <!-- 排空维护状态提示条 -->
      <div
        v-if="detail.node.status === 'draining' || detail.node.draining"
        class="deck-panel px-4 py-3 flex flex-wrap items-center justify-between gap-2 text-xs"
        style="border-color: var(--warn); background: var(--warn-soft)"
      >
        <div style="color: var(--text-primary)">
          <strong>当前节点处于排空维护态（draining）</strong>：新应用与新发版将自动跳过此节点，边缘入口网关优先绕行；Agent 断线重启维护期间将保持排空状态直至手动点击「恢复调度」。
        </div>
      </div>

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
                    v-if="app.app_id"
                    :to="appDetailPath(app.app_id)"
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

    <ComputeNodeDrainModal
      :node="drainModalOpen ? (detail?.node || null) : null"
      :all-nodes="allNodes"
      @close="drainModalOpen = false"
      @done="() => loadDetail(true)"
    />
  </div>
</template>
