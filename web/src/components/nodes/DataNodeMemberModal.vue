<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue';
import { Cpu, FileCode2, Link2, RefreshCw, Rocket } from 'lucide-vue-next';
import type { DataNodeItem, DataNodeMemberComposeRes, NodeItem } from '@/types/api';
import {
  generateDataNodeMemberComposeApi,
  joinDataNodeMemberApi,
  provisionDataNodeMemberApi,
} from '@/api/datapools';
import { listNodesApi } from '@/api/nodes';
import { useToast } from '@/composables/useToast';
import { buildNodeHostIPOptions } from '@/utils/nodeIps';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';
import CopyBlock from '@/components/ui/CopyBlock.vue';

const props = defineProps<{
  open: boolean;
  engineType: 'pg' | 'redis';
  /** 允许扩容的已有集群 / 主库候选列表 */
  candidates: DataNodeItem[];
  /** 预选中的集群 / 主库 ID */
  initialNodeId?: number | null;
  /** 可选：外部已加载的算力节点列表（未传时打开自动拉取） */
  computeNodes?: NodeItem[];
}>();

const emit = defineEmits<{
  close: [];
  joined: [];
}>();

const toast = useToast();
const deployWay = ref<'auto' | 'manual'>('auto');
const fetchedNodes = ref<NodeItem[]>([]);
const generating = ref(false);
const joining = ref(false);
const composeRes = ref<DataNodeMemberComposeRes | null>(null);

const form = reactive({
  targetNodeId: 0,
  agent_node_uid: '',
  host: '',
  port: 6380,
  sentinel_port: 26380,
  role: 'master' as 'master' | 'replica',
  image: '',
  max_memory_mb: 512,
  max_memory_policy: 'allkeys-lru',
  append_only: true,
  member_name: '',
  primary_repl_host: '',
});

const allComputeNodes = computed<NodeItem[]>(() =>
  props.computeNodes && props.computeNodes.length > 0 ? props.computeNodes : fetchedNodes.value,
);
const onlineDockerNodes = computed<NodeItem[]>(() =>
  allComputeNodes.value.filter((n) => n.driver_type === 'docker' && n.status === 'online'),
);

const selectedNode = computed(() => props.candidates.find((n) => n.id === form.targetNodeId) || null);
const selectedAgentNode = computed(
  () => onlineDockerNodes.value.find((n) => n.node_uid === form.agent_node_uid) || null,
);
const hostIPOptions = computed(() => buildNodeHostIPOptions(selectedAgentNode.value));

// 若主库本身由某台在线算力节点托管，自动带出主库宿主机的候选内网 IP，方便一键填入“主库复制内网 IP”
const primaryReplIPOptions = computed(() => {
  if (props.engineType !== 'pg' || !selectedNode.value) return [];
  const writerMeta = (selectedNode.value.managed_members || []).find((m) => m.role === 'writer');
  if (!writerMeta?.agent_node_uid) return [];
  const primaryAgent = onlineDockerNodes.value.find((n) => n.node_uid === writerMeta.agent_node_uid);
  return buildNodeHostIPOptions(primaryAgent).filter((opt) => opt.ip !== writerMeta.host);
});
const isRedisSentinel = computed(() => props.engineType === 'redis' && selectedNode.value?.mode === 'sentinel');
const isRedisCluster = computed(() => props.engineType === 'redis' && selectedNode.value?.mode === 'cluster');

const modalTitle = computed(() => {
  const name = selectedNode.value?.name;
  if (props.engineType === 'pg') {
    return name ? `向 ${name} 添加只读从库` : '添加 PostgreSQL 只读从库';
  }
  return name ? `向 ${name} 添加集群成员` : '添加 Redis 集群成员';
});

function pickDefaultAgentNode() {
  const first = onlineDockerNodes.value[0];
  if (first) {
    form.agent_node_uid = first.node_uid;
    // 自动托管模式默认留空，由 Hub 从节点上报的多 IP 池自动优选
    form.host = '';
    deployWay.value = 'auto';
  } else {
    form.agent_node_uid = '';
    deployWay.value = 'manual';
  }
}

async function ensureComputeNodesLoaded() {
  if (props.computeNodes && props.computeNodes.length > 0) return;
  try {
    const res = await listNodesApi();
    fetchedNodes.value = res.nodes || [];
  } catch {
    // 忽略加载失败，保留手动编排可用
  }
}

function resetDefaultsForTarget(nodeId: number) {
  form.targetNodeId = nodeId;
  form.port = props.engineType === 'pg' ? 5436 : 6380;
  form.sentinel_port = 26380;
  form.role = props.engineType === 'pg' ? 'replica' : 'master';
  form.image = '';
  form.max_memory_mb = 512;
  form.max_memory_policy = 'allkeys-lru';
  form.append_only = true;
  form.member_name = '';
  form.primary_repl_host = '';
  composeRes.value = null;
}

watch(
  () => [props.open, props.initialNodeId, props.candidates] as const,
  async ([isOpen, initId, list]) => {
    if (!isOpen) return;
    const preferred = (initId && list.some((n) => n.id === initId) ? initId : list[0]?.id) || 0;
    resetDefaultsForTarget(preferred);
    await ensureComputeNodesLoaded();
    pickDefaultAgentNode();
  },
  { immediate: true },
);

watch(
  () => form.agent_node_uid,
  () => {
    if (deployWay.value !== 'auto') return;
    form.host = '';
  },
);

let autoRefreshTimer: number | null = null;

watch(
  () => [
    deployWay.value,
    form.targetNodeId,
    form.host,
    form.port,
    form.sentinel_port,
    form.role,
    form.max_memory_mb,
    form.member_name,
    form.primary_repl_host,
  ],
  () => {
    if (!props.open || deployWay.value !== 'manual') return;
    if (autoRefreshTimer) {
      window.clearTimeout(autoRefreshTimer);
      autoRefreshTimer = null;
    }
    if (!form.targetNodeId || !form.host.trim()) {
      composeRes.value = null;
      return;
    }
    autoRefreshTimer = window.setTimeout(() => {
      void handleGenerateCompose(true);
    }, 350);
  },
);

async function handleGenerateCompose(silent = false) {
  if (!form.targetNodeId) {
    if (!silent) toast.error('请先选择要加入的目标集群');
    return;
  }
  if (!form.host.trim()) {
    if (!silent) toast.error('请先填写新成员所在服务器的局域网或公网 IP');
    return;
  }
  generating.value = true;
  try {
    composeRes.value = await generateDataNodeMemberComposeApi(form.targetNodeId, {
      host: form.host.trim(),
      port: Number(form.port) || undefined,
      sentinel_port: isRedisSentinel.value ? Number(form.sentinel_port) || 26380 : undefined,
      role: isRedisCluster.value ? form.role : undefined,
      max_memory_mb: props.engineType === 'redis' ? Number(form.max_memory_mb) || 512 : undefined,
      member_name: form.member_name.trim() || undefined,
      primary_repl_host: props.engineType === 'pg' ? form.primary_repl_host.trim() || undefined : undefined,
    });
    if (!silent) {
      toast.success('已自动复用原集群配置并生成成员编排');
    }
  } catch (err) {
    if (!silent) {
      toast.error(err instanceof Error ? err.message : '生成成员编排失败');
    }
  } finally {
    generating.value = false;
  }
}

async function handleProvisionAuto() {
  if (!form.targetNodeId) {
    toast.error('请先选择目标集群');
    return;
  }
  if (!form.agent_node_uid) {
    toast.error('请选择一台在线的 Docker 算力节点');
    return;
  }
  joining.value = true;
  try {
    const res = await provisionDataNodeMemberApi(form.targetNodeId, {
      agent_node_uid: form.agent_node_uid,
      host: form.host.trim() || undefined,
      port: Number(form.port),
      sentinel_port: isRedisSentinel.value ? Number(form.sentinel_port) || 26380 : undefined,
      role: isRedisCluster.value ? form.role : undefined,
      image: form.image.trim() || undefined,
      max_memory_mb: props.engineType === 'redis' ? Number(form.max_memory_mb) || 512 : undefined,
      max_memory_policy: props.engineType === 'redis' ? form.max_memory_policy : undefined,
      append_only: props.engineType === 'redis' ? form.append_only : undefined,
      member_name: form.member_name.trim() || undefined,
      primary_repl_host: props.engineType === 'pg' ? form.primary_repl_host.trim() || undefined : undefined,
    });
    toast.success(res.message || '已提交后台扩容任务，可在列表查看实时进度与日志');
    emit('joined');
    emit('close');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '算力节点自动扩容失败');
  } finally {
    joining.value = false;
  }
}

async function handleJoinMember() {
  if (!form.targetNodeId) {
    toast.error('请先选择要加入的目标集群');
    return;
  }
  if (!form.host.trim()) {
    toast.error('请填写新成员所在服务器的 IP');
    return;
  }
  joining.value = true;
  try {
    const res = await joinDataNodeMemberApi(form.targetNodeId, {
      host: form.host.trim(),
      port: Number(form.port),
      sentinel_port: isRedisSentinel.value ? Number(form.sentinel_port) || 26380 : undefined,
      role: isRedisCluster.value ? form.role : undefined,
    });
    toast.success(res.message || '新成员已自动并入集群');
    emit('joined');
    emit('close');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '探测并并入集群失败');
  } finally {
    joining.value = false;
  }
}
</script>

<template>
  <BaseModal
    :open="open"
    :title="modalTitle"
    subtitle="支持通过在线算力节点一键自动部署（托管，支持在线改参数）或手动复制 Compose 编排接入"
    width="lg"
    @close="emit('close')"
  >
    <div class="flex flex-col gap-3.5">
      <!-- 目标集群摘要 -->
      <div
        v-if="selectedNode"
        class="rounded-md border px-3 py-2 text-xs flex flex-wrap items-center justify-between gap-2"
        style="border-color: var(--border-line); background: var(--bg-subtle); color: var(--text-secondary)"
      >
        <span>
          目标{{ engineType === 'pg' ? '主库' : '集群' }}：<b style="color: var(--text-primary)">{{ selectedNode.name }}</b>
          （{{ selectedNode.pool_slug }} · {{ selectedNode.mode }}）
        </span>
        <span>
          当前入口：<code class="font-mono-num">{{ selectedNode.endpoint_preview }}</code>
        </span>
        <span v-if="selectedNode.read_endpoint_preview" style="color: var(--ok)">
          当前从库：<code class="font-mono-num">{{ selectedNode.read_endpoint_preview }}</code>
        </span>
        <span v-else-if="selectedNode.master_name" class="font-mono-num">
          Master: {{ selectedNode.master_name }}
        </span>
      </div>

      <!-- 添加方式切换：算力自动部署 vs 手动编排 -->
      <div
        class="grid grid-cols-2 gap-2 p-1 rounded-lg border"
        style="border-color: var(--border-line); background: var(--bg-subtle)"
      >
        <button
          type="button"
          class="flex items-center justify-center gap-1.5 py-2 px-3 rounded-md text-xs font-medium cursor-pointer transition-colors"
          :style="
            deployWay === 'auto'
              ? { background: 'var(--bg-surface)', color: 'var(--accent)', boxShadow: '0 1px 2px rgba(0,0,0,0.06)' }
              : { color: 'var(--text-secondary)' }
          "
          @click="deployWay = 'auto'"
        >
          <Cpu class="w-3.5 h-3.5" />
          <span>算力节点自动部署（托管）</span>
        </button>
        <button
          type="button"
          class="flex items-center justify-center gap-1.5 py-2 px-3 rounded-md text-xs font-medium cursor-pointer transition-colors"
          :style="
            deployWay === 'manual'
              ? { background: 'var(--bg-surface)', color: 'var(--accent)', boxShadow: '0 1px 2px rgba(0,0,0,0.06)' }
              : { color: 'var(--text-secondary)' }
          "
          @click="deployWay = 'manual'"
        >
          <FileCode2 class="w-3.5 h-3.5" />
          <span>手动粘贴 Compose 编排</span>
        </button>
      </div>

      <!-- 方式 A：算力节点自动部署（仅需选节点与端口，IP 由 Hub 自动优选） -->
      <template v-if="deployWay === 'auto'">
        <div
          v-if="onlineDockerNodes.length === 0"
          class="rounded-md border px-3 py-2.5 text-xs"
          style="border-color: var(--border-line); background: var(--bg-subtle); color: var(--text-muted)"
        >
          当前没有在线的 Docker 算力节点可用于自动托管部署；请先在「算力节点」页接入节点，或切换到右侧「手动粘贴 Compose 编排」。
        </div>
        <div v-else class="grid grid-cols-1 sm:grid-cols-3 gap-3">
          <FormField
            label="选择目标算力节点"
            required
            help="仅需选择承载节点，Hub 会自动从该节点上报的多 IP 池中优选互通地址；PG 主从同局域网时自动走内网高速复制。"
          >
            <select v-model="form.agent_node_uid" class="deck-select">
              <option v-for="cn in onlineDockerNodes" :key="cn.node_uid" :value="cn.node_uid">
                {{ cn.name }}（{{ cn.pool_slug }}）
              </option>
            </select>
          </FormField>
          <FormField :label="engineType === 'pg' ? '从库映射端口' : 'Redis 数据端口'" required>
            <input v-model.number="form.port" type="number" class="deck-input font-mono-num" />
          </FormField>
          <FormField v-if="isRedisSentinel" label="哨兵映射端口" required help="默认 26380">
            <input v-model.number="form.sentinel_port" type="number" class="deck-input font-mono-num" />
          </FormField>
          <FormField v-else-if="isRedisCluster" label="加入角色" help="前 3 个节点选主分片，第 4 个起可挂载从副本">
            <select v-model="form.role" class="deck-select">
              <option value="master">主分片 (master)</option>
              <option value="replica">从副本 (replica)</option>
            </select>
          </FormField>
        </div>
      </template>

      <!-- 方式 B（手动模式）：成员接入 IP 与端口参数 -->
      <div v-else class="grid grid-cols-1 sm:grid-cols-3 gap-3">
        <FormField
          label="新成员接入 IP"
          required
          help="请填写 Hub 与原集群各节点都能直连的组网/内网 IP；Redis 集群会同时将其写入 announce-ip（不要填 127.0.0.1）。"
        >
          <input v-model="form.host" class="deck-input font-mono-num" placeholder="例如 192.168.50.243" />
        </FormField>
        <FormField :label="engineType === 'pg' ? '从库映射端口' : 'Redis 数据端口'" required>
          <input v-model.number="form.port" type="number" class="deck-input font-mono-num" />
        </FormField>
        <FormField v-if="isRedisSentinel" label="哨兵映射端口" required help="默认 26380">
          <input v-model.number="form.sentinel_port" type="number" class="deck-input font-mono-num" />
        </FormField>
        <FormField v-else-if="isRedisCluster" label="加入角色" help="前 3 个节点选主分片，第 4 个起可挂载从副本">
          <select v-model="form.role" class="deck-select">
            <option value="master">主分片 (master)</option>
            <option value="replica">从副本 (replica)</option>
          </select>
        </FormField>
      </div>

      <!-- Redis 扩展参数 -->
      <div v-if="engineType === 'redis'" class="grid grid-cols-1 sm:grid-cols-3 gap-3">
        <FormField label="内存上限 (MB)">
          <input v-model.number="form.max_memory_mb" type="number" min="64" class="deck-input font-mono-num" />
        </FormField>
        <FormField v-if="deployWay === 'auto'" label="内存淘汰策略">
          <select v-model="form.max_memory_policy" class="deck-select">
            <option value="allkeys-lru">allkeys-lru（推荐）</option>
            <option value="volatile-lru">volatile-lru</option>
            <option value="allkeys-lfu">allkeys-lfu</option>
            <option value="noeviction">noeviction</option>
          </select>
        </FormField>
        <FormField v-if="deployWay === 'auto'" label="AOF 持久化">
          <label class="flex items-center gap-2 text-xs h-9 cursor-pointer">
            <input v-model="form.append_only" type="checkbox" />
            <span>{{ form.append_only ? '已开启 AOF' : '关闭 AOF' }}</span>
          </label>
        </FormField>
      </div>

      <!-- 高级覆盖项（默认折叠，正常无需填写任何 IP） -->
      <details class="rounded-md border px-3 py-2" style="border-color: var(--border-line)">
        <summary class="text-xs font-medium cursor-pointer select-none" style="color: var(--text-secondary)">
          高级覆盖选项（可选，默认自动优选同网/组网 IP 与命名）
        </summary>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3 mt-3">
          <FormField
            v-if="deployWay === 'auto'"
            label="手动指定成员接入 IP（可选）"
            help="留空时由 Hub 自动从目标算力节点上报的多 IP 池优选全网互通地址。"
          >
            <input v-model="form.host" class="deck-input font-mono-num" placeholder="留空自动优选" />
            <div v-if="hostIPOptions.length > 0" class="flex flex-wrap gap-1.5 mt-1.5">
              <button
                v-for="opt in hostIPOptions"
                :key="opt.ip"
                type="button"
                class="px-2 py-0.5 rounded text-[11px] font-mono-num border cursor-pointer transition-colors"
                :style="
                  form.host.trim() === opt.ip
                    ? 'border-color: var(--accent); color: var(--accent); background: color-mix(in srgb, var(--accent) 10%, transparent)'
                    : 'border-color: var(--border-line); color: var(--text-muted); background: var(--bg-subtle)'
                "
                @click="form.host = form.host.trim() === opt.ip ? '' : opt.ip"
              >
                {{ opt.ip }} ({{ opt.tag }})
              </button>
            </div>
          </FormField>
          <FormField
            v-if="engineType === 'pg'"
            label="主库复制内网 IP（可选）"
            help="同局域网托管主从已自动优选内网 IP；仅特殊跨网路由时需要手动指定。"
          >
            <input
              v-model="form.primary_repl_host"
              class="deck-input font-mono-num"
              placeholder="留空自动优选"
            />
            <div v-if="primaryReplIPOptions.length > 0" class="flex flex-wrap gap-1.5 mt-1.5">
              <button
                v-for="opt in primaryReplIPOptions"
                :key="opt.ip"
                type="button"
                class="px-2 py-0.5 rounded text-[11px] font-mono-num border cursor-pointer transition-colors"
                :style="
                  form.primary_repl_host.trim() === opt.ip
                    ? 'border-color: var(--accent); color: var(--accent); background: color-mix(in srgb, var(--accent) 10%, transparent)'
                    : 'border-color: var(--border-line); color: var(--text-muted); background: var(--bg-subtle)'
                "
                @click="form.primary_repl_host = form.primary_repl_host.trim() === opt.ip ? '' : opt.ip"
              >
                主库 {{ opt.ip }} ({{ opt.tag }})
              </button>
            </div>
          </FormField>
          <FormField label="容器名后缀（可选）">
            <input v-model="form.member_name" class="deck-input font-mono-num" placeholder="留空自动命名" />
          </FormField>
        </div>
      </details>

      <!-- 手动模式：Compose 编排区 -->
      <template v-if="deployWay === 'manual'">
        <div class="flex items-center justify-between gap-2 pt-1">
          <span class="text-xs" style="color: var(--text-muted)">
            第 1 步：点右侧按钮自动复用原集群密码生成编排；贴到新机器启动后，再点右下角「测试并并入集群」。
          </span>
          <button
            type="button"
            class="deck-btn shrink-0"
            :disabled="generating || !form.targetNodeId"
            @click="handleGenerateCompose(false)"
          >
            <RefreshCw v-if="generating" class="w-3.5 h-3.5 animate-spin" />
            <FileCode2 v-else class="w-3.5 h-3.5" />
            {{ generating ? '生成中...' : composeRes ? '重新生成编排' : '生成新成员编排' }}
          </button>
        </div>

        <template v-if="composeRes">
          <CopyBlock :label="composeRes.label" :content="composeRes.compose_yaml" />
          <p class="text-[11px] leading-relaxed" style="color: var(--text-muted)">
            {{ composeRes.summary }}（预览地址：<code class="font-mono-num">{{ composeRes.preview_addr }}</code>）
          </p>
        </template>
      </template>

      <p v-else class="text-[11px] leading-relaxed" style="color: var(--text-muted)">
        提示：点击下方按钮后，Hub 会复用原集群统一密码自动在所选算力节点创建容器与独立持久化卷，等待流复制/集群握手就绪后自动并入（首次拉取镜像可能耗时 15~45 秒）。
      </p>
    </div>

    <template #footer>
      <button type="button" class="deck-btn" :disabled="joining" @click="emit('close')">取消</button>
      <button
        v-if="deployWay === 'auto'"
        type="button"
        class="deck-btn deck-btn-primary"
        :disabled="joining || !form.targetNodeId || onlineDockerNodes.length === 0"
        @click="handleProvisionAuto"
      >
        <Rocket class="w-3.5 h-3.5" />
        {{ joining ? '正在提交扩容任务...' : '一键自动部署并并入集群' }}
      </button>
      <button
        v-else
        type="button"
        class="deck-btn deck-btn-primary"
        :disabled="joining || !form.targetNodeId"
        @click="handleJoinMember"
      >
        <Link2 class="w-3.5 h-3.5" />
        {{ joining ? '探测并并入中...' : '测试并并入集群' }}
      </button>
    </template>
  </BaseModal>
</template>
