<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue';
import {
  Activity,
  ArrowLeftRight,
  ChevronDown,
  ChevronRight,
  Cpu,
  ExternalLink,
  GitBranchPlus,
  Loader2,
  Pencil,
  SlidersHorizontal,
  Terminal,
  Trash2,
} from 'lucide-vue-next';
import type { DataNodeDetailRes, DataNodeItem, DataNodeMemberDetail } from '@/types/api';
import { getDataNodeDetailApi, removeDataNodeMemberApi } from '@/api/datapools';
import { useToast } from '@/composables/useToast';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import ConfirmModal from '@/components/ui/ConfirmModal.vue';
import SwitchRoleModal from './SwitchRoleModal.vue';
import DataNodeProvisionLogModal from './DataNodeProvisionLogModal.vue';

const props = defineProps<{
  engineType: 'pg' | 'redis';
  engineLabel: string;
  nodes: DataNodeItem[];
  hasPools: boolean;
  loading: boolean;
  isSuperAdmin: boolean;
  probingNodeId: number | null;
}>();

const emit = defineEmits<{
  probe: [node: DataNodeItem];
  edit: [node: DataNodeItem];
  config: [node: DataNodeItem, targetAddr?: string];
  delete: [node: DataNodeItem];
  expand: [nodeId: number];
  refresh: [];
}>();

const toast = useToast();

// 展开状态（默认全部折叠，用户手动点击后才展开并按需采集实时成员详情）
const expandedMap = reactive<Record<number, boolean>>({});
// 异步加载的各集群实时成员详情（含 CPU / 内存 / 连接数 / 槽位）
const detailMap = reactive<Record<number, DataNodeDetailRes>>({});

// 移除单个成员确认弹窗
const removeMemberCtx = ref<{ node: DataNodeItem; member: DataNodeMemberDetail } | null>(null);
const removeKeepContainer = ref(false);
const removingMember = ref(false);

// Redis Cluster 主从角色切换弹窗
const switchRoleCtx = ref<{ node: DataNodeItem; member: DataNodeMemberDetail } | null>(null);

// 创建/扩容进度与日志弹窗（仅记录节点 ID，随列表自动轮询实时更新进度与日志）
const logModalNodeId = ref<number | null>(null);
const logModalNode = computed<DataNodeItem | null>(
  () => props.nodes.find((n) => n.id === logModalNodeId.value) || null,
);
const activeProvisioningNodes = computed<DataNodeItem[]>(() =>
  props.nodes.filter((n) => n.status === 'provisioning' || n.provision_task?.status === 'running'),
);

function isNodeProvisioning(n: DataNodeItem) {
  return n.status === 'provisioning' || n.provision_task?.status === 'running';
}

function openProvisionLogs(nodeId: number) {
  logModalNodeId.value = nodeId;
}

function toggleCollapse(nodeId: number) {
  const next = !expandedMap[nodeId];
  expandedMap[nodeId] = next;
  if (next) {
    void fetchSingleDetail(nodeId);
  }
}

function isExpanded(nodeId: number) {
  return !!expandedMap[nodeId];
}

function modeLabel(mode: string) {
  switch (mode) {
    case 'primary_replica':
      return '主从读写分离';
    case 'sentinel':
      return '哨兵高可用';
    case 'cluster':
      return '分片集群';
    default:
      return '单机实例';
  }
}

function formatBytes(bytes: number) {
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

function cpuHint(m: DataNodeMemberDetail) {
  if (m.cpu_source === 'redis_process') return '进程';
  if (m.cpu_source === 'host_agent') return m.host_node_name ? `主机 ${m.host_node_name}` : '宿主机';
  return '';
}

function canSwitchRole(n: DataNodeItem, m: DataNodeMemberDetail) {
  return (
    props.isSuperAdmin &&
    n.engine_type === 'redis' &&
    n.mode === 'cluster' &&
    m.status === 'online' &&
    (m.role === 'master' || m.role === 'replica') &&
    membersForNode(n).length >= 2
  );
}

/** 优先使用实时采集回来的成员列表，尚未返回时用静态摘要占位实现首屏秒开 */
function membersForNode(n: DataNodeItem): DataNodeMemberDetail[] {
  const live = detailMap[n.id]?.members;
  if (live && live.length > 0) return live;
  return (n.members || []).map((m) => ({
    addr: m.addr,
    role: m.role,
    role_label: m.role_label,
    status: n.status === 'online' ? 'online' : 'offline',
    latency_ms: 0,
    version: m.version || n.version || '',
    removable: m.removable,
    managed: m.managed,
    agent_node_name: m.agent_node_name,
    slots: '',
    cpu_percent: -1,
    cpu_source: '',
    host_node_name: '',
    host_cpu_percent: -1,
    host_mem_percent: -1,
    memory_used_bytes: 0,
    memory_limit_bytes: 0,
    memory_percent: -1,
    connections: 0,
    max_connections: 0,
    active_queries: 0,
    ops_per_sec: 0,
    key_count: 0,
    hit_rate: -1,
    db_size_bytes: 0,
    repl_state: '',
    uptime_sec: 0,
    error: '',
  }));
}

async function fetchSingleDetail(nodeId: number) {
  try {
    const res = await getDataNodeDetailApi(nodeId);
    detailMap[nodeId] = res;
    // 若后端实时探测自动自愈了父节点状态或清除了陈旧报错，立即同步刷新列表消除父子状态不一致
    const cur = props.nodes.find((item) => item.id === nodeId);
    if (
      cur &&
      res?.node &&
      (cur.status !== res.node.status || (cur.last_error || '') !== (res.node.last_error || ''))
    ) {
      emit('refresh');
    }
  } catch {
    // 单节点详情探测失败不影响整表展示
  }
}

watch(
  () =>
    props.nodes
      .map((n) => `${n.id}:${n.mode}:${n.endpoint_preview}:${n.read_endpoint_preview || ''}:${n.status}`)
      .join('|'),
  () => {
    // 仅刷新当前已被用户展开的集群详情，避免折叠状态下产生多余实时探测
    for (const n of props.nodes) {
      if (expandedMap[n.id]) {
        void fetchSingleDetail(n.id);
      }
    }
  },
);

function openRemoveMember(node: DataNodeItem, member: DataNodeMemberDetail) {
  removeMemberCtx.value = { node, member };
  removeKeepContainer.value = false;
}

async function confirmRemoveMember() {
  const ctx = removeMemberCtx.value;
  if (!ctx) return;
  removingMember.value = true;
  try {
    const res = await removeDataNodeMemberApi(ctx.node.id, {
      addr: ctx.member.addr,
      role: ctx.member.role,
      keep_container: ctx.member.managed ? removeKeepContainer.value : undefined,
    });
    toast.success(res.message || '成员已移除');
    removeMemberCtx.value = null;
    emit('refresh');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '移除成员失败');
  } finally {
    removingMember.value = false;
  }
}

function handleRoleSwitched() {
  const nodeId = switchRoleCtx.value?.node.id;
  if (nodeId) {
    void fetchSingleDetail(nodeId);
  }
  emit('refresh');
}
</script>

<template>
  <div class="w-full flex flex-col gap-3">
    <!-- 正在后台创建 / 扩容中的数据节点进度列表 -->
    <div
      v-if="activeProvisioningNodes.length > 0"
      class="deck-panel p-4 border flex flex-col gap-3"
      style="border-color: var(--accent); background: var(--accent-soft)"
    >
      <div class="flex items-center justify-between gap-2 flex-wrap">
        <div class="flex items-center gap-2 text-xs font-semibold" style="color: var(--accent)">
          <Loader2 class="w-4 h-4 animate-spin shrink-0" />
          <span>
            正在后台部署 {{ activeProvisioningNodes.length }} 个 {{ engineLabel }} 任务（自动每 2.5 秒刷新状态）
          </span>
        </div>
        <span class="text-[11px]" style="color: var(--text-secondary)">
          部署在后台持续执行，可随时切换页面或点击查看完整日志
        </span>
      </div>
      <div class="flex flex-col gap-2">
        <div
          v-for="item in activeProvisioningNodes"
          :key="`prov-${item.id}`"
          class="rounded-md border px-3 py-2.5 flex flex-col gap-1.5"
          style="border-color: var(--border-line); background: var(--bg-surface)"
        >
          <div class="flex items-center justify-between gap-2 flex-wrap">
            <div class="flex items-center gap-2 min-w-0">
              <span class="font-semibold text-xs truncate" style="color: var(--text-primary)">
                {{ item.name }}
              </span>
              <span class="text-[11px] font-mono-num" style="color: var(--text-muted)">
                {{ item.provision_task?.action === 'provision_member' ? `扩容成员 ${item.provision_task?.target || ''}` : modeLabel(item.mode) }}
              </span>
            </div>
            <div class="flex items-center gap-2 shrink-0">
              <span class="font-mono-num text-xs font-semibold" style="color: var(--accent)">
                {{ item.provision_task?.progress ?? 10 }}%
              </span>
              <button
                type="button"
                class="deck-btn deck-btn-sm"
                @click="openProvisionLogs(item.id)"
              >
                <Terminal class="w-3 h-3" />
                <span>查看进度与日志</span>
              </button>
            </div>
          </div>
          <div class="w-full h-1.5 rounded-full overflow-hidden" style="background: rgba(0, 0, 0, 0.08)">
            <div
              class="h-full rounded-full transition-all duration-500"
              :style="{
                width: `${Math.max(8, Math.min(100, item.provision_task?.progress ?? 10))}%`,
                background: 'var(--accent)',
              }"
            />
          </div>
          <div class="text-[11px] truncate" style="color: var(--text-secondary)">
            {{ item.provision_task?.stage || '正在算力节点部署容器...' }}
          </div>
        </div>
      </div>
    </div>

    <div class="deck-panel overflow-hidden">
    <div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border-line)">
      <h2 class="text-sm font-semibold">已纳管 {{ engineLabel }} 集群与成员实例</h2>
      <span class="text-xs" style="color: var(--text-muted)">
        共 {{ nodes.length }} 组 · 点击任意集群或成员可进入详情页
      </span>
    </div>

    <EmptyState
      v-if="!loading && nodes.length === 0"
      :title="`暂未纳管任何 ${engineLabel} 数据节点`"
      :description="
        hasPools
          ? '可点击「新建节点 / 集群」在在线算力节点上一键自动部署，或使用 Compose 编排/外部连接串接入'
          : '请先创建一个数据池，再向池内添加数据节点'
      "
    />

    <div v-else class="deck-table-wrap">
      <table class="deck-table">
        <thead>
          <tr>
            <th>集群 / 成员实例</th>
            <th>状态</th>
            <th>数据库版本</th>
            <th>角色 / 形态</th>
            <th>CPU 使用率</th>
            <th>{{ engineType === 'pg' ? '连接 / 库体积' : '内存 / 吞吐' }}</th>
            <th>所属池 / 同步状态</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <template v-for="n in nodes" :key="n.id">
            <!-- 父行：集群概览 -->
            <tr style="background: var(--bg-subtle)">
              <td class="font-medium">
                <div class="flex items-center gap-1.5 flex-wrap">
                  <button
                    type="button"
                    class="p-0.5 rounded hover:opacity-80 cursor-pointer shrink-0"
                    style="color: var(--text-muted)"
                    :title="isExpanded(n.id) ? '折叠成员' : '展开成员'"
                    @click="toggleCollapse(n.id)"
                  >
                    <ChevronDown v-if="isExpanded(n.id)" class="w-4 h-4" />
                    <ChevronRight v-else class="w-4 h-4" />
                  </button>
                  <RouterLink
                    :to="`/nodes/${engineType}/${n.id}`"
                    class="font-semibold hover:underline"
                    style="color: var(--accent)"
                  >
                    {{ n.name }}
                  </RouterLink>
                  <span
                    v-if="n.managed"
                    class="inline-flex items-center gap-1 px-1.5 py-0.5 rounded text-[10px] font-medium"
                    style="background: var(--accent-soft); color: var(--accent)"
                    title="由算力节点自动部署托管，支持在线修改运行参数与切换单机/集群模式"
                  >
                    <Cpu class="w-3 h-3" />
                    算力托管
                  </span>
                  <span
                    v-else
                    class="inline-flex items-center px-1.5 py-0.5 rounded text-[10px]"
                    style="background: var(--bg-surface); color: var(--text-muted); border: 1px solid var(--border-line)"
                    title="手动 Compose 编排或外部连接串接入，参数需在宿主机/外部控制台修改"
                  >
                    手动/外部
                  </span>
                  <span class="text-[11px] font-mono-num" style="color: var(--text-muted)">
                    ({{ membersForNode(n).length }} 实例)
                  </span>
                </div>
                <div
                  v-if="isNodeProvisioning(n)"
                  class="mt-1.5 pl-6 flex flex-col gap-1 max-w-md"
                >
                  <div class="flex items-center gap-2 text-[11px]" style="color: var(--accent)">
                    <Loader2 class="w-3 h-3 animate-spin shrink-0" />
                    <span class="truncate">{{ n.provision_task?.stage || '正在后台部署容器...' }}</span>
                    <span class="font-mono-num font-semibold shrink-0">{{ n.provision_task?.progress ?? 10 }}%</span>
                  </div>
                  <div class="w-full h-1.5 rounded-full overflow-hidden" style="background: rgba(0, 0, 0, 0.08)">
                    <div
                      class="h-full rounded-full transition-all duration-500"
                      :style="{
                        width: `${Math.max(8, Math.min(100, n.provision_task?.progress ?? 10))}%`,
                        background: 'var(--accent)',
                      }"
                    />
                  </div>
                </div>
                <div
                  v-else-if="n.provision_task?.status === 'failed'"
                  class="mt-1 pl-6 flex items-center gap-2 text-[11px] max-w-md"
                  style="color: var(--danger)"
                >
                  <span class="truncate">{{ n.provision_task.error || n.last_error || '部署失败' }}</span>
                  <button
                    type="button"
                    class="underline shrink-0 cursor-pointer"
                    @click="openProvisionLogs(n.id)"
                  >
                    查看日志
                  </button>
                </div>
                <div v-else-if="n.last_error" class="text-[11px] pl-6 truncate max-w-xs" style="color: var(--danger)">
                  {{ n.last_error }}
                </div>
              </td>
              <td><StatusBadge :value="n.status" /></td>
              <td class="text-xs font-mono-num whitespace-nowrap">
                <span v-if="n.version" style="color: var(--text-primary)">{{ n.version }}</span>
                <span v-else style="color: var(--text-muted)">-</span>
              </td>
              <td class="text-xs">
                <span class="font-medium">{{ modeLabel(n.mode) }}</span>
                <span v-if="n.master_name" class="ml-1 text-[11px] font-mono-num" style="color: var(--text-muted)">
                  ({{ n.master_name }})
                </span>
              </td>
              <td class="text-xs font-mono-num" style="color: var(--text-muted)">
                见下方成员
              </td>
              <td class="text-xs font-mono-num" style="color: var(--text-secondary)">
                已绑 {{ n.bound_apps }} 应用
              </td>
              <td class="text-xs font-mono-num" style="color: var(--text-muted)">
                池：{{ n.pool_slug }}
              </td>
              <td>
                <div class="inline-flex items-center gap-1.5 flex-wrap">
                  <button
                    v-if="n.provision_task"
                    type="button"
                    class="deck-btn deck-btn-sm !px-2"
                    :title="isNodeProvisioning(n) ? '查看实时创建进度与日志' : '查看最近一次部署创建日志'"
                    @click="openProvisionLogs(n.id)"
                  >
                    <Loader2 v-if="isNodeProvisioning(n)" class="w-3.5 h-3.5 animate-spin" style="color: var(--accent)" />
                    <Terminal v-else class="w-3.5 h-3.5" />
                    <span>{{ isNodeProvisioning(n) ? '进度/日志' : '日志' }}</span>
                  </button>
                  <RouterLink
                    :to="`/nodes/${engineType}/${n.id}`"
                    class="deck-btn deck-btn-sm !px-2"
                    title="进入集群与成员详情页"
                  >
                    <ExternalLink class="w-3.5 h-3.5" />
                    <span>详情</span>
                  </RouterLink>
                  <template v-if="isSuperAdmin">
                    <button
                      v-if="n.managed"
                      type="button"
                      class="deck-btn deck-btn-sm !px-2"
                      title="在线修改算力托管容器的运行参数或切换单机/集群模式"
                      @click="emit('config', n)"
                    >
                      <SlidersHorizontal class="w-3.5 h-3.5" />
                      <span>改参数/模式</span>
                    </button>
                    <button
                      v-if="engineType === 'pg' || n.mode === 'sentinel' || n.mode === 'cluster'"
                      type="button"
                      class="deck-btn deck-btn-sm !px-2"
                      :title="engineType === 'pg' ? '向此主库添加只读从库（支持算力自动部署或编排）' : '向此集群扩容新成员（支持算力自动部署或编排）'"
                      @click="emit('expand', n.id)"
                    >
                      <GitBranchPlus class="w-3.5 h-3.5" />
                      <span>{{ engineType === 'pg' ? '加从库' : '加成员' }}</span>
                    </button>
                    <button
                      type="button"
                      class="deck-btn deck-btn-sm !px-2"
                      title="实时探测连通性"
                      :disabled="probingNodeId === n.id"
                      @click="emit('probe', n)"
                    >
                      <Activity class="w-3.5 h-3.5" :class="{ 'animate-pulse': probingNodeId === n.id }" />
                    </button>
                    <button
                      type="button"
                      class="deck-btn deck-btn-sm !px-2"
                      title="编辑名称、所属池、状态或连接串"
                      @click="emit('edit', n)"
                    >
                      <Pencil class="w-3.5 h-3.5" />
                    </button>
                    <button
                      type="button"
                      class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                      title="删除整个集群/节点"
                      @click="emit('delete', n)"
                    >
                      <Trash2 class="w-3.5 h-3.5" />
                    </button>
                  </template>
                </div>
              </td>
            </tr>

            <!-- 子行：展开的各成员实例（带树形连接线，可直达成员详情、角色切换与单独移除） -->
            <template v-if="isExpanded(n.id)">
              <tr
                v-for="(m, idx) in membersForNode(n)"
                :key="`${n.id}-${m.role}-${m.addr}`"
                class="text-xs"
              >
                <td class="font-mono-num">
                  <div class="flex items-center gap-2 pl-4 flex-wrap">
                    <span class="select-none" style="color: var(--text-muted)">
                      {{ idx === membersForNode(n).length - 1 ? '└─' : '├─' }}
                    </span>
                    <RouterLink
                      :to="{ path: `/nodes/${engineType}/${n.id}`, query: { member: m.addr } }"
                      class="hover:underline font-medium"
                      style="color: var(--accent)"
                    >
                      {{ m.addr }}
                    </RouterLink>
                    <span
                      v-if="m.managed"
                      class="px-1.5 py-0.5 rounded text-[10px]"
                      style="background: var(--accent-soft); color: var(--accent)"
                      :title="m.container_name ? `托管容器：${m.container_name}` : '算力托管实例'"
                    >
                      {{ m.agent_node_name ? `算力·${m.agent_node_name}` : '托管' }}
                    </span>
                    <span v-if="m.latency_ms > 0" class="text-[11px]" style="color: var(--text-muted)">
                      {{ m.latency_ms }}ms
                    </span>
                  </div>
                </td>
                <td><StatusBadge :value="m.status" /></td>
                <td class="font-mono-num whitespace-nowrap">
                  <span v-if="m.version || n.version" style="color: var(--text-primary)">{{ m.version || n.version }}</span>
                  <span v-else style="color: var(--text-muted)">-</span>
                </td>
                <td>
                  <span
                    class="inline-flex items-center px-2 py-0.5 rounded text-[11px]"
                    style="background: var(--bg-subtle); color: var(--text-primary)"
                  >
                    {{ m.role_label }}
                  </span>
                  <span v-if="m.slots" class="ml-1.5 font-mono-num text-[11px]" style="color: var(--accent)">
                    [{{ m.slots }}]
                  </span>
                </td>
                <td class="font-mono-num">
                  <template v-if="m.cpu_percent >= 0">
                    <span class="font-semibold">{{ m.cpu_percent.toFixed(1) }}%</span>
                    <span v-if="cpuHint(m)" class="ml-1 text-[10px]" style="color: var(--text-muted)">
                      ({{ cpuHint(m) }})
                    </span>
                  </template>
                  <span v-else style="color: var(--text-muted)">-</span>
                </td>
                <td class="font-mono-num" style="color: var(--text-secondary)">
                  <template v-if="engineType === 'pg'">
                    <span v-if="m.status === 'online'">
                      连接 {{ m.connections }} · {{ formatBytes(m.db_size_bytes) }}
                    </span>
                    <span v-else style="color: var(--text-muted)">-</span>
                  </template>
                  <template v-else>
                    <span v-if="m.status === 'online'">
                      {{ formatBytes(m.memory_used_bytes) }} · {{ m.ops_per_sec }} ops/s
                    </span>
                    <span v-else style="color: var(--text-muted)">-</span>
                  </template>
                </td>
                <td
                  class="max-w-xs truncate"
                  :style="{ color: m.error ? 'var(--danger)' : 'var(--text-muted)' }"
                  :title="m.error || m.repl_state"
                >
                  {{ m.error || m.repl_state || '-' }}
                </td>
                <td>
                  <div class="inline-flex items-center gap-1.5 flex-wrap">
                    <RouterLink
                      :to="{ path: `/nodes/${engineType}/${n.id}`, query: { member: m.addr } }"
                      class="deck-btn deck-btn-sm !px-2"
                    >
                      详情
                    </RouterLink>
                    <button
                      v-if="canSwitchRole(n, m)"
                      type="button"
                      class="deck-btn deck-btn-sm !px-2"
                      :title="m.role === 'master' ? '将此 0 槽主分片在线切换为从副本（副分片）' : '将此从副本提升为主分片'"
                      @click="switchRoleCtx = { node: n, member: m }"
                    >
                      <ArrowLeftRight class="w-3 h-3" />
                      <span>{{ m.role === 'master' ? '转副分片' : '升主分片' }}</span>
                    </button>
                    <button
                      v-if="isSuperAdmin && m.removable"
                      type="button"
                      class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                      title="仅移除此成员，保留主库与其余成员"
                      @click="openRemoveMember(n, m)"
                    >
                      <Trash2 class="w-3 h-3" />
                      <span>移除</span>
                    </button>
                  </div>
                </td>
              </tr>
            </template>
          </template>
        </tbody>
      </table>
    </div>

    <ConfirmModal
      :open="!!removeMemberCtx"
      title="确认移除集群成员"
      :message="
        removeMemberCtx?.member.managed
          ? `确定从 ${removeMemberCtx.node.name} 移除算力托管成员 ${removeMemberCtx.member.addr}（${removeMemberCtx.member.role_label}）吗？将自动彻底删除该成员的宿主机容器与数据卷，不留残留；主库与其余成员不受影响。`
          : `确定从 ${removeMemberCtx?.node.name || ''} 移除成员 ${removeMemberCtx?.member.addr || ''}（${removeMemberCtx?.member.role_label || ''}）吗？主库与其余成员不受影响。`
      "
      confirm-text="确认移除成员"
      :loading="removingMember"
      @close="removeMemberCtx = null"
      @confirm="confirmRemoveMember"
    >
      <div
        v-if="removeMemberCtx?.member.managed"
        class="mt-3 flex flex-col gap-2 text-xs rounded-md border px-3 py-2.5"
        style="border-color: var(--border-line); background: var(--bg-subtle)"
      >
        <label class="flex items-center gap-2 cursor-pointer" style="color: var(--text-muted)">
          <input v-model="removeKeepContainer" type="checkbox" />
          <span>跳过宿主机清理，仅删除集群记录（宿主机已永久离线时勾选）</span>
        </label>
      </div>
    </ConfirmModal>

    <SwitchRoleModal
      :open="!!switchRoleCtx"
      :node-id="switchRoleCtx?.node.id || 0"
      :node-name="switchRoleCtx?.node.name || ''"
      :member="switchRoleCtx?.member || null"
      :all-members="switchRoleCtx ? membersForNode(switchRoleCtx.node) : []"
      @close="switchRoleCtx = null"
      @switched="handleRoleSwitched"
    />

    <DataNodeProvisionLogModal
      :open="!!logModalNode"
      :node="logModalNode"
      @close="logModalNodeId = null"
      @refresh="emit('refresh')"
    />
    </div>
  </div>
</template>
