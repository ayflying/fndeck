<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue';
import { Plus, RefreshCw, Terminal, Trash2 } from 'lucide-vue-next';
import type { NodeItem, NodePoolItem } from '@/types/api';
import { deleteNodeApi, issueBootstrapTokenApi, listNodesApi, upsertPoolApi } from '@/api/nodes';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';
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

// 签发接入命令弹框
const joinOpen = ref(false);
const issuing = ref(false);
const joinForm = reactive({
  pool_slug: '',
  name: '',
  arch: 'amd64',
  direct_ingress_url: '',
});
const issuedResult = ref<{
  node_uid: string;
  agent_token: string;
  driver_type: string;
  connect_path: string;
} | null>(null);

// 删除节点确认弹框
const deleteNodeTarget = ref<NodeItem | null>(null);
const deletingNode = ref(false);

const joinCommand = computed(() => {
  const r = issuedResult.value;
  if (!r) return '';
  const path = r.connect_path || '/agent/connect';
  const wsUrl = `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}${path}`;
  if (r.driver_type === 'docker') {
    return [
      `docker run -d --name fndeck-agent-${r.node_uid.slice(-6)} --restart unless-stopped \\`,
      `  --network host \\`,
      `  -v /var/run/docker.sock:/var/run/docker.sock \\`,
      `  -e FNDECK_HUB_WS_URL="${wsUrl}" \\`,
      `  -e FNDECK_AGENT_ID="${r.node_uid}" \\`,
      `  -e FNDECK_AGENT_TOKEN="${r.agent_token}" \\`,
      `  -e FNDECK_DRIVER="docker" \\`,
      `  ghcr.io/ayflying/fndeck-agent:latest`,
    ].join('\n');
  }
  return [
    `# 在目标 K3s 集群配置 Secret 并部署 server/manifest/deploy/k3s-agent.yaml`,
    `kubectl -n fndeck-system create secret generic fndeck-agent-credentials \\`,
    `  --from-literal=FNDECK_HUB_WS_URL="${wsUrl}" \\`,
    `  --from-literal=FNDECK_AGENT_ID="${r.node_uid}" \\`,
    `  --from-literal=FNDECK_AGENT_TOKEN="${r.agent_token}" \\`,
    `  --dry-run=client -o yaml | kubectl apply -f -`,
  ].join('\n');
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
  issuedResult.value = null;
  joinForm.name = '';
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
      direct_ingress_url: joinForm.direct_ingress_url.trim() || undefined,
    });
    toast.success('已签发节点接入令牌，请复制命令执行');
    await loadData();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '签发接入令牌失败');
  } finally {
    issuing.value = false;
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
        description="超管可点击右上角「接入新节点」签发令牌并一键运行 Agent 容器"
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
                <button
                  type="button"
                  class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                  title="移除节点"
                  @click="deleteNodeTarget = n"
                >
                  <Trash2 class="w-3.5 h-3.5" />
                </button>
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

    <!-- 接入新节点弹框 -->
    <BaseModal
      :open="joinOpen"
      title="签发 Agent 接入令牌"
      subtitle="节点 Agent 反向通过加密 WebSocket 隧道连接 Hub，无需暴露宿主机端口"
      width="lg"
      @close="joinOpen = false"
    >
      <div v-if="issuedResult" class="flex flex-col gap-3">
        <p class="text-xs" style="color: var(--ok)">
          接入令牌已签发（仅展示一次）。请在目标服务器执行以下命令启动 Agent：
        </p>
        <CopyBlock label="一键接入启动命令" :content="joinCommand" />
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
        <button type="button" class="deck-btn" @click="joinOpen = false">关闭</button>
        <button
          v-if="!issuedResult"
          type="button"
          class="deck-btn deck-btn-primary"
          :disabled="issuing"
          @click="issueJoinToken"
        >
          {{ issuing ? '签发中...' : '生成接入命令' }}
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
