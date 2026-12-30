<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue';
import {
  Activity,
  Check,
  Copy,
  Cpu,
  Eye,
  EyeOff,
  FileCode2,
  Plus,
  RefreshCw,
  Rocket,
  Trash2,
} from 'lucide-vue-next';
import type { DataNodeItem, DataPoolItem, NodeItem } from '@/types/api';
import {
  createDataNodeApi,
  deleteDataNodeApi,
  deleteDataPoolApi,
  provisionDataNodeApi,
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
import { buildNodeHostIPOptions } from '@/utils/nodeIps';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import ConfirmModal from '@/components/ui/ConfirmModal.vue';
import FormField from '@/components/ui/FormField.vue';
import CopyBlock from '@/components/ui/CopyBlock.vue';
import DataNodeMemberModal from './DataNodeMemberModal.vue';
import DataNodeTreeTable from './DataNodeTreeTable.vue';
import ManagedNodeConfigModal from './ManagedNodeConfigModal.vue';

const props = defineProps<{
  engineType: 'pg' | 'redis';
  pools: DataPoolItem[];
  nodes: DataNodeItem[];
  computeNodes?: NodeItem[];
  loading: boolean;
  isSuperAdmin: boolean;
}>();

const emit = defineEmits<{
  refresh: [];
}>();

const toast = useToast();

const engineLabel = computed(() => (props.engineType === 'pg' ? 'PostgreSQL' : 'Redis'));
const onlineDockerNodes = computed<NodeItem[]>(() =>
  (props.computeNodes || []).filter((n) => n.driver_type === 'docker' && n.status === 'online'),
);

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
// 新增方式：auto（算力节点自动部署托管） | manual（手动 Compose 编排或外置连接串）
const createWay = ref<'auto' | 'manual'>('auto');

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

// 算力节点自动部署参数表单
const autoForm = reactive({
  agent_node_uid: '',
  host: '',
  port: 5435,
  sentinel_port: 26380,
  image: '',
  db_name: 'fndeck_apps',
  max_connections: 200,
  shared_buffers: '128MB',
  max_memory_mb: 512,
  max_memory_policy: 'allkeys-lru',
  append_only: true,
});

// Compose 编排生成助手（位于手动模式弹框内，一键生成 docker-compose.yml 并回填 DSN）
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

// 向已有集群 / 主库扩容添加成员弹框
const memberModalOpen = ref(false);
const memberTargetNodeId = ref<number | null>(null);

// 托管节点在线修改参数/切换模式弹框
const managedConfigNode = ref<DataNodeItem | null>(null);
const managedConfigTargetAddr = ref('');

function openMemberModal(nodeId: number) {
  memberTargetNodeId.value = nodeId;
  memberModalOpen.value = true;
}

function openManagedConfigModal(node: DataNodeItem, targetAddr?: string) {
  managedConfigNode.value = node;
  managedConfigTargetAddr.value = targetAddr || '';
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

function nextDefaultNodeName(dbName = 'fndeck_apps') {
  if (props.engineType === 'pg') {
    return formatPgAutoNodeName(dbName);
  }
  const nextNum = props.nodes.length + 1;
  return `redis-kv-${String(nextNum).padStart(2, '0')}`;
}

const lastAutoPgName = ref('');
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
const deleteKeepContainer = ref(false);
const deletingNode = ref(false);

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

function openCreateNodeModal(mode: 'auto' | 'compose' | 'dsn') {
  editingNode.value = null;
  nodeForm.pool_slug = props.pools[0]?.slug || '';

  const defaultHost = onlineDockerNodes.value[0]?.client_ip || location.hostname || '192.168.50.243';
  const defaultPort = props.engineType === 'pg' ? 5435 : 6380;

  autoForm.agent_node_uid = onlineDockerNodes.value[0]?.node_uid || '';
  // 留空由 Hub 自动从所选算力节点上报的多 IP 池优选互通地址
  autoForm.host = '';
  autoForm.port = defaultPort;
  autoForm.sentinel_port = 26380;
  autoForm.image = props.engineType === 'pg' ? 'postgres:19-alpine' : 'redis:8-alpine';
  autoForm.db_name = 'fndeck_apps';
  autoForm.max_connections = 200;
  autoForm.shared_buffers = '128MB';
  autoForm.max_memory_mb = 512;
  autoForm.max_memory_policy = 'allkeys-lru';
  autoForm.append_only = true;

  composeForm.host = defaultHost;
  composeForm.port = defaultPort;
  composeForm.sentinelPort = 26380;
  composeForm.dbName = 'fndeck_apps';
  composeForm.maxMemoryMb = 512;
  composeForm.password = generateSafePassword(22);

  nodeForm.name = nextDefaultNodeName('fndeck_apps');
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

  if (mode === 'auto' && onlineDockerNodes.value.length > 0) {
    createWay.value = 'auto';
    composeHelperOpen.value = false;
  } else if (mode === 'dsn') {
    createWay.value = 'manual';
    composeHelperOpen.value = false;
  } else {
    createWay.value = 'manual';
    composeHelperOpen.value = true;
    regenerateCompose();
  }
  nodeOpen.value = true;
}

function openEditNodeModal(n: DataNodeItem) {
  editingNode.value = n;
  createWay.value = 'manual';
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

function openDeleteNodeModal(n: DataNodeItem) {
  deleteNodeTarget.value = n;
  deleteKeepContainer.value = false;
}

// 汇总数据池下已纳管节点的部署来源，用于池卡片清晰区分「Agent 自动部署 / 手动部署 / 混合部署」
function poolDeployMode(poolSlug: string): '' | 'agent_managed' | 'manual_deploy' | 'mixed_deploy' {
  const list = props.nodes.filter((n) => n.pool_slug === poolSlug);
  if (list.length === 0) return '';
  let autoCnt = 0;
  let manualCnt = 0;
  for (const item of list) {
    if (item.managed) autoCnt++;
    else manualCnt++;
  }
  if (autoCnt > 0 && manualCnt > 0) return 'mixed_deploy';
  return autoCnt > 0 ? 'agent_managed' : 'manual_deploy';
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

// 切换算力节点时清理残留手动覆盖 IP，保持默认自动优选
const selectedAutoAgentNode = computed(
  () => onlineDockerNodes.value.find((n) => n.node_uid === autoForm.agent_node_uid) || null,
);
const autoHostIPOptions = computed(() => buildNodeHostIPOptions(selectedAutoAgentNode.value));

watch(
  () => autoForm.agent_node_uid,
  () => {
    if (!nodeOpen.value || editingNode.value) return;
    autoForm.host = '';
  },
);

// PG 修改数据库名时同步节点名（若未手动修改）
watch(
  () => (createWay.value === 'auto' ? autoForm.db_name : composeForm.dbName),
  (nextDb) => {
    if (props.engineType !== 'pg' || !nodeOpen.value || editingNode.value) return;
    const autoName = formatPgAutoNodeName(nextDb);
    if (!nodeForm.name.trim() || nodeForm.name === lastAutoPgName.value) {
      nodeForm.name = autoName;
      lastAutoPgName.value = autoName;
    }
  },
);

watch(
  () => [
    createWay.value,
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
    if (nodeOpen.value && !editingNode.value && createWay.value === 'manual' && composeHelperOpen.value) {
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
    } else if (createWay.value === 'auto') {
      const res = await provisionDataNodeApi({
        pool_slug: nodeForm.pool_slug,
        name: nodeForm.name.trim(),
        mode: nodeForm.mode,
        agent_node_uid: autoForm.agent_node_uid,
        host: autoForm.host.trim() || undefined,
        port: Number(autoForm.port),
        sentinel_port:
          props.engineType === 'redis' && nodeForm.mode === 'sentinel'
            ? Number(autoForm.sentinel_port) || 26380
            : undefined,
        master_name:
          props.engineType === 'redis' && nodeForm.mode === 'sentinel'
            ? nodeForm.master_name.trim() || 'mymaster'
            : undefined,
        image: autoForm.image.trim() || undefined,
        db_name: props.engineType === 'pg' ? autoForm.db_name.trim() || 'fndeck_apps' : undefined,
        max_connections: props.engineType === 'pg' ? Number(autoForm.max_connections) || 200 : undefined,
        shared_buffers: props.engineType === 'pg' ? autoForm.shared_buffers.trim() || '128MB' : undefined,
        max_memory_mb: props.engineType === 'redis' ? Number(autoForm.max_memory_mb) || 512 : undefined,
        max_memory_policy: props.engineType === 'redis' ? autoForm.max_memory_policy : undefined,
        append_only: props.engineType === 'redis' ? autoForm.append_only : undefined,
      });
      toast.success(res.message || '已提交后台部署任务，可在列表查看实时进度与日志');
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
    await deleteDataNodeApi(
      deleteNodeTarget.value.id,
      deleteNodeTarget.value.managed ? { keep_container: deleteKeepContainer.value } : undefined,
    );
    toast.success(
      deleteNodeTarget.value.managed && !deleteKeepContainer.value
        ? `已移除数据节点 ${deleteNodeTarget.value.name}，并同步清理宿主机托管容器与数据卷`
        : `已移除数据节点 ${deleteNodeTarget.value.name}`,
    );
    deleteNodeTarget.value = null;
    emit('refresh');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '移除数据节点失败');
  } finally {
    deletingNode.value = false;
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
              ? '专门承载用户应用的独立 PostgreSQL Schema，与 Hub 主库物理隔离；支持在算力节点一键自动托管部署（支持在线改参数与切模式）或手动/外部接入。'
              : '专门承载用户应用的 KV 缓存，与 Hub 系统 Redis 物理隔离；支持在算力节点一键自动托管部署（支持在线改参数与单机/哨兵/集群互切）或手动/外部接入。'
          }}
        </p>
      </div>
      <div v-if="isSuperAdmin" class="flex items-center gap-2 flex-wrap">
        <button type="button" class="deck-btn" @click="openPoolModal()">
          <Plus class="w-3.5 h-3.5" />
          新建{{ engineLabel }}池
        </button>
        <button
          type="button"
          class="deck-btn deck-btn-primary"
          :disabled="pools.length === 0"
          title="优先通过在线算力节点自动部署托管容器，也支持切换为手动 Compose 编排"
          @click="openCreateNodeModal('auto')"
        >
          <Rocket class="w-3.5 h-3.5" />
          新建节点 / 集群
        </button>
        <button
          type="button"
          class="deck-btn"
          :disabled="pools.length === 0"
          title="直接粘贴外部已有数据库或云数据库集群的连接串接入"
          @click="openCreateNodeModal('dsn')"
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
            <div class="flex items-center gap-1.5 flex-wrap">
              <span class="font-semibold text-sm truncate">{{ p.name }}</span>
              <StatusBadge v-if="p.is_default" value="enabled" label="默认池" />
              <StatusBadge v-if="poolDeployMode(p.slug)" :value="poolDeployMode(p.slug)" />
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

    <!-- 已纳管集群与成员树形表格 -->
    <DataNodeTreeTable
      :engine-type="engineType"
      :engine-label="engineLabel"
      :nodes="nodes"
      :has-pools="pools.length > 0"
      :loading="loading"
      :is-super-admin="isSuperAdmin"
      :probing-node-id="probingNodeId"
      @probe="handleProbeExistingNode"
      @edit="openEditNodeModal"
      @config="openManagedConfigModal"
      @delete="openDeleteNodeModal"
      @expand="openMemberModal"
      @refresh="emit('refresh')"
    />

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

    <!-- 新建/编辑数据节点弹框（支持算力节点自动部署与手动编排/外置接入双模式） -->
    <BaseModal
      :open="nodeOpen"
      :title="editingNode ? `编辑 ${engineLabel} 数据节点：${editingNode.name}` : `新增 ${engineLabel} 数据节点 / 集群`"
      :subtitle="
        editingNode
          ? editingNode.managed
            ? '修改基础元数据或状态；如需修改端口/内存/连接数/切换单机与集群模式，请使用列表中的「改参数/模式」'
            : '手动/外部接入节点的底层参数需前往宿主机或外部控制台修改，此处仅维护名称、状态与连接串'
          : '算力节点自动部署支持后续在线修改参数与切换模式；外部云数据库或已有实例请选择手动接入'
      "
      width="lg"
      @close="nodeOpen = false"
    >
      <div class="flex flex-col gap-3.5">
        <!-- 新增方式切换 Tab -->
        <div
          v-if="!editingNode"
          class="grid grid-cols-2 gap-2 p-1 rounded-lg border"
          style="border-color: var(--border-line); background: var(--bg-subtle)"
        >
          <button
            type="button"
            class="flex items-center justify-center gap-1.5 py-2 px-3 rounded-md text-xs font-medium cursor-pointer transition-colors"
            :style="
              createWay === 'auto'
                ? { background: 'var(--bg-surface)', color: 'var(--accent)', boxShadow: '0 1px 2px rgba(0,0,0,0.06)' }
                : { color: 'var(--text-secondary)' }
            "
            @click="createWay = 'auto'"
          >
            <Cpu class="w-3.5 h-3.5" />
            <span>算力节点自动部署（托管，可在线改参数/模式）</span>
          </button>
          <button
            type="button"
            class="flex items-center justify-center gap-1.5 py-2 px-3 rounded-md text-xs font-medium cursor-pointer transition-colors"
            :style="
              createWay === 'manual'
                ? { background: 'var(--bg-surface)', color: 'var(--accent)', boxShadow: '0 1px 2px rgba(0,0,0,0.06)' }
                : { color: 'var(--text-secondary)' }
            "
            @click="
              createWay = 'manual';
              if (composeHelperOpen && !generatedCompose) regenerateCompose();
            "
          >
            <FileCode2 class="w-3.5 h-3.5" />
            <span>手动部署 / 外部数据库接入</span>
          </button>
        </div>

        <!-- 通用基础信息 -->
        <div class="grid grid-cols-1 sm:grid-cols-3 gap-3">
          <FormField label="归属数据池" required>
            <select v-model="nodeForm.pool_slug" class="deck-select">
              <option v-for="p in pools" :key="p.id" :value="p.slug">{{ p.name }} ({{ p.slug }})</option>
            </select>
          </FormField>
          <FormField label="节点名称" required>
            <input
              v-model="nodeForm.name"
              class="deck-input"
              :placeholder="engineType === 'pg' ? 'fndeck-fndeck_apps' : 'redis-kv-01'"
            />
          </FormField>
          <FormField label="部署形态">
            <select v-model="nodeForm.mode" class="deck-select">
              <option v-for="opt in modeOptions" :key="opt.value" :value="opt.value">{{ opt.label }}</option>
            </select>
          </FormField>
        </div>

        <!-- 方式 A：算力节点自动部署表单 -->
        <template v-if="!editingNode && createWay === 'auto'">
          <div
            v-if="onlineDockerNodes.length === 0"
            class="rounded-md border px-3 py-3 text-xs"
            style="border-color: var(--border-line); background: var(--bg-subtle); color: var(--text-muted)"
          >
            当前暂无在线的 Docker 算力节点，请先在「算力节点」页接入并上线 Docker 节点，或切换到右侧「手动部署 / 外部数据库接入」。
          </div>
          <template v-else>
            <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <FormField
                label="目标 Docker 算力节点"
                required
                help="仅需选择承载容器的算力节点，Hub 会自动从该节点上报的多 IP 池中优选全网互通地址，无需手填 IP。"
              >
                <select v-model="autoForm.agent_node_uid" class="deck-select">
                  <option v-for="cn in onlineDockerNodes" :key="cn.node_uid" :value="cn.node_uid">
                    {{ cn.name }}（{{ cn.pool_slug }}）
                  </option>
                </select>
              </FormField>
              <FormField :label="engineType === 'pg' ? '映射端口' : 'Redis 数据端口'" required>
                <input v-model.number="autoForm.port" type="number" min="1" max="65535" class="deck-input font-mono-num" />
              </FormField>
            </div>

            <!-- PG 自动部署专项参数 -->
            <div v-if="engineType === 'pg'" class="grid grid-cols-1 sm:grid-cols-3 gap-3">
              <FormField label="数据库名">
                <input v-model="autoForm.db_name" class="deck-input font-mono-num" placeholder="fndeck_apps" />
              </FormField>
              <FormField label="最大连接数">
                <input v-model.number="autoForm.max_connections" type="number" min="20" class="deck-input font-mono-num" />
              </FormField>
              <FormField label="shared_buffers">
                <input v-model="autoForm.shared_buffers" class="deck-input font-mono-num" placeholder="128MB" />
              </FormField>
            </div>

            <!-- Redis 自动部署专项参数 -->
            <template v-else>
              <div class="grid grid-cols-1 sm:grid-cols-3 gap-3">
                <FormField label="内存上限 (MB)">
                  <input v-model.number="autoForm.max_memory_mb" type="number" min="64" class="deck-input font-mono-num" />
                </FormField>
                <FormField label="内存淘汰策略">
                  <select v-model="autoForm.max_memory_policy" class="deck-select">
                    <option value="allkeys-lru">allkeys-lru（推荐）</option>
                    <option value="volatile-lru">volatile-lru</option>
                    <option value="allkeys-lfu">allkeys-lfu</option>
                    <option value="noeviction">noeviction</option>
                  </select>
                </FormField>
                <FormField label="AOF 持久化">
                  <label class="flex items-center gap-2 text-xs h-9 cursor-pointer">
                    <input v-model="autoForm.append_only" type="checkbox" />
                    <span>{{ autoForm.append_only ? '已开启 AOF' : '关闭 AOF' }}</span>
                  </label>
                </FormField>
              </div>
              <div v-if="nodeForm.mode === 'sentinel'" class="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <FormField label="哨兵映射端口" help="将自动伴随拉起哨兵监控容器">
                  <input v-model.number="autoForm.sentinel_port" type="number" class="deck-input font-mono-num" />
                </FormField>
                <FormField label="哨兵 Master 名称">
                  <input v-model="nodeForm.master_name" class="deck-input font-mono-num" placeholder="mymaster" />
                </FormField>
              </div>
            </template>

            <details class="rounded-md border px-3 py-2" style="border-color: var(--border-line)">
              <summary class="text-xs font-medium cursor-pointer select-none" style="color: var(--text-secondary)">
                高级覆盖选项（可选，默认自动优选节点上报 IP 与官方镜像）
              </summary>
              <div class="grid grid-cols-1 sm:grid-cols-2 gap-3 mt-3">
                <FormField
                  label="手动指定接入 IP（可选）"
                  help="留空时由 Hub 自动从所选算力节点上报的多 IP 池中优选全网互通地址；仅跨特殊网段时需要覆盖。"
                >
                  <input v-model="autoForm.host" class="deck-input font-mono-num" placeholder="留空自动优选" />
                  <div v-if="autoHostIPOptions.length > 0" class="flex flex-wrap gap-1.5 mt-1.5">
                    <button
                      v-for="opt in autoHostIPOptions"
                      :key="opt.ip"
                      type="button"
                      class="px-2 py-0.5 rounded text-[11px] font-mono-num border cursor-pointer transition-colors"
                      :style="
                        autoForm.host.trim() === opt.ip
                          ? 'border-color: var(--accent); color: var(--accent); background: color-mix(in srgb, var(--accent) 10%, transparent)'
                          : 'border-color: var(--border-line); color: var(--text-muted); background: var(--bg-subtle)'
                      "
                      @click="autoForm.host = autoForm.host.trim() === opt.ip ? '' : opt.ip"
                    >
                      {{ opt.ip }} ({{ opt.tag }})
                    </button>
                  </div>
                </FormField>
                <FormField label="自定义容器镜像（可选）">
                  <input
                    v-model="autoForm.image"
                    class="deck-input font-mono-num"
                    :placeholder="engineType === 'pg' ? 'postgres:19-alpine' : 'redis:8-alpine'"
                  />
                </FormField>
              </div>
            </details>

            <p class="text-[11px] leading-relaxed" style="color: var(--text-muted)">
              系统将自动生成 22 位随机强密码并通过加密隧道下发给算力节点拉起容器、挂载独立数据卷、等待探测就绪后自动加密入池；后续可在列表或详情页一键修改运行参数及在线切换单机/集群模式。
            </p>
          </template>
        </template>

        <!-- 方式 B：手动 Compose 编排或外置连接串接入（及编辑模式） -->
        <template v-else>
          <!-- 一键生成容器编排助手（仅新增时展示） -->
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
        </template>
      </div>

      <template #footer>
        <button
          v-if="editingNode || createWay === 'manual'"
          type="button"
          class="deck-btn mr-auto"
          :disabled="testingNode"
          @click="handleTestFormConnection"
        >
          <Activity class="w-3.5 h-3.5" :class="{ 'animate-pulse': testingNode }" />
          {{ testingNode ? '探测中...' : '测试连通性' }}
        </button>
        <button type="button" class="deck-btn" :disabled="savingNode" @click="nodeOpen = false">取消</button>
        <button
          type="button"
          class="deck-btn deck-btn-primary"
          :disabled="savingNode || (!editingNode && createWay === 'auto' && onlineDockerNodes.length === 0)"
          @click="saveNode"
        >
          <Rocket v-if="!editingNode && createWay === 'auto'" class="w-3.5 h-3.5" />
          {{
            savingNode
              ? !editingNode && createWay === 'auto'
                ? '正在提交部署任务...'
                : '保存中...'
              : !editingNode && createWay === 'auto'
                ? '一键自动部署并入池'
                : '保存节点'
          }}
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
      :message="
        deleteNodeTarget?.managed
          ? `确定移除算力托管节点 ${deleteNodeTarget.name} 吗？删除后将自动彻底清除算力节点上的全部托管容器与数据卷，不留残留（若仍有应用绑定将拒绝移除）。`
          : `确定移除数据节点 ${deleteNodeTarget?.name || ''} 吗？若仍有应用绑定此节点将拒绝移除。`
      "
      confirm-text="确认删除"
      :loading="deletingNode"
      @close="deleteNodeTarget = null"
      @confirm="confirmDeleteNode"
    >
      <div
        v-if="deleteNodeTarget?.managed"
        class="mt-3 flex flex-col gap-2 text-xs rounded-md border px-3 py-2.5"
        style="border-color: var(--border-line); background: var(--bg-subtle)"
      >
        <label class="flex items-center gap-2 cursor-pointer" style="color: var(--text-muted)">
          <input v-model="deleteKeepContainer" type="checkbox" />
          <span>跳过宿主机清理，仅删除平台记录（宿主机已永久离线时勾选）</span>
        </label>
      </div>
    </ConfirmModal>

    <DataNodeMemberModal
      :open="memberModalOpen"
      :engine-type="engineType"
      :candidates="nodes"
      :initial-node-id="memberTargetNodeId"
      :compute-nodes="computeNodes"
      @close="memberModalOpen = false"
      @joined="emit('refresh')"
    />

    <ManagedNodeConfigModal
      :open="!!managedConfigNode"
      :node="managedConfigNode"
      :initial-target-addr="managedConfigTargetAddr"
      :compute-nodes="computeNodes"
      @close="managedConfigNode = null"
      @updated="emit('refresh')"
    />
  </div>
</template>

<style scoped>
.dsn-masked {
  -webkit-text-security: disc;
}
</style>
