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

const joinManifestLabel = computed(() => {
  if (!issuedResult.value) return '';
  return issuedResult.value.driver_type === 'docker'
    ? 'Docker Compose 编排配置 (docker-compose.yml)'
    : 'Kubernetes 编排清单 (fndeck-agent.yaml)';
});

const joinManifestHint = computed(() => {
  if (!issuedResult.value) return '';
  return issuedResult.value.driver_type === 'docker'
    ? '接入令牌已签发（仅展示一次）。可直接粘贴到容器编排工具部署，或保存为 docker-compose.yml 后执行 docker compose up -d：'
    : '接入令牌已签发（仅展示一次）。可导入 K3s 编排平台部署，或保存为 fndeck-agent.yaml 后执行 kubectl apply -f fndeck-agent.yaml：';
});

const joinManifest = computed(() => {
  const r = issuedResult.value;
  if (!r) return '';
  const path = r.connect_path || '/agent/connect';
  const wsUrl = `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}${path}`;
  if (r.driver_type === 'docker') {
    const suffix = r.node_uid.slice(-6);
    // Docker 驱动需挂载 /var/lib/fndeck 同路径宿主机目录，确保宿主机 Docker 可将代码包绑定进函数容器
    return [
      `services:`,
      `  fndeck-agent:`,
      `    image: ayflying/fndeck-agent:latest`,
      `    container_name: fndeck-agent-${suffix}`,
      `    restart: unless-stopped`,
      `    network_mode: host`,
      `    volumes:`,
      `      - /var/run/docker.sock:/var/run/docker.sock`,
      `      - /var/lib/fndeck:/var/lib/fndeck`,
      `    environment:`,
      `      TZ: Asia/Shanghai`,
      `      FNDECK_DRIVER: "docker"`,
      `      FNDECK_HUB_WS_URL: "${wsUrl}"`,
      `      FNDECK_NODE_UID: "${r.node_uid}"`,
      `      FNDECK_AGENT_TOKEN: "${r.agent_token}"`,
      `      FNDECK_WORK_DIR: "/var/lib/fndeck"`,
    ].join('\n');
  }
  return [
    `apiVersion: v1`,
    `kind: Namespace`,
    `metadata:`,
    `  name: fndeck-system`,
    `---`,
    `apiVersion: v1`,
    `kind: ServiceAccount`,
    `metadata:`,
    `  name: fndeck-agent`,
    `  namespace: fndeck-system`,
    `---`,
    `apiVersion: rbac.authorization.k8s.io/v1`,
    `kind: ClusterRole`,
    `metadata:`,
    `  name: fndeck-agent-role`,
    `rules:`,
    `  - apiGroups: [""]`,
    `    resources: ["namespaces", "resourcequotas", "limitranges", "pods", "pods/log"]`,
    `    verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]`,
    `  - apiGroups: ["networking.k8s.io"]`,
    `    resources: ["networkpolicies"]`,
    `    verbs: ["get", "list", "create", "update", "patch"]`,
    `  - apiGroups: ["serving.knative.dev"]`,
    `    resources: ["services"]`,
    `    verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]`,
    `---`,
    `apiVersion: rbac.authorization.k8s.io/v1`,
    `kind: ClusterRoleBinding`,
    `metadata:`,
    `  name: fndeck-agent-binding`,
    `roleRef:`,
    `  apiGroup: rbac.authorization.k8s.io`,
    `  kind: ClusterRole`,
    `  name: fndeck-agent-role`,
    `subjects:`,
    `  - kind: ServiceAccount`,
    `    name: fndeck-agent`,
    `    namespace: fndeck-system`,
    `---`,
    `apiVersion: v1`,
    `kind: Secret`,
    `metadata:`,
    `  name: fndeck-agent-secret`,
    `  namespace: fndeck-system`,
    `type: Opaque`,
    `stringData:`,
    `  hub_ws_url: "${wsUrl}"`,
    `  node_uid: "${r.node_uid}"`,
    `  agent_token: "${r.agent_token}"`,
    `---`,
    `apiVersion: apps/v1`,
    `kind: Deployment`,
    `metadata:`,
    `  name: fndeck-agent`,
    `  namespace: fndeck-system`,
    `spec:`,
    `  replicas: 1`,
    `  selector:`,
    `    matchLabels:`,
    `      app: fndeck-agent`,
    `  template:`,
    `    metadata:`,
    `      labels:`,
    `        app: fndeck-agent`,
    `    spec:`,
    `      serviceAccountName: fndeck-agent`,
    `      containers:`,
    `        - name: agent`,
    `          image: ayflying/fndeck-agent:latest`,
    `          env:`,
    `            - name: FNDECK_DRIVER`,
    `              value: "k3s-knative"`,
    `            - name: FNDECK_HUB_WS_URL`,
    `              valueFrom:`,
    `                secretKeyRef:`,
    `                  name: fndeck-agent-secret`,
    `                  key: hub_ws_url`,
    `            - name: FNDECK_NODE_UID`,
    `              valueFrom:`,
    `                secretKeyRef:`,
    `                  name: fndeck-agent-secret`,
    `                  key: node_uid`,
    `            - name: FNDECK_AGENT_TOKEN`,
    `              valueFrom:`,
    `                secretKeyRef:`,
    `                  name: fndeck-agent-secret`,
    `                  key: agent_token`,
    `            - name: FNDECK_KOURIER_ADDR`,
    `              value: "kourier-internal.kourier-system.svc.cluster.local:80"`,
    `          resources:`,
    `            limits:`,
    `              cpu: "200m"`,
    `              memory: "128Mi"`,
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
    toast.success('已签发节点接入令牌，请复制编排配置部署');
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
          {{ joinManifestHint }}
        </p>
        <CopyBlock :label="joinManifestLabel" :content="joinManifest" />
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
          {{ issuing ? '签发中...' : '生成接入编排' }}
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
