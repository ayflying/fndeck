<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import {
  ArrowUpCircle,
  Cpu,
  Database,
  ExternalLink,
  KeyRound,
  Layers,
  PauseCircle,
  Pencil,
  PlayCircle,
  Plus,
  Radio,
  RefreshCw,
  RotateCcw,
  Server,
  Settings,
  Terminal,
  Trash2,
} from 'lucide-vue-next';
import type {
  AutoUpdateConfigView,
  DataNodeItem,
  DataPoolItem,
  EdgeGatewayItem,
  HubInstanceItem,
  NodeItem,
  NodePoolItem,
} from '@/types/api';
import {
  deleteNodeApi,
  deletePoolApi,
  drainNodeApi,
  getAutoUpdateConfigApi,
  getNodeBootstrapTokenApi,
  issueBootstrapTokenApi,
  listNodesApi,
  saveAutoUpdateConfigApi,
  updateNodeApi,
  upgradeAllNodesApi,
  upgradeNodeApi,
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
import HelpTip from '@/components/ui/HelpTip.vue';
import DataPoolSection from '@/components/nodes/DataPoolSection.vue';
import EdgeGatewaySection from '@/components/nodes/EdgeGatewaySection.vue';
import HubClusterSection from '@/components/nodes/HubClusterSection.vue';
import HubDeployModal from '@/components/nodes/HubDeployModal.vue';
import ComputeNodeDrainModal from '@/components/nodes/ComputeNodeDrainModal.vue';

const route = useRoute();
const router = useRouter();
const { currentWorkspace, isSuperAdmin } = useSession();
const toast = useToast();

type NodesTabKey = 'hub' | 'compute' | 'gateway' | 'pg' | 'redis';

function resolveTabFromRoute(): NodesTabKey {
  const raw = String(route.params.tab || route.query.tab || '').toLowerCase();
  if (raw === 'hub') return isSuperAdmin.value ? 'hub' : 'compute';
  if (raw === 'compute' || raw === 'gateway' || raw === 'pg' || raw === 'redis') return raw;
  return isSuperAdmin.value ? 'hub' : 'compute';
}

const activeTab = computed<NodesTabKey>(() => resolveTabFromRoute());

function switchTab(tab: NodesTabKey) {
  const defaultTab: NodesTabKey = isSuperAdmin.value ? 'hub' : 'compute';
  const targetPath = tab === defaultTab ? '/nodes' : `/nodes/${tab}`;
  if (route.path !== targetPath || Object.keys(route.query).length > 0) {
    void router.push(targetPath);
  }
}

const pools = ref<NodePoolItem[]>([]);
const nodes = ref<NodeItem[]>([]);
const gateways = ref<EdgeGatewayItem[]>([]);
const dataPools = ref<DataPoolItem[]>([]);
const dataNodes = ref<DataNodeItem[]>([]);
const hubVersion = ref('');
const hubBuildCommit = ref('');
const loading = ref(false);

// 自动更新策略与滚动更新状态
const autoUpdateCfg = ref<AutoUpdateConfigView>({
  auto_update_agent: true,
  auto_update_gateway: true,
  check_interval_min: 10,
  canary_wait_sec: 90,
  long_conn_drain_timeout_sec: 60,
  gateway_pre_drain_sec: 10,
  maintenance_window: '',
  defer_single_replica_when_busy: true,
  agent_image_override: '',
  gateway_image_override: '',
});
const hubClusterMode = ref(false);
const hubClusterReady = ref(true);
const hubOnlineCount = ref(0);
const hubExpectedCount = ref(1);
const hubClusterMessage = ref('');
const hubInstances = ref<HubInstanceItem[]>([]);
const hubDeployOpen = ref(false);
const agentRolloutRunning = ref(false);
const gatewayRolloutRunning = ref(false);
const autoUpdateSaving = ref(false);
const autoUpdateModalOpen = ref(false);
const autoUpdateForm = reactive<AutoUpdateConfigView>({
  auto_update_agent: true,
  auto_update_gateway: true,
  check_interval_min: 10,
  canary_wait_sec: 90,
  long_conn_drain_timeout_sec: 60,
  gateway_pre_drain_sec: 10,
  maintenance_window: '',
  defer_single_replica_when_busy: true,
  agent_image_override: '',
  gateway_image_override: '',
});
const upgradingNodeId = ref(0);
const upgradingAllNodes = ref(false);
let updatePollTimer: ReturnType<typeof setInterval> | null = null;

const upgradableNodeCount = computed(
  () =>
    nodes.value.filter(
      (n) => n.status === 'online' && n.update_available && n.self_update_capable !== false,
    ).length,
);

const onlineCapableNodeCount = computed(
  () => nodes.value.filter((n) => n.status === 'online' && n.self_update_capable !== false).length,
);

const hasActiveUpdates = computed(
  () =>
    agentRolloutRunning.value ||
    gatewayRolloutRunning.value ||
    nodes.value.some((n) => n.update_status === 'updating') ||
    gateways.value.some((g) => g.update_status === 'updating') ||
    dataNodes.value.some((d) => d.status === 'provisioning' || d.provision_task?.status === 'running'),
);

function formatVersion(ver?: string) {
  const raw = (ver || '').trim();
  if (!raw) return '-';
  return raw.startsWith('v') ? raw : `v${raw}`;
}

function nodeVersionTipLines(n: NodeItem): string[] {
  const lines: string[] = [];
  if (hubVersion.value) {
    lines.push(
      `当前 Hub 版本：${formatVersion(hubVersion.value)}${hubBuildCommit.value ? ` (${hubBuildCommit.value})` : ''}`,
    );
  }
  if (n.running_image) {
    lines.push(`当前镜像：${n.running_image}`);
  }
  if (n.self_update_capable) {
    lines.push(`自更新方式：${n.self_update_method || 'docker'}（保留原镜像源前缀，不中断宿主机业务容器）`);
  } else if (n.self_update_hint) {
    lines.push(`未启用自更新：${n.self_update_hint}`);
  }
  if (n.update_message) {
    lines.push(`最近状态：${n.update_message}`);
  }
  return lines;
}

function stopUpdatePolling() {
  if (updatePollTimer) {
    clearInterval(updatePollTimer);
    updatePollTimer = null;
  }
}

function ensureUpdatePolling() {
  if (updatePollTimer) return;
  updatePollTimer = setInterval(() => {
    void loadData(true);
  }, 2500);
}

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
const drainNodeTarget = ref<NodeItem | null>(null);
const undrainingNodeId = ref<number | null>(null);

async function handleUndrainNode(n: NodeItem) {
  undrainingNodeId.value = n.id;
  try {
    const res = await drainNodeApi(n.id, { draining: false });
    toast.success(res.message || `已恢复算力节点 ${n.name} 调度`);
    await loadData();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '恢复节点调度失败');
  } finally {
    undrainingNodeId.value = null;
  }
}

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

async function loadData(silent = false) {
  if (!silent) {
    loading.value = true;
  }
  try {
    const [nodeRes, dataRes, gwRes, cfgRes] = await Promise.all([
      listNodesApi(currentWorkspace.value),
      listDataPoolsApi({ workspace: currentWorkspace.value }),
      isSuperAdmin.value
        ? listGatewaysApi().catch(() => ({ gateways: [] as EdgeGatewayItem[], hub_version: '', hub_build_commit: '' }))
        : Promise.resolve({ gateways: [] as EdgeGatewayItem[], hub_version: '', hub_build_commit: '' }),
      isSuperAdmin.value ? getAutoUpdateConfigApi().catch(() => null) : Promise.resolve(null),
    ]);
    pools.value = nodeRes.pools || [];
    nodes.value = nodeRes.nodes || [];
    gateways.value = gwRes.gateways || [];
    dataPools.value = dataRes.pools || [];
    dataNodes.value = dataRes.nodes || [];
    hubVersion.value = nodeRes.hub_version || gwRes.hub_version || cfgRes?.hub_version || hubVersion.value;
    hubBuildCommit.value =
      nodeRes.hub_build_commit || gwRes.hub_build_commit || cfgRes?.hub_build_commit || hubBuildCommit.value;
    if (cfgRes) {
      autoUpdateCfg.value = {
        ...autoUpdateCfg.value,
        ...cfgRes.config,
      };
      hubClusterMode.value = !!cfgRes.hub_cluster_mode;
      hubClusterReady.value = cfgRes.hub_cluster_ready ?? true;
      hubOnlineCount.value = cfgRes.hub_online_count ?? (cfgRes.hub_instances?.filter((h) => h.online).length || 1);
      hubExpectedCount.value = cfgRes.hub_expected_count ?? Math.max(cfgRes.hub_instances?.length || 1, 1);
      hubClusterMessage.value = cfgRes.hub_cluster_message || '';
      hubInstances.value = cfgRes.hub_instances || [];
      agentRolloutRunning.value = !!cfgRes.agent_rollout_running;
      gatewayRolloutRunning.value = !!cfgRes.gateway_rollout_running;
    }
    if (!joinForm.pool_slug && pools.value.length > 0) {
      joinForm.pool_slug = pools.value[0].slug;
    }
    if (hasActiveUpdates.value) {
      ensureUpdatePolling();
    } else {
      stopUpdatePolling();
    }
  } catch (err) {
    if (!silent) {
      toast.error(err instanceof Error ? err.message : '加载节点与数据池信息失败');
    }
  } finally {
    if (!silent) {
      loading.value = false;
    }
  }
}

async function toggleAutoUpdate(target: 'agent' | 'gateway', enabled: boolean) {
  autoUpdateSaving.value = true;
  try {
    const payload: AutoUpdateConfigView = {
      ...autoUpdateCfg.value,
      auto_update_agent: target === 'agent' ? enabled : autoUpdateCfg.value.auto_update_agent,
      auto_update_gateway: target === 'gateway' ? enabled : autoUpdateCfg.value.auto_update_gateway,
    };
    const res = await saveAutoUpdateConfigApi(payload);
    autoUpdateCfg.value = { ...res.config };
    toast.success(
      `${target === 'agent' ? '算力节点 Agent' : '边缘网关'}自动更新已${enabled ? '开启' : '关闭'}`,
    );
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '更新自动更新开关失败');
  } finally {
    autoUpdateSaving.value = false;
  }
}

function openAutoUpdateModal() {
  Object.assign(autoUpdateForm, autoUpdateCfg.value);
  autoUpdateModalOpen.value = true;
}

async function saveAutoUpdateModal() {
  autoUpdateSaving.value = true;
  try {
    const res = await saveAutoUpdateConfigApi({
      auto_update_agent: autoUpdateForm.auto_update_agent,
      auto_update_gateway: autoUpdateForm.auto_update_gateway,
      check_interval_min: Number(autoUpdateForm.check_interval_min) || 10,
      canary_wait_sec: Number(autoUpdateForm.canary_wait_sec) || 90,
      long_conn_drain_timeout_sec: Math.max(0, Number(autoUpdateForm.long_conn_drain_timeout_sec ?? 60)),
      gateway_pre_drain_sec: Number(autoUpdateForm.gateway_pre_drain_sec) || 10,
      maintenance_window: (autoUpdateForm.maintenance_window || '').trim(),
      defer_single_replica_when_busy: !!autoUpdateForm.defer_single_replica_when_busy,
      agent_image_override: autoUpdateForm.agent_image_override.trim(),
      gateway_image_override: autoUpdateForm.gateway_image_override.trim(),
    });
    autoUpdateCfg.value = { ...res.config };
    autoUpdateModalOpen.value = false;
    toast.success('自动更新策略已保存并热生效');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存自动更新策略失败');
  } finally {
    autoUpdateSaving.value = false;
  }
}

async function handleUpgradeNode(n: NodeItem) {
  upgradingNodeId.value = n.id;
  try {
    const res = await upgradeNodeApi(n.id);
    if (res.status === 'updating') {
      toast.success(res.message || `已向节点「${n.name}」下发 Agent 更新指令`);
      ensureUpdatePolling();
    } else if (res.status === 'up_to_date') {
      toast.info(res.message || `节点「${n.name}」Agent 已是最新镜像`);
    } else {
      toast.error(res.message || `节点「${n.name}」暂不支持在线更新`);
    }
    await loadData(true);
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '触发节点 Agent 更新失败');
  } finally {
    upgradingNodeId.value = 0;
  }
}

async function handleUpgradeAllNodes() {
  upgradingAllNodes.value = true;
  try {
    const res = await upgradeAllNodesApi({ force_restart: upgradableNodeCount.value === 0 });
    if (res.started) {
      toast.success(res.message || `已启动 ${res.total} 台算力节点金丝雀滚动更新`);
      ensureUpdatePolling();
    } else {
      toast.info(res.message || '当前无可更新的在线算力节点');
    }
    await loadData(true);
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '触发节点批量更新失败');
  } finally {
    upgradingAllNodes.value = false;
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
onBeforeUnmount(() => stopUpdatePolling());
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <PageHeader
      title="节点与资源池"
      :subtitle="`${isSuperAdmin ? `Hub ${hubOnlineCount}/${Math.max(hubExpectedCount, hubInstances.length, 1)} 台 · ` : ''}算力 ${nodes.length} 台 · 边缘网关 ${gateways.length} 台 · PG 数据节点 ${pgNodes.length} 台 · Redis 数据节点 ${redisNodes.length} 台`"
    >
      <template #actions>
        <button type="button" class="deck-btn" :disabled="loading" @click="loadData()">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
        <template v-if="isSuperAdmin && activeTab === 'hub'">
          <button type="button" class="deck-btn deck-btn-primary" @click="hubDeployOpen = true">
            <Plus class="w-3.5 h-3.5" />
            新增 Hub 副本
          </button>
        </template>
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
        v-if="isSuperAdmin"
        type="button"
        class="flex items-center gap-2 px-3 py-2.5 rounded-md text-xs font-medium cursor-pointer"
        :aria-pressed="activeTab === 'hub'"
        :style="
          activeTab === 'hub'
            ? { background: 'var(--accent-soft)', color: 'var(--accent)' }
            : { color: 'var(--text-secondary)' }
        "
        @click="switchTab('hub')"
      >
        <Server class="w-4 h-4" />
        <span>Hub 节点</span>
        <span class="font-mono-num opacity-75">
          ({{ hubOnlineCount }}/{{ Math.max(hubExpectedCount, hubInstances.length, 1) }})
        </span>
      </button>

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

    <!-- Hub 节点视图 -->
    <HubClusterSection
      v-if="activeTab === 'hub'"
      :instances="hubInstances"
      :loading="loading"
      :cluster-mode="hubClusterMode"
      :cluster-ready="hubClusterReady"
      :online-count="hubOnlineCount"
      :expected-count="hubExpectedCount"
      :cluster-message="hubClusterMessage"
      :hub-version="hubVersion"
      :hub-build-commit="hubBuildCommit"
      @open-auto-update-settings="openAutoUpdateModal"
      @add-hub="hubDeployOpen = true"
    />

    <!-- 算力节点视图 -->
    <template v-else-if="activeTab === 'compute'">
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
        <div
          class="px-4 py-3 border-b flex flex-wrap items-center justify-between gap-2"
          style="border-color: var(--border-line)"
        >
          <div class="flex items-center gap-2 flex-wrap">
            <h2 class="text-sm font-semibold">已接入计算节点</h2>
            <span
              v-if="hubVersion"
              class="text-[11px] font-mono-num px-1.5 py-0.5 rounded"
              style="background: var(--bg-subtle); color: var(--text-muted)"
            >
              Hub {{ formatVersion(hubVersion) }}{{ hubBuildCommit ? ` · ${hubBuildCommit}` : '' }}
            </span>
          </div>
          <div v-if="isSuperAdmin" class="flex items-center gap-2 flex-wrap">
            <label
              class="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-md border text-xs cursor-pointer select-none"
              style="border-color: var(--border-line); background: var(--bg-subtle)"
            >
              <input
                type="checkbox"
                :checked="autoUpdateCfg.auto_update_agent"
                :disabled="autoUpdateSaving"
                @change="toggleAutoUpdate('agent', ($event.target as HTMLInputElement).checked)"
              />
              <span>自动更新</span>
              <HelpTip
                title="算力节点 Agent 自动更新"
                :lines="[
                  '开启后 Hub 定期巡检：当在线 Agent 版本或提交号落后于 Hub 时，按金丝雀顺序逐台拉取原镜像源更新。',
                  'Docker 模式通过短命 Helper 安全替换并做存活校验，失败自动回滚，绝不删除宿主机数据卷与业务容器。',
                ]"
              />
            </label>
            <button
              type="button"
              class="deck-btn deck-btn-sm !px-2"
              title="自动更新策略设置"
              @click="openAutoUpdateModal"
            >
              <Settings class="w-3.5 h-3.5" />
            </button>
            <button
              type="button"
              class="deck-btn deck-btn-sm"
              :disabled="upgradingAllNodes || agentRolloutRunning || onlineCapableNodeCount === 0"
              :title="
                onlineCapableNodeCount === 0
                  ? '暂无支持自更新的在线算力节点'
                  : upgradableNodeCount > 0
                    ? `金丝雀顺序更新 ${upgradableNodeCount} 台待更新节点`
                    : '拉取最新镜像并金丝雀顺序检查更新全部在线节点'
              "
              @click="handleUpgradeAllNodes"
            >
              <ArrowUpCircle class="w-3.5 h-3.5" :class="{ 'animate-pulse': upgradingAllNodes || agentRolloutRunning }" />
              <span>{{
                agentRolloutRunning
                  ? '滚动更新中'
                  : upgradableNodeCount > 0
                    ? `滚动更新 (${upgradableNodeCount})`
                    : '检查更新'
              }}</span>
            </button>
          </div>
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
                <th>Agent 版本</th>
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
                <td class="font-mono-num text-xs whitespace-nowrap">
                  <div class="inline-flex items-center gap-1.5 flex-wrap">
                    <span>{{ formatVersion(n.agent_version) }}</span>
                    <span v-if="n.build_commit" class="text-[11px]" style="color: var(--text-muted)">
                      {{ n.build_commit }}
                    </span>
                    <span
                      v-if="n.update_status === 'updating'"
                      class="px-1.5 py-0.5 rounded text-[10px] font-medium"
                      style="background: var(--accent-soft); color: var(--accent)"
                    >
                      更新中
                    </span>
                    <span
                      v-else-if="n.update_available"
                      class="px-1.5 py-0.5 rounded text-[10px] font-medium"
                      style="background: var(--warn-soft); color: var(--warn)"
                    >
                      可更新
                    </span>
                    <span
                      v-else-if="n.update_status === 'failed'"
                      class="px-1.5 py-0.5 rounded text-[10px] font-medium"
                      style="background: var(--danger-soft); color: var(--danger)"
                    >
                      失败
                    </span>
                    <span
                      v-else-if="n.update_status === 'succeeded'"
                      class="px-1.5 py-0.5 rounded text-[10px] font-medium"
                      style="background: var(--ok-soft); color: var(--ok)"
                    >
                      已更新
                    </span>
                    <HelpTip
                      v-if="nodeVersionTipLines(n).length > 0"
                      :title="`节点「${n.name}」Agent 版本`"
                      :lines="nodeVersionTipLines(n)"
                    />
                  </div>
                </td>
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
                        v-if="n.status === 'draining' || n.draining"
                        type="button"
                        class="deck-btn deck-btn-sm !px-2"
                        :disabled="undrainingNodeId === n.id"
                        title="取消排空维护并恢复调度与接流"
                        @click="handleUndrainNode(n)"
                      >
                        <PlayCircle class="w-3.5 h-3.5" />
                        <span>{{ undrainingNodeId === n.id ? '恢复中' : '恢复调度' }}</span>
                      </button>
                      <button
                        v-else
                        type="button"
                        class="deck-btn deck-btn-sm !px-2"
                        title="设为排空维护并可选一键零停机驱逐应用到同池其他节点"
                        @click="drainNodeTarget = n"
                      >
                        <PauseCircle class="w-3.5 h-3.5" />
                        <span>排空</span>
                      </button>
                      <button
                        v-if="n.tunnel_alive ?? n.status === 'online'"
                        type="button"
                        class="deck-btn deck-btn-sm !px-2"
                        :disabled="upgradingNodeId === n.id || n.update_status === 'updating' || n.self_update_capable === false"
                        :title="
                          n.self_update_capable === false
                            ? n.self_update_hint || '当前节点不支持在线自更新'
                            : '在线拉取并更新此节点 Agent 至最新镜像'
                        "
                        @click="handleUpgradeNode(n)"
                      >
                        <ArrowUpCircle
                          class="w-3.5 h-3.5"
                          :class="{ 'animate-pulse': upgradingNodeId === n.id || n.update_status === 'updating' }"
                        />
                        <span>更新</span>
                      </button>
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
      :hub-version="hubVersion"
      :hub-build-commit="hubBuildCommit"
      :auto-update-enabled="autoUpdateCfg.auto_update_gateway"
      :auto-update-busy="autoUpdateSaving"
      :rollout-running="gatewayRolloutRunning"
      @refresh="loadData"
      @toggle-auto-update="(val) => toggleAutoUpdate('gateway', val)"
      @open-auto-update-settings="openAutoUpdateModal"
      @upgrade-started="ensureUpdatePolling"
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

    <!-- 新增 Hub 副本部署指引弹框 -->
    <HubDeployModal
      :open="hubDeployOpen"
      :instances="hubInstances"
      :expected-count="hubExpectedCount"
      :hub-version="hubVersion"
      @close="hubDeployOpen = false"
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
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
          <FormField label="所属地域/机房（可选）" help="用于与边缘网关同区亲和调度（如 cn-east / hk），留空全局调度。">
            <input v-model="joinForm.region" class="deck-input font-mono-num" placeholder="留空默认全局" />
          </FormField>
          <FormField label="CPU 架构">
            <select v-model="joinForm.arch" class="deck-select">
              <option value="amd64">amd64 (x86_64)</option>
              <option value="arm64">arm64 (ARM)</option>
            </select>
          </FormField>
        </div>
        <details
          v-if="pools.find((p) => p.slug === joinForm.pool_slug)?.driver_type === 'k3s-knative'"
          class="rounded-md border px-3 py-2"
          style="border-color: var(--border-line)"
        >
          <summary class="text-xs font-medium cursor-pointer select-none" style="color: var(--text-secondary)">
            K3s 直连旁路覆盖（可选，默认走加密隧道无需填写）
          </summary>
          <div class="mt-3">
            <FormField label="直连 Ingress 地址（可选）" help="仅当 K3s 集群本身已有稳定直连 Ingress 入口时填写，留空自动走加密隧道。">
              <input v-model="joinForm.direct_ingress_url" class="deck-input font-mono-num" placeholder="留空默认走加密隧道" />
            </FormField>
          </div>
        </details>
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

    <!-- 自动更新策略配置弹框 -->
    <BaseModal
      :open="autoUpdateModalOpen"
      title="自动更新策略"
      subtitle="控制算力节点 Agent 与边缘网关的金丝雀顺序滚动更新行为"
      width="md"
      @close="autoUpdateModalOpen = false"
    >
      <div class="flex flex-col gap-3.5">
        <div
          v-if="hubClusterMode && hubClusterMessage"
          class="px-3 py-2 rounded-md border text-xs"
          :style="
            hubClusterReady
              ? 'border-color: rgba(16,185,129,0.35); background: rgba(16,185,129,0.08); color: var(--text-main)'
              : 'border-color: rgba(245,158,11,0.4); background: rgba(245,158,11,0.08); color: var(--text-main)'
          "
        >
          多 Hub 共识状态：{{ hubClusterMessage }}
        </div>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <label
            class="flex items-center gap-2 px-3 py-2.5 rounded-md border text-xs cursor-pointer"
            style="border-color: var(--border-line); background: var(--bg-subtle)"
          >
            <input v-model="autoUpdateForm.auto_update_agent" type="checkbox" />
            <span>算力节点 Agent 自动更新</span>
          </label>
          <label
            class="flex items-center gap-2 px-3 py-2.5 rounded-md border text-xs cursor-pointer"
            style="border-color: var(--border-line); background: var(--bg-subtle)"
          >
            <input v-model="autoUpdateForm.auto_update_gateway" type="checkbox" />
            <span>边缘网关自动更新</span>
          </label>
        </div>
        <label
          class="flex items-center gap-2 px-3 py-2.5 rounded-md border text-xs cursor-pointer"
          style="border-color: var(--border-line); background: var(--bg-subtle)"
        >
          <input v-model="autoUpdateForm.defer_single_replica_when_busy" type="checkbox" />
          <span>单副本组件有活跃长连接时延后自动更新</span>
        </label>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <FormField label="巡检间隔（分钟）" help="后台自动巡检间隔（2~1440 分钟，默认 10）；节点重连上报旧版本时也会在 15 秒防抖后自动聚合触发。">
            <input
              v-model.number="autoUpdateForm.check_interval_min"
              type="number"
              min="2"
              max="1440"
              class="deck-input font-mono-num"
            />
          </FormField>
          <FormField label="单台重连等待（秒）" help="单台重启后等待新版本重连的超时上限（20~300 秒，默认 90），超时自动熔断暂停后续批次。">
            <input
              v-model.number="autoUpdateForm.canary_wait_sec"
              type="number"
              min="20"
              max="300"
              class="deck-input font-mono-num"
            />
          </FormField>
        </div>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <FormField label="长连接排空上限（秒）" help="切流/摘流后等待活跃 WebSocket 长连接自然归零的上限（0~300 秒，默认 60）；无活跃连接时立即继续。">
            <input
              v-model.number="autoUpdateForm.long_conn_drain_timeout_sec"
              type="number"
              min="0"
              max="300"
              class="deck-input font-mono-num"
            />
          </FormField>
          <FormField label="网关摘流缓冲（秒）" help="多边缘网关滚动更新前标记 /health 返回 503 后，等待前置反代/LB 摘流的缓冲秒数（2~60 秒，默认 10）。">
            <input
              v-model.number="autoUpdateForm.gateway_pre_drain_sec"
              type="number"
              min="2"
              max="60"
              class="deck-input font-mono-num"
            />
          </FormField>
        </div>
        <FormField label="维护时间窗（可选）" help="仅限制后台自动更新生效时段，格式 HH:MM-HH:MM（如 03:00-06:00，支持跨午夜 23:00-04:00）；留空表示全天允许，手动点击更新不受限制。">
          <input
            v-model="autoUpdateForm.maintenance_window"
            class="deck-input font-mono-num"
            placeholder="例如 03:00-06:00（留空不限制）"
          />
        </FormField>
        <FormField label="Agent 镜像覆盖（可选）" help="留空则保留各节点原镜像仓库前缀（含加速源）。">
          <input
            v-model="autoUpdateForm.agent_image_override"
            class="deck-input font-mono-num"
            placeholder="留空按各节点原镜像自动拉取"
          />
        </FormField>
        <FormField label="边缘网关镜像覆盖（可选）" help="留空则保留各网关原镜像仓库前缀。">
          <input
            v-model="autoUpdateForm.gateway_image_override"
            class="deck-input font-mono-num"
            placeholder="留空按各网关原镜像自动拉取"
          />
        </FormField>
      </div>
      <template #footer>
        <button type="button" class="deck-btn" @click="autoUpdateModalOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="autoUpdateSaving" @click="saveAutoUpdateModal">
          {{ autoUpdateSaving ? '保存中...' : '保存策略' }}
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

    <ComputeNodeDrainModal
      :node="drainNodeTarget"
      :all-nodes="nodes"
      @close="drainNodeTarget = null"
      @done="() => loadData()"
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
