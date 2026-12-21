<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue';
import {
  Activity,
  Check,
  Copy,
  Eye,
  EyeOff,
  FileCode2,
  GitBranchPlus,
  Pencil,
  Plus,
  RefreshCw,
  Trash2,
  X,
} from 'lucide-vue-next';
import type { DataNodeItem, DataPoolItem } from '@/types/api';
import {
  createDataNodeApi,
  deleteDataNodeApi,
  deleteDataPoolApi,
  testDataNodeApi,
  updateDataNodeApi,
  upsertDataPoolApi,
} from '@/api/datapools';
import { useToast } from '@/composables/useToast';
import {
  buildDataNodeCompose,
  generateSafePassword,
  type DataNodeComposeResult,
} from '@/utils/dataNodeManifest';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import ConfirmModal from '@/components/ui/ConfirmModal.vue';
import FormField from '@/components/ui/FormField.vue';
import CopyBlock from '@/components/ui/CopyBlock.vue';
import DataNodeMemberModal from './DataNodeMemberModal.vue';

const props = defineProps<{
  engineType: 'pg' | 'redis';
  pools: DataPoolItem[];
  nodes: DataNodeItem[];
  loading: boolean;
  isSuperAdmin: boolean;
}>();

const emit = defineEmits<{
  refresh: [];
}>();

const toast = useToast();

const engineLabel = computed(() => (props.engineType === 'pg' ? 'PostgreSQL' : 'Redis'));

// 新建/编辑数据池
const poolOpen = ref(false);
const savingPool = ref(false);
const editingPoolSlug = ref('');
const poolForm = reactive({
  slug: '',
  name: '',
  visibility: 'public',
  is_default: false,
  note: '',
});

// 纳管/编辑数据节点
const nodeOpen = ref(false);
const savingNode = ref(false);
const testingNode = ref(false);
const probingNodeId = ref<number | null>(null);
const editingNode = ref<DataNodeItem | null>(null);
const nodeForm = reactive({
  pool_slug: '',
  name: '',
  mode: 'standalone',
  dsn: '',
  read_dsn: '',
  clear_read_dsn: false,
  master_name: '',
  status: 'online',
});

// Compose 编排生成助手（位于节点弹框内，一键生成 docker-compose.yml 并回填 DSN）
const composeHelperOpen = ref(false);
const composeForm = reactive({
  host: '',
  port: 5435,
  sentinelPort: 26380,
  dbName: 'fndeck_apps',
  maxMemoryMb: 512,
  password: '',
});
const generatedCompose = ref<DataNodeComposeResult | null>(null);

// 向已有集群 / 主库扩容添加成员弹框（无需手填已有密码与连接串）
const memberModalOpen = ref(false);
const memberTargetNodeId = ref<number | null>(null);
const expandableNodes = computed(() =>
  props.engineType === 'pg'
    ? props.nodes
    : props.nodes.filter((n) => n.mode === 'sentinel' || n.mode === 'cluster'),
);

function openMemberModal(nodeId?: number) {
  memberTargetNodeId.value = nodeId ?? expandableNodes.value[0]?.id ?? null;
  memberModalOpen.value = true;
}

function formatPgAutoNodeName(dbName: string) {
  const cleaned =
    (dbName || 'fndeck_apps')
      .trim()
      .toLowerCase()
      .replace(/[^a-z0-9_-]/g, '_')
      .replace(/_+/g, '_')
      .replace(/^[_-]+|[_-]+$/g, '') || 'fndeck_apps';
  return `fndeck-${cleaned}`;
}

function nextDefaultNodeName() {
  if (props.engineType === 'pg') {
    return formatPgAutoNodeName(composeForm.dbName || 'fndeck_apps');
  }
  const nextNum = props.nodes.length + 1;
  return `redis-kv-${String(nextNum).padStart(2, '0')}`;
}

// 记录 PG 自动生成的节点名，便于修改数据库名时同步更新节点名（若用户手改了则不覆盖）
const lastAutoPgName = ref('');

// 连接串默认明文显示，方便核对和微调；同时避免 type="password" 触发浏览器或密码管理器误弹窗遮挡
const showDsn = ref(true);
const showReadDsn = ref(true);
const copiedDsn = ref(false);

async function copyDsnValue() {
  const val = nodeForm.dsn.trim();
  if (!val) return;
  try {
    await navigator.clipboard.writeText(val);
  } catch {
    const ta = document.createElement('textarea');
    ta.value = val;
    document.body.appendChild(ta);
    ta.select();
    document.execCommand('copy');
    document.body.removeChild(ta);
  }
  copiedDsn.value = true;
  toast.success('连接串已复制');
  window.setTimeout(() => {
    copiedDsn.value = false;
  }, 1500);
}

// 删除确认
const deletePoolTarget = ref<DataPoolItem | null>(null);
const deletingPool = ref(false);
const deleteNodeTarget = ref<DataNodeItem | null>(null);
const deletingNode = ref(false);
// 单独移除 PG 只读从库确认（保留主库）
const removeReplicaTarget = ref<DataNodeItem | null>(null);
const removingReplica = ref(false);

const modeOptions = computed(() => {
  if (props.engineType === 'pg') {
    return [
      { value: 'standalone', label: '单机 / 高可用虚拟入口 (standalone)' },
      { value: 'primary_replica', label: '主从读写分离 (primary_replica)' },
    ];
  }
  return [
    { value: 'standalone', label: '单机模式 (standalone)' },
    { value: 'sentinel', label: '哨兵高可用 (sentinel)' },
    { value: 'cluster', label: '分片集群 (cluster)' },
  ];
});

function modeLabel(mode: string) {
  switch (mode) {
    case 'primary_replica':
      return '主从读写分离';
    case 'sentinel':
      return '哨兵集群';
    case 'cluster':
      return '分片集群';
    default:
      return '单机/统一入口';
  }
}

function openPoolModal(p?: DataPoolItem) {
  if (p) {
    editingPoolSlug.value = p.slug;
    poolForm.slug = p.slug;
    poolForm.name = p.name;
    poolForm.visibility = p.visibility;
    poolForm.is_default = p.is_default;
    poolForm.note = p.note || '';
  } else {
    editingPoolSlug.value = '';
    poolForm.slug = '';
    poolForm.name = '';
    poolForm.visibility = 'public';
    poolForm.is_default = props.pools.length === 0;
    poolForm.note = '';
  }
  poolOpen.value = true;
}

async function savePool() {
  savingPool.value = true;
  try {
    await upsertDataPoolApi({
      slug: poolForm.slug.trim(),
      name: poolForm.name.trim(),
      engine_type: props.engineType,
      visibility: poolForm.visibility,
      is_default: poolForm.is_default,
      note: poolForm.note.trim(),
    });
    toast.success(`${engineLabel.value} 数据池已保存`);
    poolOpen.value = false;
    emit('refresh');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存数据池失败');
  } finally {
    savingPool.value = false;
  }
}

function openCreateNodeModal(showCompose = false) {
  editingNode.value = null;
  nodeForm.pool_slug = props.pools[0]?.slug || '';
  composeForm.host = location.hostname || '192.168.50.243';
  composeForm.port = props.engineType === 'pg' ? 5435 : 6380;
  composeForm.sentinelPort = 26380;
  composeForm.dbName = 'fndeck_apps';
  composeForm.maxMemoryMb = 512;
  composeForm.password = generateSafePassword(22);

  nodeForm.name = nextDefaultNodeName();
  lastAutoPgName.value = props.engineType === 'pg' ? nodeForm.name : '';
  nodeForm.mode = 'standalone';
  nodeForm.dsn = '';
  nodeForm.read_dsn = '';
  nodeForm.clear_read_dsn = false;
  nodeForm.master_name = '';
  nodeForm.status = '';

  generatedCompose.value = null;
  showDsn.value = true;
  showReadDsn.value = true;
  copiedDsn.value = false;
  composeHelperOpen.value = showCompose;
  if (showCompose) {
    regenerateCompose();
  }
  nodeOpen.value = true;
}

function openEditNodeModal(n: DataNodeItem) {
  editingNode.value = n;
  nodeForm.pool_slug = n.pool_slug;
  nodeForm.name = n.name;
  nodeForm.mode = n.mode || 'standalone';
  nodeForm.dsn = '';
  nodeForm.read_dsn = '';
  nodeForm.clear_read_dsn = false;
  nodeForm.master_name = n.master_name || '';
  nodeForm.status = n.status || 'online';
  composeHelperOpen.value = false;
  generatedCompose.value = null;
  showDsn.value = true;
  showReadDsn.value = true;
  copiedDsn.value = false;
  nodeOpen.value = true;
}

function regenerateCompose(newPassword = false) {
  if (newPassword || !composeForm.password) {
    composeForm.password = generateSafePassword(22);
  }
  if (props.engineType === 'redis' && nodeForm.mode === 'sentinel' && !nodeForm.master_name.trim()) {
    nodeForm.master_name = 'mymaster';
  }
  const res = buildDataNodeCompose({
    engineType: props.engineType,
    mode: nodeForm.mode,
    nodeName: nodeForm.name,
    host: composeForm.host,
    port: Number(composeForm.port),
    sentinelPort: Number(composeForm.sentinelPort) || 26380,
    masterName: nodeForm.master_name.trim() || 'mymaster',
    password: composeForm.password,
    dbName: composeForm.dbName,
    maxMemoryMb: Number(composeForm.maxMemoryMb),
  });
  generatedCompose.value = res;
  nodeForm.dsn = res.dsn;
}

// PG 修改数据库名时，若节点名未手动改成其他值则同步跟随为 fndeck-<数据库名>
watch(
  () => composeForm.dbName,
  (nextDb) => {
    if (props.engineType !== 'pg' || !nodeOpen.value || editingNode.value) return;
    const autoName = formatPgAutoNodeName(nextDb);
    if (!nodeForm.name.trim() || nodeForm.name === lastAutoPgName.value) {
      nodeForm.name = autoName;
      lastAutoPgName.value = autoName;
    }
  },
);

// 切换部署形态或修改编排参数时，若编排助手处于展开状态则自动实时刷新编排与连接串（无需手动点刷新）
watch(
  () => [
    nodeForm.mode,
    nodeForm.name,
    nodeForm.master_name,
    composeForm.host,
    composeForm.port,
    composeForm.sentinelPort,
    composeForm.dbName,
    composeForm.maxMemoryMb,
  ],
  () => {
    if (nodeOpen.value && !editingNode.value && composeHelperOpen.value) {
      regenerateCompose(false);
    }
  },
);

async function handleTestFormConnection() {
  testingNode.value = true;
  try {
    const res = await testDataNodeApi({
      node_id: editingNode.value?.id,
      engine_type: props.engineType,
      mode: nodeForm.mode,
      dsn: nodeForm.dsn.trim() || undefined,
      read_dsn: nodeForm.read_dsn.trim() || undefined,
      master_name: nodeForm.master_name.trim() || undefined,
    });
    if (res.ok) {
      toast.success(`${res.message}（${res.latency_ms}ms）`);
    } else {
      toast.error(`探测失败：${res.message}`);
    }
    if (editingNode.value) {
      emit('refresh');
    }
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '测试连通性失败');
  } finally {
    testingNode.value = false;
  }
}

async function handleProbeExistingNode(n: DataNodeItem) {
  probingNodeId.value = n.id;
  try {
    const res = await testDataNodeApi({ node_id: n.id });
    if (res.ok) {
      toast.success(`${n.name}：${res.message}（${res.latency_ms}ms）`);
    } else {
      toast.error(`${n.name} 探测失败：${res.message}`);
    }
    emit('refresh');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '探测数据节点失败');
  } finally {
    probingNodeId.value = null;
  }
}

async function saveNode() {
  savingNode.value = true;
  try {
    if (editingNode.value) {
      await updateDataNodeApi(editingNode.value.id, {
        pool_slug: nodeForm.pool_slug,
        name: nodeForm.name.trim(),
        mode: nodeForm.mode,
        dsn: nodeForm.dsn.trim() || undefined,
        read_dsn: nodeForm.read_dsn.trim() || undefined,
        clear_read_dsn: nodeForm.clear_read_dsn || undefined,
        master_name: nodeForm.master_name.trim(),
        status: nodeForm.status || undefined,
      });
      toast.success('数据节点配置已更新');
    } else {
      await createDataNodeApi({
        pool_slug: nodeForm.pool_slug,
        name: nodeForm.name.trim(),
        mode: nodeForm.mode,
        dsn: nodeForm.dsn.trim(),
        read_dsn: nodeForm.read_dsn.trim() || undefined,
        master_name: nodeForm.master_name.trim() || undefined,
        status: nodeForm.status || undefined,
      });
      toast.success('数据节点已加密保存并纳管入池');
    }
    nodeOpen.value = false;
    emit('refresh');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存数据节点失败');
  } finally {
    savingNode.value = false;
  }
}

async function confirmDeletePool() {
  if (!deletePoolTarget.value) return;
  deletingPool.value = true;
  try {
    await deleteDataPoolApi(deletePoolTarget.value.id);
    toast.success(`已删除数据池 ${deletePoolTarget.value.name}`);
    deletePoolTarget.value = null;
    emit('refresh');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '删除数据池失败');
  } finally {
    deletingPool.value = false;
  }
}

async function confirmDeleteNode() {
  if (!deleteNodeTarget.value) return;
  deletingNode.value = true;
  try {
    await deleteDataNodeApi(deleteNodeTarget.value.id);
    toast.success(`已移除数据节点 ${deleteNodeTarget.value.name}`);
    deleteNodeTarget.value = null;
    emit('refresh');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '移除数据节点失败');
  } finally {
    deletingNode.value = false;
  }
}

async function confirmRemoveReplica() {
  const target = removeReplicaTarget.value;
  if (!target) return;
  removingReplica.value = true;
  try {
    await updateDataNodeApi(target.id, {
      pool_slug: target.pool_slug,
      name: target.name,
      mode: 'standalone',
      clear_read_dsn: true,
      status: target.status,
    });
    toast.success(`已解除 ${target.name} 的只读从库并切回单机模式`);
    removeReplicaTarget.value = null;
    emit('refresh');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '移除只读从库失败');
  } finally {
    removingReplica.value = false;
  }
}
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <!-- 顶部说明与操作条 -->
    <div class="deck-panel p-4 flex flex-wrap items-center justify-between gap-3">
      <div class="flex flex-col gap-1 min-w-0">
        <div class="text-sm font-semibold">
          {{ engineLabel }} 用户数据资源池
        </div>
        <p class="text-xs" style="color: var(--text-muted)">
          {{
            engineType === 'pg'
              ? '专门承载用户应用的独立 PostgreSQL Schema，与 Hub 主库物理隔离；支持单机、主从读写分离或外部高可用 PG 集群接入，新建应用自动按池内最少应用数均衡落库。'
              : '专门承载用户应用的 KV 缓存，与 Hub 系统 Redis（路由/限流/总线）物理隔离；原生支持单机、哨兵（Sentinel）与分片集群（Cluster）。'
          }}
        </p>
      </div>
      <div v-if="isSuperAdmin" class="flex items-center gap-2 flex-wrap">
        <button type="button" class="deck-btn" @click="openPoolModal()">
          <Plus class="w-3.5 h-3.5" />
          新建{{ engineLabel }}池
        </button>
        <button
          v-if="expandableNodes.length > 0"
          type="button"
          class="deck-btn"
          :title="engineType === 'pg' ? '直接选择已有 PG 主库并生成只读从库编排' : '直接选择已有 Redis 集群自动复用密码扩容新节点'"
          @click="openMemberModal()"
        >
          <GitBranchPlus class="w-3.5 h-3.5" />
          {{ engineType === 'pg' ? '向已有主库加从库' : '向已有集群加成员' }}
        </button>
        <button
          type="button"
          class="deck-btn deck-btn-primary"
          :disabled="pools.length === 0"
          title="按单机 / 哨兵 / 集群形态生成可直接部署的 docker-compose.yml 并接入"
          @click="openCreateNodeModal(true)"
        >
          <FileCode2 class="w-3.5 h-3.5" />
          新建节点 / 集群
        </button>
        <button
          type="button"
          class="deck-btn"
          :disabled="pools.length === 0"
          title="直接粘贴外部已有数据库或集群的连接串接入"
          @click="openCreateNodeModal(false)"
        >
          <Plus class="w-3.5 h-3.5" />
          手填连接串接入
        </button>
      </div>
    </div>

    <!-- 数据池卡片网格 -->
    <section v-if="pools.length > 0" class="w-full grid grid-cols-1 md:grid-cols-2 xl:grid-cols-4 gap-3.5">
      <div v-for="p in pools" :key="p.id" class="deck-panel p-4 flex flex-col gap-2">
        <div class="flex items-start justify-between gap-2">
          <div class="min-w-0">
            <div class="flex items-center gap-1.5">
              <span class="font-semibold text-sm truncate">{{ p.name }}</span>
              <StatusBadge v-if="p.is_default" value="enabled" label="默认池" />
            </div>
            <div class="text-xs font-mono-num" style="color: var(--text-muted)">{{ p.slug }}</div>
          </div>
          <StatusBadge :value="p.visibility" />
        </div>
        <p v-if="p.note" class="text-xs truncate" style="color: var(--text-muted)">{{ p.note }}</p>
        <div class="flex items-center justify-between text-xs pt-2 border-t" style="border-color: var(--border-line)">
          <span class="font-mono-num" style="color: var(--text-secondary)">
            在线 <b>{{ p.online_nodes }}</b> / {{ p.total_nodes }} 节点
          </span>
          <span class="font-mono-num" style="color: var(--text-muted)">
            已绑 {{ p.bound_apps }} 应用
          </span>
        </div>
        <div v-if="isSuperAdmin" class="flex justify-end gap-1.5 pt-1">
          <button type="button" class="deck-btn deck-btn-sm" @click="openPoolModal(p)">编辑池</button>
          <button
            type="button"
            class="deck-btn deck-btn-sm deck-btn-danger !px-2"
            title="删除空数据池"
            @click="deletePoolTarget = p"
          >
            <Trash2 class="w-3.5 h-3.5" />
          </button>
        </div>
      </div>
    </section>

    <EmptyState
      v-else-if="!loading"
      :title="`暂未配置 ${engineLabel} 数据池`"
      :description="`未配置独立数据池时，应用将自动兼容使用平台默认 ${engineLabel}；点击右上角「新建${engineLabel}池」即可开始与 Hub 主系统隔离。`"
    >
      <button v-if="isSuperAdmin" type="button" class="deck-btn deck-btn-primary" @click="openPoolModal()">
        <Plus class="w-3.5 h-3.5" />
        立即新建{{ engineLabel }}数据池
      </button>
    </EmptyState>

    <!-- 已纳管数据节点表格 -->
    <div class="deck-panel overflow-hidden">
      <div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border-line)">
        <h2 class="text-sm font-semibold">已纳管 {{ engineLabel }} 数据节点</h2>
        <span class="text-xs" style="color: var(--text-muted)">共 {{ nodes.length }} 台数据节点</span>
      </div>
      <EmptyState
        v-if="!loading && nodes.length === 0"
        :title="`暂未纳管任何 ${engineLabel} 数据节点`"
        :description="pools.length > 0 ? '可点击「生成容器编排并接入」快速创建独立数据容器，或直接填入已有集群连接串接入' : '请先创建一个数据池，再向池内添加数据节点'"
      />
      <div v-else class="deck-table-wrap">
        <table class="deck-table">
          <thead>
            <tr>
              <th>节点名称</th>
              <th>所属数据池</th>
              <th>部署形态</th>
              <th>连接地址（脱敏）</th>
              <th>绑定应用</th>
              <th>状态</th>
              <th>最近检测</th>
              <th v-if="isSuperAdmin">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="n in nodes" :key="n.id">
              <td class="font-medium">{{ n.name }}</td>
              <td class="font-mono-num text-xs">{{ n.pool_slug }}</td>
              <td class="text-xs">
                <span>{{ modeLabel(n.mode) }}</span>
                <span v-if="n.has_read_replica" class="ml-1 text-[11px]" style="color: var(--ok)">(含从库)</span>
                <span v-if="n.master_name" class="ml-1 text-[11px] font-mono-num" style="color: var(--text-muted)">
                  ({{ n.master_name }})
                </span>
              </td>
              <td class="font-mono-num text-xs" style="color: var(--text-secondary)">
                <div>{{ n.endpoint_preview }}</div>
                <div
                  v-if="n.has_read_replica"
                  class="text-[11px] mt-0.5 flex items-center gap-1.5 flex-wrap"
                  style="color: var(--ok)"
                >
                  <span>只读从库：{{ n.read_endpoint_preview || '已配置' }}</span>
                  <button
                    v-if="isSuperAdmin"
                    type="button"
                    class="inline-flex items-center gap-0.5 px-1.5 py-0.5 rounded border text-[10px] cursor-pointer hover:opacity-80"
                    style="border-color: var(--danger); color: var(--danger); background: transparent"
                    title="仅移除只读从库配置，保留主库不变"
                    @click="removeReplicaTarget = n"
                  >
                    <X class="w-3 h-3" />
                    <span>移除从库</span>
                  </button>
                </div>
                <div v-if="n.last_error" class="text-[11px] truncate max-w-xs" style="color: var(--danger)">
                  {{ n.last_error }}
                </div>
              </td>
              <td class="font-mono-num text-xs">{{ n.bound_apps }}</td>
              <td><StatusBadge :value="n.status" /></td>
              <td class="font-mono-num text-xs" style="color: var(--text-muted)">
                {{ n.last_check_at ? n.last_check_at.slice(0, 19).replace('T', ' ') : '-' }}
              </td>
              <td v-if="isSuperAdmin">
                <div class="inline-flex items-center gap-1.5">
                  <button
                    v-if="engineType === 'pg' || n.mode === 'sentinel' || n.mode === 'cluster'"
                    type="button"
                    class="deck-btn deck-btn-sm !px-2"
                    :title="engineType === 'pg' ? '复用此主库凭据快速添加只读从库' : '复用此集群密码快速扩容新成员节点'"
                    @click="openMemberModal(n.id)"
                  >
                    <GitBranchPlus class="w-3.5 h-3.5" />
                    <span>{{ engineType === 'pg' ? '加从库' : '加成员' }}</span>
                  </button>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm !px-2"
                    title="实时探测连通性"
                    :disabled="probingNodeId === n.id"
                    @click="handleProbeExistingNode(n)"
                  >
                    <Activity class="w-3.5 h-3.5" :class="{ 'animate-pulse': probingNodeId === n.id }" />
                    <span>探测</span>
                  </button>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm !px-2"
                    title="编辑数据节点"
                    @click="openEditNodeModal(n)"
                  >
                    <Pencil class="w-3.5 h-3.5" />
                  </button>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                    title="移除数据节点"
                    @click="deleteNodeTarget = n"
                  >
                    <Trash2 class="w-3.5 h-3.5" />
                  </button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- 新建/编辑数据池弹框 -->
    <BaseModal
      :open="poolOpen"
      :title="editingPoolSlug ? `编辑 ${engineLabel} 数据池` : `新建 ${engineLabel} 数据池`"
      width="sm"
      @close="poolOpen = false"
    >
      <div class="flex flex-col gap-3.5">
        <FormField label="数据池标识 (slug)" required hint="小写字母/数字/短横线，创建后不可修改">
          <input
            v-model="poolForm.slug"
            class="deck-input font-mono-num"
            :disabled="!!editingPoolSlug"
            :placeholder="engineType === 'pg' ? 'lan-pg' : 'lan-redis'"
          />
        </FormField>
        <FormField label="显示名称" required>
          <input
            v-model="poolForm.name"
            class="deck-input"
            :placeholder="engineType === 'pg' ? '内网业务 PG 池' : '内网用户 KV 缓存池'"
          />
        </FormField>
        <FormField label="空间可见策略" required>
          <select v-model="poolForm.visibility" class="deck-select">
            <option value="public">全部空间可见 (public)</option>
            <option value="whitelist">白名单空间 (whitelist)</option>
            <option value="admin_only">仅平台超管可见 (admin_only)</option>
          </select>
        </FormField>
        <FormField label="备注说明">
          <input v-model="poolForm.note" class="deck-input" placeholder="如：部署在 243 高速 SSD 或飞牛安全盘" />
        </FormField>
        <label class="flex items-center gap-2 text-xs cursor-pointer">
          <input v-model="poolForm.is_default" type="checkbox" />
          <span>设为平台默认 {{ engineLabel }} 数据池（未显式指定数据池时自动选用）</span>
        </label>
      </div>
      <template #footer>
        <button type="button" class="deck-btn" @click="poolOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="savingPool" @click="savePool">
          {{ savingPool ? '保存中...' : '保存数据池' }}
        </button>
      </template>
    </BaseModal>

    <!-- 纳管/编辑数据节点弹框（内置一键 Compose 编排生成器） -->
    <BaseModal
      :open="nodeOpen"
      :title="editingNode ? `编辑 ${engineLabel} 数据节点：${editingNode.name}` : `纳管 ${engineLabel} 数据节点`"
      subtitle="连接串与密码使用 AES-256-GCM 加密存库且永不明文回显；支持先生成容器编排手动部署后再测试入池"
      width="lg"
      @close="nodeOpen = false"
    >
      <div class="flex flex-col gap-3.5">
        <div class="grid grid-cols-1 sm:grid-cols-3 gap-3">
          <FormField label="归属数据池" required>
            <select v-model="nodeForm.pool_slug" class="deck-select">
              <option v-for="p in pools" :key="p.id" :value="p.slug">{{ p.name }} ({{ p.slug }})</option>
            </select>
          </FormField>
          <FormField label="节点名称" required>
            <input v-model="nodeForm.name" class="deck-input" :placeholder="engineType === 'pg' ? 'fndeck-fndeck_apps' : 'redis-kv-01'" />
          </FormField>
          <FormField label="部署形态">
            <select v-model="nodeForm.mode" class="deck-select">
              <option v-for="opt in modeOptions" :key="opt.value" :value="opt.value">{{ opt.label }}</option>
            </select>
          </FormField>
        </div>

        <!-- 一键生成容器编排助手（仅新增时展示，方便用户先手动起容器） -->
        <div
          v-if="!editingNode"
          class="rounded-md border p-3 flex flex-col gap-3"
          style="border-color: var(--border-line); background: var(--bg-subtle)"
        >
          <div class="flex items-center justify-between gap-2">
            <span class="text-xs font-semibold flex items-center gap-1.5">
              <FileCode2 class="w-4 h-4" style="color: var(--accent)" />
              一键生成 {{ engineLabel }} 容器编排（docker-compose.yml）
            </span>
            <button
              type="button"
              class="deck-btn deck-btn-sm"
              @click="
                composeHelperOpen = !composeHelperOpen;
                if (composeHelperOpen && !generatedCompose) regenerateCompose();
              "
            >
              {{ composeHelperOpen ? '收起编排助手' : '展开生成编排' }}
            </button>
          </div>

          <template v-if="composeHelperOpen">
            <div class="grid grid-cols-1 sm:grid-cols-4 gap-2.5">
              <FormField label="目标服务器 IP">
                <input v-model="composeForm.host" class="deck-input font-mono-num" placeholder="192.168.50.243" />
              </FormField>
              <FormField :label="engineType === 'redis' && nodeForm.mode === 'sentinel' ? 'Redis 主库端口' : '映射端口'">
                <input v-model.number="composeForm.port" type="number" class="deck-input font-mono-num" />
              </FormField>
              <FormField v-if="engineType === 'pg'" label="数据库名">
                <input v-model="composeForm.dbName" class="deck-input font-mono-num" />
              </FormField>
              <FormField v-else-if="nodeForm.mode === 'sentinel'" label="哨兵映射端口">
                <input v-model.number="composeForm.sentinelPort" type="number" class="deck-input font-mono-num" />
              </FormField>
              <FormField v-else label="内存上限 (MB)">
                <input v-model.number="composeForm.maxMemoryMb" type="number" class="deck-input font-mono-num" />
              </FormField>
              <div class="flex items-end gap-1.5">
                <button type="button" class="deck-btn deck-btn-sm w-full" @click="regenerateCompose(true)">
                  <RefreshCw class="w-3.5 h-3.5" />
                  重置密码
                </button>
              </div>
            </div>
            <CopyBlock
              v-if="generatedCompose"
              :label="generatedCompose.label"
              :content="generatedCompose.composeYaml"
            />
            <p class="text-[11px]" style="color: var(--text-muted)">
              提示：{{ generatedCompose?.hint || '复制上方编排粘贴到目标服务器部署启动后，下方连接串已自动填好，直接点击「测试连通性」验证通过即可保存入池。' }}
            </p>
          </template>
        </div>

        <FormField
          :label="engineType === 'pg' ? '主库连接串 (DSN)' : 'Redis 连接串（Cluster 模式用逗号分隔多节点）'"
          :required="!editingNode"
          :hint="
            editingNode
              ? '留空表示保持已加密保存的原连接串不变'
              : engineType === 'pg'
                ? '示例：postgres://user:pass@192.168.50.243:5435/fndeck_apps?sslmode=disable'
                : '示例：redis://:pass@192.168.50.243:6380/0 或 redis://:pass@n1:6379,redis://:pass@n2:6379'
          "
        >
          <div class="flex items-center gap-1.5">
            <input
              v-model="nodeForm.dsn"
              type="text"
              autocomplete="off"
              spellcheck="false"
              data-bwignore="true"
              data-1p-ignore="true"
              data-lpignore="true"
              class="deck-input font-mono-num flex-1 min-w-0"
              :class="{ 'dsn-masked': !showDsn }"
              :placeholder="editingNode ? '已加密保存（留空不修改）' : ''"
            />
            <button
              v-if="nodeForm.dsn"
              type="button"
              class="deck-btn deck-btn-sm !px-2.5 shrink-0"
              :title="copiedDsn ? '已复制' : '复制连接串'"
              @click="copyDsnValue"
            >
              <Check v-if="copiedDsn" class="w-3.5 h-3.5" style="color: var(--ok)" />
              <Copy v-else class="w-3.5 h-3.5" />
            </button>
            <button
              type="button"
              class="deck-btn deck-btn-sm !px-2.5 shrink-0"
              :title="showDsn ? '隐藏连接串' : '显示连接串'"
              @click="showDsn = !showDsn"
            >
              <EyeOff v-if="showDsn" class="w-3.5 h-3.5" />
              <Eye v-else class="w-3.5 h-3.5" />
            </button>
          </div>
        </FormField>

        <FormField
          v-if="engineType === 'pg'"
          label="可选：只读副本连接串（读写分离）"
          :hint="editingNode?.has_read_replica ? '已配置只读从库，留空保持不变' : '配置后应用的纯 SELECT SQL 查询将自动分流至只读从库'"
        >
          <div class="flex items-center gap-1.5">
            <input
              v-model="nodeForm.read_dsn"
              type="text"
              autocomplete="off"
              spellcheck="false"
              data-bwignore="true"
              data-1p-ignore="true"
              data-lpignore="true"
              class="deck-input font-mono-num flex-1 min-w-0"
              :class="{ 'dsn-masked': !showReadDsn }"
              placeholder="可选：postgres://user:pass@replica-host:5432/fndeck_apps?sslmode=disable"
            />
            <button
              type="button"
              class="deck-btn deck-btn-sm !px-2.5 shrink-0"
              :title="showReadDsn ? '隐藏只读连接串' : '显示只读连接串'"
              @click="showReadDsn = !showReadDsn"
            >
              <EyeOff v-if="showReadDsn" class="w-3.5 h-3.5" />
              <Eye v-else class="w-3.5 h-3.5" />
            </button>
          </div>
        </FormField>

        <label v-if="engineType === 'pg' && editingNode?.has_read_replica" class="flex items-center gap-2 text-xs cursor-pointer">
          <input v-model="nodeForm.clear_read_dsn" type="checkbox" />
          <span>清除已配置的只读副本连接串</span>
        </label>

        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <FormField v-if="engineType === 'redis' && nodeForm.mode === 'sentinel'" label="哨兵 Master 名称">
            <input v-model="nodeForm.master_name" class="deck-input font-mono-num" placeholder="如 mymaster" />
          </FormField>
          <FormField v-if="editingNode" label="节点调度状态">
            <select v-model="nodeForm.status" class="deck-select">
              <option value="online">在线可分配 (online)</option>
              <option value="draining">维护只读不再分配新应用 (draining)</option>
              <option value="offline">离线停用 (offline)</option>
            </select>
          </FormField>
        </div>
      </div>

      <template #footer>
        <button
          type="button"
          class="deck-btn mr-auto"
          :disabled="testingNode"
          @click="handleTestFormConnection"
        >
          <Activity class="w-3.5 h-3.5" :class="{ 'animate-pulse': testingNode }" />
          {{ testingNode ? '探测中...' : '测试连通性' }}
        </button>
        <button type="button" class="deck-btn" @click="nodeOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="savingNode" @click="saveNode">
          {{ savingNode ? '保存中...' : '保存节点' }}
        </button>
      </template>
    </BaseModal>

    <ConfirmModal
      :open="!!deletePoolTarget"
      title="确认删除数据池"
      :message="`确定删除数据池 ${deletePoolTarget?.name || ''}（${deletePoolTarget?.slug || ''}）吗？池下存在数据节点时将拒绝删除。`"
      confirm-text="确认删除"
      :loading="deletingPool"
      @close="deletePoolTarget = null"
      @confirm="confirmDeletePool"
    />

    <ConfirmModal
      :open="!!deleteNodeTarget"
      title="确认移除数据节点"
      :message="`确定移除数据节点 ${deleteNodeTarget?.name || ''} 吗？若仍有应用绑定此节点将拒绝移除。`"
      confirm-text="确认移除"
      :loading="deletingNode"
      @close="deleteNodeTarget = null"
      @confirm="confirmDeleteNode"
    />

    <ConfirmModal
      :open="!!removeReplicaTarget"
      title="确认移除只读从库"
      :message="`确定从 ${removeReplicaTarget?.name || ''} 解除只读从库（${removeReplicaTarget?.read_endpoint_preview || ''}）吗？主库与已绑定应用数据不受影响，将自动切回单机模式。`"
      confirm-text="确认移除从库"
      :loading="removingReplica"
      @close="removeReplicaTarget = null"
      @confirm="confirmRemoveReplica"
    />

    <DataNodeMemberModal
      :open="memberModalOpen"
      :engine-type="engineType"
      :candidates="expandableNodes"
      :initial-node-id="memberTargetNodeId"
      @close="memberModalOpen = false"
      @joined="emit('refresh')"
    />
  </div>
</template>

<style scoped>
/* 使用 CSS 遮罩替代 type="password"，避免浏览器与密码管理器误弹窗遮挡连接串输入框 */
.dsn-masked {
  -webkit-text-security: disc;
}
</style>
