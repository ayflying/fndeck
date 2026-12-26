<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import {
  Cpu,
  Database,
  ExternalLink,
  KeyRound,
  Layers,
  Pencil,
  Plus,
  Radio,
  RefreshCw,
  RotateCcw,
  Terminal,
  Trash2,
} from 'lucide-vue-next';
import type { DataNodeItem, DataPoolItem, EdgeGatewayItem, NodeItem, NodePoolItem } from '@/types/api';
import {
  deleteNodeApi,
  deletePoolApi,
  getNodeBootstrapTokenApi,
  issueBootstrapTokenApi,
  listNodesApi,
  updateNodeApi,
  upsertPoolApi,
  type BootstrapTokenResult,
} from '@/api/nodes';
import { listDataPoolsApi } from '@/api/datapools';
import { listGatewaysApi } from '@/api/gateways';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';
import { buildNodeJoinManifest } from '@/utils/nodeManifest';
import PageHeader from '@/components/ui/PageHeader.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import ConfirmModal from '@/components/ui/ConfirmModal.vue';
import FormField from '@/components/ui/FormField.vue';
import CopyBlock from '@/components/ui/CopyBlock.vue';
import DataPoolSection from '@/components/nodes/DataPoolSection.vue';
import EdgeGatewaySection from '@/components/nodes/EdgeGatewaySection.vue';

const route = useRoute();
const router = useRouter();
const { currentWorkspace, isSuperAdmin } = useSession();
const toast = useToast();

type NodesTabKey = 'compute' | 'gateway' | 'pg' | 'redis';

function resolveTabFromRoute(): NodesTabKey {
  const raw = String(route.params.tab || route.query.tab || '').toLowerCase();
  if (raw === 'gateway' || raw === 'pg' || raw === 'redis') return raw;
  return 'compute';
}

const activeTab = computed<NodesTabKey>(() => resolveTabFromRoute());

function switchTab(tab: NodesTabKey) {
  const targetPath = tab === 'compute' ? '/nodes' : `/nodes/${tab}`;
  if (route.path !== targetPath || Object.keys(route.query).length > 0) {
    void router.push(targetPath);
  }
}

const pools = ref<NodePoolItem[]>([]);
const nodes = ref<NodeItem[]>([]);
const gateways = ref<EdgeGatewayItem[]>([]);
const dataPools = ref<DataPoolItem[]>([]);
const dataNodes = ref<DataNodeItem[]>([]);
const loading = ref(false);

const pgPools = computed(() => dataPools.value.filter((p) => p.engine_type === 'pg'));
const pgNodes = computed(() => dataNodes.value.filter((n) => n.engine_type === 'pg'));
const redisPools = computed(() => dataPools.value.filter((p) => p.engine_type === 'redis'));
const redisNodes = computed(() => dataNodes.value.filter((n) => n.engine_type === 'redis'));

// 新建/编辑计算节点池弹框
const poolOpen = ref(false);
const savingPool = ref(false);
const editingPoolId = ref<number>(0);
const poolForm = reactive({
  slug: '',
  name: '',
  driver_type: 'k3s-knative',
  visibility: 'public',
  default_pg_pool_id: 0,
  default_redis_pool_id: 0,
});

// 删除计算节点池确认弹框
const deletePoolTarget = ref<NodePoolItem | null>(null);
const deletingPool = ref(false);

// 签发 / 再次查看接入编排弹框
const joinOpen = ref(false);
const issuing = ref(false);
const viewingNode = ref<NodeItem | null>(null);
const loadingToken = ref(false);
const joinForm = reactive({
  pool_slug: '',
  name: '',
  region: '',
  arch: 'amd64',
  direct_ingress_url: '',
});
const issuedResult = ref<BootstrapTokenResult | null>(null);

// 编辑已有计算节点配置弹框
const editNodeOpen = ref(false);
const savingNode = ref(false);
const editingNode = ref<NodeItem | null>(null);
const editNodeForm = reactive({
  pool_slug: '',
  name: '',
  region: '',
  arch: '',
  direct_ingress_url: '',
});

// 删除计算节点确认弹框
const deleteNodeTarget = ref<NodeItem | null>(null);
const deletingNode = ref(false);

/** 节点尚未首次成功接入（无历史心跳且不在线），允许再次查看连接令牌与编排 */
function isPendingNode(n: NodeItem) {
  return !n.last_heartbeat_at && n.status !== 'online';
}

function findDataPoolName(id?: number) {
  if (!id) return '跟随平台默认';
  return dataPools.value.find((p) => p.id === id)?.name || `#${id}`;
}

const joinModalTitle = computed(() => {
  if (viewingNode.value) {
    return `节点「${viewingNode.value.name}」接入编排`;
  }
  return '签发 Agent 接入令牌';
});

const joinManifestView = computed(() => {
  const r = issuedResult.value;
  if (!r) return null;
  const path = r.connect_path || '/agent/connect';
  const wsUrl = `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}${path}`;
  return buildNodeJoinManifest(r, wsUrl);
});

async function loadData() {
  loading.value = true;
  try {
    const [nodeRes, dataRes, gwRes] = await Promise.all([
      listNodesApi(currentWorkspace.value),
      listDataPoolsApi({ workspace: currentWorkspace.value }),
      isSuperAdmin.value ? listGatewaysApi().catch(() => ({ gateways: [] })) : Promise.resolve({ gateways: [] }),
    ]);
    pools.value = nodeRes.pools || [];
    nodes.value = nodeRes.nodes || [];
    gateways.value = gwRes.gateways || [];
    dataPools.value = dataRes.pools || [];
    dataNodes.value = dataRes.nodes || [];
    if (!joinForm.pool_slug && pools.value.length > 0) {
      joinForm.pool_slug = pools.value[0].slug;
    }
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载节点与数据池信息失败');
  } finally {
    loading.value = false;
  }
}

function openPoolModal(p?: NodePoolItem) {
  if (p) {
    editingPoolId.value = p.id;
    poolForm.slug = p.slug;
    poolForm.name = p.name;
    poolForm.driver_type = p.driver_type;
    poolForm.visibility = p.visibility;
    poolForm.default_pg_pool_id = p.default_pg_pool_id || 0;
    poolForm.default_redis_pool_id = p.default_redis_pool_id || 0;
  } else {
    editingPoolId.value = 0;
    poolForm.slug = '';
    poolForm.name = '';
    poolForm.driver_type = 'k3s-knative';
    poolForm.visibility = 'public';
    poolForm.default_pg_pool_id = 0;
    poolForm.default_redis_pool_id = 0;
  }
  poolOpen.value = true;
}

async function savePool() {
  savingPool.value = true;
  try {
    await upsertPoolApi({
      id: editingPoolId.value || undefined,
      slug: poolForm.slug.trim(),
      name: poolForm.name.trim(),
      driver_type: poolForm.driver_type,
      visibility: poolForm.visibility,
      default_pg_pool_id: Number(poolForm.default_pg_pool_id) || 0,
      default_redis_pool_id: Number(poolForm.default_redis_pool_id) || 0,
    });
    toast.success(editingPoolId.value ? '计算节点池已更新' : '计算节点池已创建');
    poolOpen.value = false;
    await loadData();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存节点池失败');
  } finally {
    savingPool.value = false;
  }
}

async function confirmDeletePool() {
  if (!deletePoolTarget.value) return;
  deletingPool.value = true;
  try {
    await deletePoolApi(deletePoolTarget.value.id);
    toast.success(`已删除计算节点池 ${deletePoolTarget.value.name}`);
    deletePoolTarget.value = null;
    await loadData();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '删除节点池失败');
  } finally {
    deletingPool.value = false;
  }
}

function openJoinModal() {
  viewingNode.value = null;
  issuedResult.value = null;
  joinForm.name = '';
  joinForm.region = '';
  joinForm.arch = 'amd64';
  joinForm.direct_ingress_url = '';
  if (!joinForm.pool_slug && pools.value.length > 0) {
    joinForm.pool_slug = pools.value[0].slug;
  }
  joinOpen.value = true;
}

async function issueJoinToken() {
  issuing.value = true;
  try {
    issuedResult.value = await issueBootstrapTokenApi({
      pool_slug: joinForm.pool_slug,
      node_name: joinForm.name.trim(),
      region: joinForm.region.trim() || undefined,
      arch: joinForm.arch || undefined,
      direct_ingress_url: joinForm.direct_ingress_url.trim() || undefined,
    });
    toast.success('已签发节点接入令牌，请复制编排配置部署');
    await loadData();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '签发接入令牌失败');
  } finally {
    issuing.value = false;
  }
}

async function openNodeTokenModal(n: NodeItem, regenerate = false) {
  viewingNode.value = n;
  if (!regenerate) {
    issuedResult.value = null;
    joinOpen.value = true;
  }
  loadingToken.value = true;
  try {
    const res = await getNodeBootstrapTokenApi(n.id, regenerate);
    issuedResult.value = res;
    if (regenerate) {
      toast.success('已重新生成接入令牌，旧令牌已失效');
    } else if (res.regenerated) {
      toast.info('该节点未保存旧令牌，已自动重新签发接入令牌');
    }
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '读取节点接入令牌失败');
    if (!issuedResult.value) {
      joinOpen.value = false;
    }
  } finally {
    loadingToken.value = false;
  }
}

function openEditNodeModal(n: NodeItem) {
  editingNode.value = n;
  editNodeForm.pool_slug = n.pool_slug;
  editNodeForm.name = n.name;
  editNodeForm.region = n.region || '';
  editNodeForm.arch = n.arch || '';
  editNodeForm.direct_ingress_url = n.direct_ingress_url || '';
  editNodeOpen.value = true;
}

async function saveNodeConfig() {
  if (!editingNode.value) return;
  savingNode.value = true;
  try {
    await updateNodeApi(editingNode.value.id, {
      pool_slug: editNodeForm.pool_slug,
      node_name: editNodeForm.name.trim(),
      region: editNodeForm.region.trim(),
      arch: editNodeForm.arch,
      direct_ingress_url: editNodeForm.direct_ingress_url.trim(),
    });
    toast.success('节点配置已更新');
    editNodeOpen.value = false;
    await loadData();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '更新节点配置失败');
  } finally {
    savingNode.value = false;
  }
}

async function confirmDeleteNode() {
  if (!deleteNodeTarget.value) return;
  deletingNode.value = true;
  try {
    await deleteNodeApi(deleteNodeTarget.value.id);
    toast.success(`已移除节点 ${deleteNodeTarget.value.name}`);
    deleteNodeTarget.value = null;
    await loadData();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '移除节点失败');
  } finally {
    deletingNode.value = false;
  }
}

watch(currentWorkspace, () => void loadData());
onMounted(() => void loadData());
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <PageHeader
      title="节点与资源池"
      :subtitle="`算力 ${nodes.length} 台 · 边缘网关 ${gateways.length} 台 · PG 数据节点 ${pgNodes.length} 台 · Redis 数据节点 ${redisNodes.length} 台`"
    >
      <template #actions>
        <button type="button" class="deck-btn" :disabled="loading" @click="loadData">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
        <template v-if="isSuperAdmin && activeTab === 'compute'">
          <button type="button" class="deck-btn" @click="openPoolModal()">
            <Plus class="w-3.5 h-3.5" />
            新建计算池
          </button>
          <button type="button" class="deck-btn deck-btn-primary" @click="openJoinModal">
            <Terminal class="w-3.5 h-3.5" />
            接入算力节点
          </button>
        </template>
      </template>
    </PageHeader>

    <!-- 顶部资源分类导航 -->
    <nav aria-label="节点资源分类" class="deck-panel p-2 flex flex-wrap gap-1">
      <button
        type="button"
        class="flex items-center gap-2 px-3 py-2.5 rounded-md text-xs font-medium cursor-pointer"
        :aria-pressed="activeTab === 'compute'"
        :style="
          activeTab === 'compute'
            ? { background: 'var(--accent-soft)', color: 'var(--accent)' }
            : { color: 'var(--text-secondary)' }
        "
        @click="switchTab('compute')"
      >
        <Cpu class="w-4 h-4" />
        <span>算力节点</span>
        <span class="font-mono-num opacity-75">({{ nodes.length }})</span>
      </button>

      <button
        v-if="isSuperAdmin"
        type="button"
        class="flex items-center gap-2 px-3 py-2.5 rounded-md text-xs font-medium cursor-pointer"
        :aria-pressed="activeTab === 'gateway'"
        :style="
          activeTab === 'gateway'
            ? { background: 'var(--accent-soft)', color: 'var(--accent)' }
            : { color: 'var(--text-secondary)' }
        "
        @click="switchTab('gateway')"
      >
        <Radio class="w-4 h-4" />
        <span>边缘网关</span>
        <span class="font-mono-num opacity-75">({{ gateways.length }})</span>
      </button>

      <button
        type="button"
        class="flex items-center gap-2 px-3 py-2.5 rounded-md text-xs font-medium cursor-pointer"
        :aria-pressed="activeTab === 'pg'"
        :style="
          activeTab === 'pg'
            ? { background: 'var(--accent-soft)', color: 'var(--accent)' }
            : { color: 'var(--text-secondary)' }
        "
        @click="switchTab('pg')"
      >
        <Database class="w-4 h-4" />
        <span>PG 数据池</span>
        <span class="font-mono-num opacity-75">({{ pgNodes.length }})</span>
      </button>

      <button
        type="button"
        class="flex items-center gap-2 px-3 py-2.5 rounded-md text-xs font-medium cursor-pointer"
        :aria-pressed="activeTab === 'redis'"
        :style="
          activeTab === 'redis'
            ? { background: 'var(--accent-soft)', color: 'var(--accent)' }
            : { color: 'var(--text-secondary)' }
        "
        @click="switchTab('redis')"
      >
        <Layers class="w-4 h-4" />
        <span>Redis 数据池</span>
        <span class="font-mono-num opacity-75">({{ redisNodes.length }})</span>
      </button>
    </nav>

    <!-- 算力节点视图 -->
    <template v-if="activeTab === 'compute'">
      <!-- 计算池卡片行（全屏网格） -->
      <section class="w-full grid grid-cols-1 md:grid-cols-2 xl:grid-cols-4 gap-3.5">
        <div v-for="p in pools" :key="p.id" class="deck-panel p-4 flex flex-col gap-2">
          <div class="flex items-start justify-between gap-2">
            <div class="min-w-0">
              <div class="font-semibold text-sm truncate">{{ p.name }}</div>
              <div class="text-xs font-mono-num" style="color: var(--text-muted)">{{ p.slug }}</div>
            </div>
            <StatusBadge :value="p.driver_type" />
          </div>
          <div
            v-if="p.default_pg_pool_id || p.default_redis_pool_id"
            class="text-[11px] flex flex-col gap-0.5"
            style="color: var(--text-muted)"
          >
            <span v-if="p.default_pg_pool_id">默认 PG 池：{{ findDataPoolName(p.default_pg_pool_id) }}</span>
            <span v-if="p.default_redis_pool_id">默认 Redis 池：{{ findDataPoolName(p.default_redis_pool_id) }}</span>
          </div>
          <div class="flex items-center justify-between text-xs pt-2 border-t" style="border-color: var(--border-line)">
            <StatusBadge :value="p.visibility" />
            <span class="font-mono-num" style="color: var(--text-secondary)">
              在线 <b>{{ p.online_nodes }}</b> / {{ p.total_nodes }}
            </span>
          </div>
          <div v-if="isSuperAdmin" class="flex justify-end gap-1.5 pt-1">
            <button type="button" class="deck-btn deck-btn-sm" @click="openPoolModal(p)">编辑池</button>
            <button
              type="button"
              class="deck-btn deck-btn-sm deck-btn-danger !px-2"
              title="删除空计算节点池"
              @click="deletePoolTarget = p"
            >
              <Trash2 class="w-3.5 h-3.5" />
            </button>
          </div>
        </div>
      </section>

      <!-- 算力节点列表 -->
      <div class="deck-panel overflow-hidden">
        <div class="px-4 py-3 border-b" style="border-color: var(--border-line)">
          <h2 class="text-sm font-semibold">已接入计算节点</h2>
        </div>
        <EmptyState
          v-if="!loading && nodes.length === 0"
          title="暂未接入任何计算节点"
          description="超管可点击右上角「接入算力节点」签发令牌并复制编排配置部署 Agent"
        />
        <div v-else class="deck-table-wrap">
          <table class="deck-table">
            <thead>
              <tr>
                <th>节点名称</th>
                <th>节点 UID</th>
                <th>所属地域</th>
                <th>所属节点池</th>
                <th>驱动类型</th>
                <th>CPU / 内存</th>
                <th>架构</th>
                <th>状态</th>
                <th>最近心跳</th>
                <th>操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="n in nodes" :key="n.id">
                <td class="font-medium">
                  <RouterLink
                    :to="`/nodes/compute/${n.id}`"
                    class="hover:underline"
                    style="color: var(--accent)"
                  >
                    {{ n.name }}
                  </RouterLink>
                </td>
                <td class="font-mono-num text-xs" style="color: var(--text-muted)">{{ n.node_uid }}</td>
                <td class="font-mono-num text-xs">{{ n.region || '-' }}</td>
                <td class="font-mono-num text-xs">{{ n.pool_slug }}</td>
                <td><StatusBadge :value="n.driver_type" /></td>
                <td class="font-mono-num text-xs" style="color: var(--text-secondary)">
                  <template v-if="n.cpu_percent !== undefined && n.cpu_percent >= 0">
                    CPU {{ n.cpu_percent.toFixed(1) }}% · 内存
                    {{ n.mem_percent !== undefined && n.mem_percent >= 0 ? `${n.mem_percent.toFixed(0)}%` : '-' }}
                  </template>
                  <span v-else style="color: var(--text-muted)">-</span>
                </td>
                <td class="font-mono-num text-xs">{{ n.arch || '-' }}</td>
                <td><StatusBadge :value="n.status" /></td>
                <td class="font-mono-num text-xs" style="color: var(--text-muted)">
                  {{ n.last_heartbeat_at ? n.last_heartbeat_at.slice(0, 19).replace('T', ' ') : '-' }}
                </td>
                <td>
                  <div class="inline-flex items-center gap-1.5">
                    <RouterLink
                      :to="`/nodes/compute/${n.id}`"
                      class="deck-btn deck-btn-sm !px-2"
                      title="查看算力节点实时资源与托管应用详情"
                    >
                      <ExternalLink class="w-3.5 h-3.5" />
                      <span>详情</span>
                    </RouterLink>
                    <template v-if="isSuperAdmin">
                      <button
                        v-if="isPendingNode(n)"
                        type="button"
                        class="deck-btn deck-btn-sm !px-2"
                        title="查看接入编排与令牌（首次连接前可再次查看）"
                        @click="openNodeTokenModal(n)"
                      >
                        <KeyRound class="w-3.5 h-3.5" />
                        <span>接入编排</span>
                      </button>
                      <button
                        type="button"
                        class="deck-btn deck-btn-sm !px-2"
                        title="编辑节点配置"
                        @click="openEditNodeModal(n)"
                      >
                        <Pencil class="w-3.5 h-3.5" />
                      </button>
                      <button
                        type="button"
                        class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                        title="移除节点"
                        @click="deleteNodeTarget = n"
                      >
                        <Trash2 class="w-3.5 h-3.5" />
                      </button>
                    </template>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </template>

    <!-- 边缘网关视图 -->
    <EdgeGatewaySection
      v-else-if="activeTab === 'gateway'"
      :gateways="gateways"
      :loading="loading"
      :is-super-admin="isSuperAdmin"
      @refresh="loadData"
    />

    <!-- PG 数据池视图 -->
    <DataPoolSection
      v-else-if="activeTab === 'pg'"
      engine-type="pg"
      :pools="pgPools"
      :nodes="pgNodes"
      :compute-nodes="nodes"
      :loading="loading"
      :is-super-admin="isSuperAdmin"
      @refresh="loadData"
    />

    <!-- Redis 数据池视图 -->
    <DataPoolSection
      v-else
      engine-type="redis"
      :pools="redisPools"
      :nodes="redisNodes"
      :compute-nodes="nodes"
      :loading="loading"
      :is-super-admin="isSuperAdmin"
      @refresh="loadData"
    />

    <!-- 新建/编辑计算节点池弹框 -->
    <BaseModal
      :open="poolOpen"
      :title="editingPoolId ? '编辑计算节点池' : '新建计算节点池'"
      subtitle="配置算力池驱动类型、空间访问权限与默认就近亲和的数据资源池"
      width="md"
      @close="poolOpen = false"
    >
      <div class="flex flex-col gap-4">
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-4">
          <FormField label="节点池标识 (slug)" required>
            <input v-model="poolForm.slug" class="deck-input font-mono-num" placeholder="k3s-pool" />
          </FormField>
          <FormField label="显示名称" required>
            <input v-model="poolForm.name" class="deck-input" placeholder="公共 K3s 弹性池" />
          </FormField>
        </div>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-4">
          <FormField label="底层驱动类型" required>
            <select v-model="poolForm.driver_type" class="deck-select">
              <option value="k3s-knative">K3s + Knative（0→N 容器自动扩缩）</option>
              <option value="docker">纯 Docker（0→N 自动扩缩 · 支持跨机多实例）</option>
            </select>
          </FormField>
          <FormField label="空间可见策略" required>
            <select v-model="poolForm.visibility" class="deck-select">
              <option value="public">全部空间可见 (public)</option>
              <option value="whitelist">白名单空间 (whitelist)</option>
              <option value="admin_only">仅平台超管可见 (admin_only)</option>
            </select>
          </FormField>
        </div>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-4">
          <FormField label="默认亲和 PG 数据池" hint="此计算池内新建应用开 PG 时优先就近落入所选 PG 池">
            <select v-model.number="poolForm.default_pg_pool_id" class="deck-select">
              <option :value="0">跟随平台默认 PG 池</option>
              <option v-for="dp in pgPools" :key="dp.id" :value="dp.id">
                {{ dp.name }} ({{ dp.slug }})
              </option>
            </select>
          </FormField>
          <FormField label="默认亲和 Redis 数据池" hint="此计算池内新建应用的 KV 缓存优先落入所选 Redis 池">
            <select v-model.number="poolForm.default_redis_pool_id" class="deck-select">
              <option :value="0">跟随平台默认 Redis 池</option>
              <option v-for="dp in redisPools" :key="dp.id" :value="dp.id">
                {{ dp.name }} ({{ dp.slug }})
              </option>
            </select>
          </FormField>
        </div>
      </div>
      <template #footer>
        <button type="button" class="deck-btn" @click="poolOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="savingPool" @click="savePool">
          {{ savingPool ? '保存中...' : '保存节点池' }}
        </button>
      </template>
    </BaseModal>

    <!-- 接入新计算节点 / 查看待接入节点编排弹框 -->
    <BaseModal
      :open="joinOpen"
      :title="joinModalTitle"
      subtitle="节点 Agent 反向通过加密 WebSocket 隧道连接 Hub，无需暴露宿主机端口；首次成功接入后将自动销毁暂存明文令牌"
      width="lg"
      @close="joinOpen = false"
    >
      <div v-if="loadingToken && !issuedResult" class="py-8 text-center text-xs" style="color: var(--text-muted)">
        正在加载节点接入编排配置...
      </div>

      <div v-else-if="issuedResult && joinManifestView" class="flex flex-col gap-3">
        <p class="text-xs" style="color: var(--ok)">
          {{ issuedResult.regenerated ? '已为该待接入节点生成新的接入令牌。' : '节点尚未连接成功前可随时再次查看此编排。' }}{{ joinManifestView.hint }}
        </p>
        <CopyBlock :label="joinManifestView.label" :content="joinManifestView.content" />
      </div>

      <div v-else class="flex flex-col gap-3.5">
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
          <FormField label="归属节点池" required>
            <select v-model="joinForm.pool_slug" class="deck-select">
              <option v-for="p in pools" :key="p.id" :value="p.slug">
                {{ p.name }} ({{ p.driver_type }})
              </option>
            </select>
          </FormField>
          <FormField label="节点备注名称" required>
            <input v-model="joinForm.name" class="deck-input" placeholder="如 shanghai-k3s-01" />
          </FormField>
        </div>
        <div class="grid grid-cols-1 sm:grid-cols-3 gap-3.5">
          <FormField label="所属地域/机房" hint="与边缘网关同区亲和（如 cn-east / hk）">
            <input v-model="joinForm.region" class="deck-input font-mono-num" placeholder="如 cn-east" />
          </FormField>
          <FormField label="CPU 架构">
            <select v-model="joinForm.arch" class="deck-select">
              <option value="amd64">amd64 (x86_64)</option>
              <option value="arm64">arm64 (ARM)</option>
            </select>
          </FormField>
          <FormField label="可选直连 Ingress 地址">
            <input v-model="joinForm.direct_ingress_url" class="deck-input font-mono-num" placeholder="留空默认走加密隧道" />
          </FormField>
        </div>
      </div>

      <template #footer>
        <button
          v-if="viewingNode && issuedResult"
          type="button"
          class="deck-btn mr-auto"
          :disabled="loadingToken"
          @click="openNodeTokenModal(viewingNode, true)"
        >
          <RotateCcw class="w-3.5 h-3.5" :class="{ 'animate-spin': loadingToken }" />
          {{ loadingToken ? '重置中...' : '重置令牌' }}
        </button>
        <button type="button" class="deck-btn" @click="joinOpen = false">关闭</button>
        <button
          v-if="!issuedResult && !viewingNode"
          type="button"
          class="deck-btn deck-btn-primary"
          :disabled="issuing"
          @click="issueJoinToken"
        >
          {{ issuing ? '签发中...' : '生成接入编排' }}
        </button>
      </template>
    </BaseModal>

    <!-- 编辑计算节点配置弹框 -->
    <BaseModal
      :open="editNodeOpen"
      title="编辑计算节点配置"
      :subtitle="editingNode ? `节点 UID：${editingNode.node_uid}` : ''"
      width="md"
      @close="editNodeOpen = false"
    >
      <div class="flex flex-col gap-3.5">
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
          <FormField label="节点备注名称" required>
            <input v-model="editNodeForm.name" class="deck-input" placeholder="如 docker-243" />
          </FormField>
          <FormField label="归属节点池" required>
            <select v-model="editNodeForm.pool_slug" class="deck-select">
              <option v-for="p in pools" :key="p.id" :value="p.slug">
                {{ p.name }} ({{ p.driver_type }})
              </option>
            </select>
          </FormField>
        </div>
        <div class="grid grid-cols-1 sm:grid-cols-3 gap-3.5">
          <FormField label="所属地域/机房" hint="与边缘网关同区亲和（如 cn-east / hk）">
            <input v-model="editNodeForm.region" class="deck-input font-mono-num" placeholder="如 cn-east" />
          </FormField>
          <FormField label="CPU 架构">
            <select v-model="editNodeForm.arch" class="deck-select">
              <option value="">自动（由 Agent 心跳上报）</option>
              <option value="amd64">amd64 (x86_64)</option>
              <option value="arm64">arm64 (ARM)</option>
            </select>
          </FormField>
          <FormField label="可选直连 Ingress 地址">
            <input
              v-model="editNodeForm.direct_ingress_url"
              class="deck-input font-mono-num"
              placeholder="留空默认走加密隧道"
            />
          </FormField>
        </div>
        <p class="text-xs" style="color: var(--text-muted)">
          提示：未连接成功的节点可自由调整归属节点池与驱动类型；已在线或已绑定应用的节点不支持切换至不同驱动类型的池。
        </p>
      </div>
      <template #footer>
        <button type="button" class="deck-btn" @click="editNodeOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="savingNode" @click="saveNodeConfig">
          {{ savingNode ? '保存中...' : '保存修改' }}
        </button>
      </template>
    </BaseModal>

    <ConfirmModal
      :open="!!deletePoolTarget"
      title="确认删除计算节点池"
      :message="`确定删除计算节点池 ${deletePoolTarget?.name || ''}（${deletePoolTarget?.slug || ''}）吗？池下仍有节点或绑定应用时将拒绝删除。`"
      confirm-text="确认删除"
      :loading="deletingPool"
      @close="deletePoolTarget = null"
      @confirm="confirmDeletePool"
    />

    <ConfirmModal
      :open="!!deleteNodeTarget"
      title="确认移除计算节点"
      :message="`确定移除节点 ${deleteNodeTarget?.name || ''}（${deleteNodeTarget?.node_uid || ''}）吗？若节点仍绑定应用需先迁移或删除。`"
      confirm-text="确认移除"
      :loading="deletingNode"
      @close="deleteNodeTarget = null"
      @confirm="confirmDeleteNode"
    />
  </div>
</template>
