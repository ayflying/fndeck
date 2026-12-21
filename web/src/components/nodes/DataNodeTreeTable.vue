<script setup lang="ts">
import { reactive, ref, watch } from 'vue';
import {
  Activity,
  ChevronDown,
  ChevronRight,
  ExternalLink,
  GitBranchPlus,
  Pencil,
  Trash2,
} from 'lucide-vue-next';
import type { DataNodeDetailRes, DataNodeItem, DataNodeMemberDetail } from '@/types/api';
import { getDataNodeDetailApi, removeDataNodeMemberApi } from '@/api/datapools';
import { useToast } from '@/composables/useToast';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import ConfirmModal from '@/components/ui/ConfirmModal.vue';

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
  delete: [node: DataNodeItem];
  expand: [nodeId: number];
  refresh: [];
}>();

const toast = useToast();

// 折叠状态（默认全部展开，与树形集群视图一致）
const collapsedMap = reactive<Record<number, boolean>>({});
// 异步加载的各集群实时成员详情（含 CPU / 内存 / 连接数 / 槽位）
const detailMap = reactive<Record<number, DataNodeDetailRes>>({});

// 移除单个成员确认弹窗
const removeMemberCtx = ref<{ node: DataNodeItem; member: DataNodeMemberDetail } | null>(null);
const removingMember = ref(false);

function toggleCollapse(nodeId: number) {
  collapsedMap[nodeId] = !collapsedMap[nodeId];
}

function isExpanded(nodeId: number) {
  return !collapsedMap[nodeId];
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
    version: '',
    removable: m.removable,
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

let fetchSeq = 0;
async function refreshLiveDetails(list: DataNodeItem[]) {
  const seq = ++fetchSeq;
  await Promise.all(
    list.map(async (n) => {
      try {
        const res = await getDataNodeDetailApi(n.id);
        if (seq === fetchSeq) {
          detailMap[n.id] = res;
        }
      } catch {
        // 单节点详情探测失败不影响整表展示
      }
    }),
  );
}

watch(
  () => props.nodes.map((n) => `${n.id}:${n.endpoint_preview}:${n.read_endpoint_preview || ''}:${n.status}`).join('|'),
  () => {
    if (props.nodes.length > 0) {
      void refreshLiveDetails(props.nodes);
    }
  },
  { immediate: true },
);

async function confirmRemoveMember() {
  const ctx = removeMemberCtx.value;
  if (!ctx) return;
  removingMember.value = true;
  try {
    const res = await removeDataNodeMemberApi(ctx.node.id, {
      addr: ctx.member.addr,
      role: ctx.member.role,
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
</script>

<template>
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
      :description="hasPools ? '可点击「新建节点 / 集群」快速创建独立数据容器，或直接填入已有集群连接串接入' : '请先创建一个数据池，再向池内添加数据节点'"
    />

    <div v-else class="deck-table-wrap">
      <table class="deck-table">
        <thead>
          <tr>
            <th>集群 / 成员实例</th>
            <th>状态</th>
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
                <div class="flex items-center gap-1.5">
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
                  <span class="text-[11px] font-mono-num" style="color: var(--text-muted)">
                    ({{ membersForNode(n).length }} 实例)
                  </span>
                </div>
                <div v-if="n.last_error" class="text-[11px] pl-6 truncate max-w-xs" style="color: var(--danger)">
                  {{ n.last_error }}
                </div>
              </td>
              <td><StatusBadge :value="n.status" /></td>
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
                      v-if="engineType === 'pg' || n.mode === 'sentinel' || n.mode === 'cluster'"
                      type="button"
                      class="deck-btn deck-btn-sm !px-2"
                      :title="engineType === 'pg' ? '复用此主库凭据快速添加只读从库' : '复用此集群密码快速扩容新成员节点'"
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
                      title="编辑数据节点"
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

            <!-- 子行：展开的各成员实例（带树形连接线，可直达成员详情与单独移除） -->
            <template v-if="isExpanded(n.id)">
              <tr
                v-for="(m, idx) in membersForNode(n)"
                :key="`${n.id}-${m.role}-${m.addr}`"
                class="text-xs"
              >
                <td class="font-mono-num">
                  <div class="flex items-center gap-2 pl-4">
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
                    <span v-if="m.latency_ms > 0" class="text-[11px]" style="color: var(--text-muted)">
                      {{ m.latency_ms }}ms
                    </span>
                  </div>
                </td>
                <td><StatusBadge :value="m.status" /></td>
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
                <td class="max-w-xs truncate" :style="{ color: m.error ? 'var(--danger)' : 'var(--text-muted)' }" :title="m.error || m.repl_state">
                  {{ m.error || m.repl_state || m.version || '-' }}
                </td>
                <td>
                  <div class="inline-flex items-center gap-1.5">
                    <RouterLink
                      :to="{ path: `/nodes/${engineType}/${n.id}`, query: { member: m.addr } }"
                      class="deck-btn deck-btn-sm !px-2"
                    >
                      详情
                    </RouterLink>
                    <button
                      v-if="isSuperAdmin && m.removable"
                      type="button"
                      class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                      title="仅移除此成员，保留主库与其余成员"
                      @click="removeMemberCtx = { node: n, member: m }"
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
      :message="`确定从 ${removeMemberCtx?.node.name || ''} 移除成员 ${removeMemberCtx?.member.addr || ''}（${removeMemberCtx?.member.role_label || ''}）吗？主库与其余成员不受影响。`"
      confirm-text="确认移除成员"
      :loading="removingMember"
      @close="removeMemberCtx = null"
      @confirm="confirmRemoveMember"
    />
  </div>
</template>
