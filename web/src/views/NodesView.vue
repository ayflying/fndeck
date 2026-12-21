<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue';
import { KeyRound, Pencil, Plus, RefreshCw, RotateCcw, Terminal, Trash2 } from 'lucide-vue-next';
import type { NodeItem, NodePoolItem } from '@/types/api';
import {
  deleteNodeApi,
  getNodeBootstrapTokenApi,
  issueBootstrapTokenApi,
  listNodesApi,
  updateNodeApi,
  upsertPoolApi,
  type BootstrapTokenResult,
} from '@/api/nodes';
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

const { currentWorkspace, isSuperAdmin } = useSession();
const toast = useToast();

const pools = ref<NodePoolItem[]>([]);
const nodes = ref<NodeItem[]>([]);
const loading = ref(false);

// 新建/编辑节点池弹框
const poolOpen = ref(false);
const savingPool = ref(false);
const poolForm = reactive({
  slug: '',
  name: '',
  driver_type: 'k3s-knative',
  visibility: 'public',
});

// 签发 / 再次查看接入编排弹框
const joinOpen = ref(false);
const issuing = ref(false);
const viewingNode = ref<NodeItem | null>(null);
const loadingToken = ref(false);
const joinForm = reactive({
  pool_slug: '',
  name: '',
  arch: 'amd64',
  direct_ingress_url: '',
});
const issuedResult = ref<BootstrapTokenResult | null>(null);

// 编辑已有节点配置弹框
const editNodeOpen = ref(false);
const savingNode = ref(false);
const editingNode = ref<NodeItem | null>(null);
const editNodeForm = reactive({
  pool_slug: '',
  name: '',
  arch: '',
  direct_ingress_url: '',
});

// 删除节点确认弹框
const deleteNodeTarget = ref<NodeItem | null>(null);
const deletingNode = ref(false);

/** 节点尚未首次成功接入（无历史心跳且不在线），允许再次查看连接令牌与编排 */
function isPendingNode(n: NodeItem) {
  return !n.last_heartbeat_at && n.status !== 'online';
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
    const res = await listNodesApi(currentWorkspace.value);
    pools.value = res.pools || [];
    nodes.value = res.nodes || [];
    if (!joinForm.pool_slug && pools.value.length > 0) {
      joinForm.pool_slug = pools.value[0].slug;
    }
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载节点数据失败');
  } finally {
    loading.value = false;
  }
}

function openPoolModal(p?: NodePoolItem) {
  if (p) {
    poolForm.slug = p.slug;
    poolForm.name = p.name;
    poolForm.driver_type = p.driver_type;
    poolForm.visibility = p.visibility;
  } else {
    poolForm.slug = '';
    poolForm.name = '';
    poolForm.driver_type = 'k3s-knative';
    poolForm.visibility = 'public';
  }
  poolOpen.value = true;
}

async function savePool() {
  savingPool.value = true;
  try {
    await upsertPoolApi({
      slug: poolForm.slug.trim(),
      name: poolForm.name.trim(),
      driver_type: poolForm.driver_type,
      visibility: poolForm.visibility,
    });
    toast.success('节点池已保存');
    poolOpen.value = false;
    await loadData();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存节点池失败');
  } finally {
    savingPool.value = false;
  }
}

function openJoinModal() {
  viewingNode.value = null;
  issuedResult.value = null;
  joinForm.name = '';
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
      :subtitle="`共 ${pools.length} 个节点池 · ${nodes.length} 台纳管节点`"
    >
      <template #actions>
        <button type="button" class="deck-btn" :disabled="loading" @click="loadData">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
        <template v-if="isSuperAdmin">
          <button type="button" class="deck-btn" @click="openPoolModal()">
            <Plus class="w-3.5 h-3.5" />
            新建节点池
          </button>
          <button type="button" class="deck-btn deck-btn-primary" @click="openJoinModal">
            <Terminal class="w-3.5 h-3.5" />
            接入新节点
          </button>
        </template>
      </template>
    </PageHeader>

    <!-- 节点池卡片行（全屏网格） -->
    <section class="w-full grid grid-cols-1 md:grid-cols-2 xl:grid-cols-4 gap-3.5">
      <div v-for="p in pools" :key="p.id" class="deck-panel p-4 flex flex-col gap-2">
        <div class="flex items-start justify-between gap-2">
          <div class="min-w-0">
            <div class="font-semibold text-sm truncate">{{ p.name }}</div>
            <div class="text-xs font-mono-num" style="color: var(--text-muted)">{{ p.slug }}</div>
          </div>
          <StatusBadge :value="p.driver_type" />
        </div>
        <div class="flex items-center justify-between text-xs pt-2 border-t" style="border-color: var(--border-line)">
          <StatusBadge :value="p.visibility" />
          <span class="font-mono-num" style="color: var(--text-secondary)">
            在线 <b>{{ p.online_nodes }}</b> / {{ p.total_nodes }}
          </span>
        </div>
        <div v-if="isSuperAdmin" class="flex justify-end pt-1">
          <button type="button" class="deck-btn deck-btn-sm" @click="openPoolModal(p)">编辑池</button>
        </div>
      </div>
    </section>

    <!-- 节点列表 -->
    <div class="deck-panel overflow-hidden">
      <div class="px-4 py-3 border-b" style="border-color: var(--border-line)">
        <h2 class="text-sm font-semibold">已接入计算节点</h2>
      </div>
      <EmptyState
        v-if="!loading && nodes.length === 0"
        title="暂未接入任何计算节点"
        description="超管可点击右上角「接入新节点」签发令牌并复制编排配置部署 Agent"
      />
      <div v-else class="deck-table-wrap">
        <table class="deck-table">
          <thead>
            <tr>
              <th>节点名称</th>
              <th>节点 UID</th>
              <th>所属节点池</th>
              <th>驱动类型</th>
              <th>架构</th>
              <th>状态</th>
              <th>最近心跳</th>
              <th v-if="isSuperAdmin">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="n in nodes" :key="n.id">
              <td class="font-medium">{{ n.name }}</td>
              <td class="font-mono-num text-xs" style="color: var(--text-muted)">{{ n.node_uid }}</td>
              <td class="font-mono-num text-xs">{{ n.pool_slug }}</td>
              <td><StatusBadge :value="n.driver_type" /></td>
              <td class="font-mono-num text-xs">{{ n.arch || '-' }}</td>
              <td><StatusBadge :value="n.status" /></td>
              <td class="font-mono-num text-xs" style="color: var(--text-muted)">
                {{ n.last_heartbeat_at ? n.last_heartbeat_at.slice(0, 19).replace('T', ' ') : '-' }}
              </td>
              <td v-if="isSuperAdmin">
                <div class="inline-flex items-center gap-1.5">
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
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- 新建/编辑节点池弹框 -->
    <BaseModal :open="poolOpen" title="创建 / 编辑节点池" width="sm" @close="poolOpen = false">
      <div class="flex flex-col gap-3.5">
        <FormField label="节点池标识 (slug)" required>
          <input v-model="poolForm.slug" class="deck-input font-mono-num" placeholder="k3s-pool" />
        </FormField>
        <FormField label="显示名称" required>
          <input v-model="poolForm.name" class="deck-input" placeholder="公共 K3s 弹性池" />
        </FormField>
        <FormField label="底层驱动类型" required>
          <select v-model="poolForm.driver_type" class="deck-select">
            <option value="k3s-knative">K3s + Knative（0→N 自动扩容）</option>
            <option value="docker">纯 Docker（0↔1 按需唤醒/休眠）</option>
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
      <template #footer>
        <button type="button" class="deck-btn" @click="poolOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="savingPool" @click="savePool">
          {{ savingPool ? '保存中...' : '保存节点池' }}
        </button>
      </template>
    </BaseModal>

    <!-- 接入新节点 / 查看待接入节点编排弹框 -->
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
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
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
