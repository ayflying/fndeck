<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue';
import { SlidersHorizontal } from 'lucide-vue-next';
import type { DataNodeItem, ManagedMemberMeta, NodeItem } from '@/types/api';
import { updateManagedDataNodeApi } from '@/api/datapools';
import { listNodesApi } from '@/api/nodes';
import { useToast } from '@/composables/useToast';
import { buildNodeHostIPOptions } from '@/utils/nodeIps';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';

const props = defineProps<{
  open: boolean;
  node: DataNodeItem | null;
  /** 可选：预设仅修改指定成员地址 */
  initialTargetAddr?: string;
  /** 可选：外部已加载的算力节点列表（未传时打开自动拉取，用于候选 IP 快捷点选） */
  computeNodes?: NodeItem[];
}>();

const emit = defineEmits<{
  close: [];
  updated: [];
}>();

const toast = useToast();
const saving = ref(false);
const fetchedNodes = ref<NodeItem[]>([]);

const form = reactive({
  target_addr: '',
  mode: 'standalone',
  host: '',
  port: 6380,
  sentinel_port: 26380,
  master_name: 'mymaster',
  image: '',
  max_connections: 200,
  shared_buffers: '128MB',
  max_memory_mb: 512,
  max_memory_policy: 'allkeys-lru',
  append_only: true,
});

const engineType = computed<'pg' | 'redis'>(() => (props.node?.engine_type === 'redis' ? 'redis' : 'pg'));
const managedMembers = computed<ManagedMemberMeta[]>(() => props.node?.managed_members || []);

const activeMemberMeta = computed<ManagedMemberMeta | null>(() => {
  const list = managedMembers.value;
  if (list.length === 0) return null;
  if (form.target_addr) {
    return list.find((m) => m.addr === form.target_addr) || list[0];
  }
  return list[0];
});

const allComputeNodes = computed<NodeItem[]>(() =>
  props.computeNodes && props.computeNodes.length > 0 ? props.computeNodes : fetchedNodes.value,
);
const activeAgentNode = computed<NodeItem | null>(() => {
  const uid = activeMemberMeta.value?.agent_node_uid;
  if (!uid) return null;
  return allComputeNodes.value.find((n) => n.node_uid === uid) || null;
});
const hostIPOptions = computed(() => buildNodeHostIPOptions(activeAgentNode.value));

const modeOptions = computed(() => {
  if (engineType.value === 'pg') {
    return [
      { value: 'standalone', label: '单机模式 (standalone)' },
      { value: 'primary_replica', label: '主从读写分离 (primary_replica)' },
    ];
  }
  return [
    { value: 'standalone', label: '单机模式 (standalone)' },
    { value: 'sentinel', label: '哨兵高可用 (sentinel)' },
    { value: 'cluster', label: '分片集群 (cluster)' },
  ];
});

const canChangeMode = computed(() => managedMembers.value.length <= 1);
const isModeChanging = computed(() => !!props.node && form.mode !== props.node.mode);
const isSingleMemberScope = computed(() => managedMembers.value.length === 1 || !!form.target_addr);

function syncFromMember(meta: ManagedMemberMeta | null) {
  if (!props.node) return;
  form.mode = props.node.mode || 'standalone';
  form.master_name = props.node.master_name || 'mymaster';
  if (meta) {
    form.host = meta.host || '';
    form.port = meta.port || (engineType.value === 'pg' ? 5435 : 6380);
    form.sentinel_port = meta.sentinel_port || 26380;
    form.image = meta.image || (engineType.value === 'pg' ? 'postgres:19-alpine' : 'redis:8-alpine');
    form.max_connections = meta.max_connections || 200;
    form.shared_buffers = meta.shared_buffers || '128MB';
    form.max_memory_mb = meta.max_memory_mb || 512;
    form.max_memory_policy = meta.max_memory_policy || 'allkeys-lru';
    form.append_only = meta.append_only ?? true;
  } else {
    form.host = '';
    form.port = engineType.value === 'pg' ? 5435 : 6380;
    form.sentinel_port = 26380;
    form.image = engineType.value === 'pg' ? 'postgres:19-alpine' : 'redis:8-alpine';
    form.max_connections = 200;
    form.shared_buffers = '128MB';
    form.max_memory_mb = 512;
    form.max_memory_policy = 'allkeys-lru';
    form.append_only = true;
  }
}

watch(
  () => [props.open, props.node?.id, props.initialTargetAddr] as const,
  async ([isOpen]) => {
    if (!isOpen || !props.node) return;
    form.target_addr = props.initialTargetAddr || (managedMembers.value.length === 1 ? managedMembers.value[0].addr : '');
    syncFromMember(activeMemberMeta.value);
    if ((!props.computeNodes || props.computeNodes.length === 0) && fetchedNodes.value.length === 0) {
      try {
        const res = await listNodesApi();
        fetchedNodes.value = res.nodes || [];
      } catch {
        // 忽略算力节点列表拉取失败，仍支持手填 IP
      }
    }
  },
  { immediate: true },
);

watch(
  () => form.target_addr,
  () => {
    if (!props.open) return;
    syncFromMember(activeMemberMeta.value);
  },
);

async function handleSave() {
  if (!props.node) return;
  saving.value = true;
  try {
    const res = await updateManagedDataNodeApi(props.node.id, {
      target_addr: form.target_addr || undefined,
      mode: canChangeMode.value ? form.mode : undefined,
      host: isSingleMemberScope.value ? form.host.trim() || undefined : undefined,
      port: isSingleMemberScope.value ? Number(form.port) || undefined : undefined,
      sentinel_port:
        engineType.value === 'redis' && form.mode === 'sentinel'
          ? Number(form.sentinel_port) || 26380
          : undefined,
      master_name:
        engineType.value === 'redis' && form.mode === 'sentinel'
          ? form.master_name.trim() || 'mymaster'
          : undefined,
      image: form.image.trim() || undefined,
      max_connections: engineType.value === 'pg' ? Number(form.max_connections) || undefined : undefined,
      shared_buffers: engineType.value === 'pg' ? form.shared_buffers.trim() || undefined : undefined,
      max_memory_mb: engineType.value === 'redis' ? Number(form.max_memory_mb) || undefined : undefined,
      max_memory_policy: engineType.value === 'redis' ? form.max_memory_policy || undefined : undefined,
      append_only: engineType.value === 'redis' ? form.append_only : undefined,
    });
    toast.success(res.message || '托管节点参数与模式已更新');
    emit('updated');
    emit('close');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '更新托管节点参数失败');
  } finally {
    saving.value = false;
  }
}
</script>

<template>
  <BaseModal
    :open="open"
    :title="node ? `修改托管参数与模式：${node.name}` : '修改托管参数与模式'"
    subtitle="算力节点自动托管的容器支持在线修改运行参数与切换单机/集群模式，全程保留持久化数据卷不丢数据"
    width="lg"
    @close="emit('close')"
  >
    <div v-if="node" class="flex flex-col gap-3.5">
      <!-- 作用范围（多成员托管时可选全部或单节点） -->
      <div v-if="managedMembers.length > 1" class="grid grid-cols-1 sm:grid-cols-2 gap-3">
        <FormField label="修改作用范围" hint="修改单个成员时可单独调整该成员端口">
          <select v-model="form.target_addr" class="deck-select">
            <option value="">全部 {{ managedMembers.length }} 个托管成员</option>
            <option v-for="m in managedMembers" :key="m.addr" :value="m.addr">
              仅 {{ m.addr }}（{{ m.agent_node_name || m.agent_node_uid }}）
            </option>
          </select>
        </FormField>
        <FormField label="承载容器信息">
          <div
            class="deck-input font-mono-num text-xs flex items-center"
            style="background: var(--bg-subtle); color: var(--text-secondary)"
          >
            {{ activeMemberMeta ? `${activeMemberMeta.agent_node_name || activeMemberMeta.agent_node_uid} · ${activeMemberMeta.container_name}` : '-' }}
          </div>
        </FormField>
      </div>

      <div
        v-else-if="activeMemberMeta"
        class="rounded-md border px-3 py-2 text-xs flex flex-wrap items-center justify-between gap-2"
        style="border-color: var(--border-line); background: var(--bg-subtle); color: var(--text-secondary)"
      >
        <span>
          托管算力节点：<b style="color: var(--text-primary)">{{ activeMemberMeta.agent_node_name || activeMemberMeta.agent_node_uid }}</b>
        </span>
        <span class="font-mono-num">容器：{{ activeMemberMeta.container_name }}</span>
        <span class="font-mono-num">数据卷：{{ activeMemberMeta.volume_name }}</span>
      </div>

      <!-- 部署模式与端口 -->
      <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
        <FormField
          label="部署形态 / 运行模式"
          :help="
            canChangeMode
              ? '支持单机与集群模式在线互切（保留原数据卷原地重建）。'
              : '当前集群有多个成员，切换模式前请先移除多余成员缩容至单节点。'
          "
        >
          <select v-model="form.mode" class="deck-select" :disabled="!canChangeMode">
            <option v-for="opt in modeOptions" :key="opt.value" :value="opt.value">{{ opt.label }}</option>
          </select>
        </FormField>

        <FormField
          label="宿主机映射端口"
          :help="isSingleMemberScope ? '改端口会保留数据卷原地重建并同步更新连接串。' : '修改单个成员时可调整端口。'"
        >
          <input
            v-model.number="form.port"
            type="number"
            min="1"
            max="65535"
            class="deck-input font-mono-num"
            :disabled="!isSingleMemberScope"
          />
        </FormField>
      </div>

      <details class="rounded-md border px-3 py-2" style="border-color: var(--border-line)">
        <summary class="text-xs font-medium cursor-pointer select-none" style="color: var(--text-secondary)">
          高级网络与镜像覆盖（当前接入 IP：{{ form.host || '自动' }}）
        </summary>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3 mt-3">
          <FormField
            label="数据库接入 IP（可选覆盖）"
            :help="
              isSingleMemberScope
                ? '仅在跨特殊网段需要覆盖时修改；修改会同步更新连接串与 Redis announce-ip（不要填 127.0.0.1）。'
                : '仅在选择了单个成员范围时支持单独修改该成员接入 IP。'
            "
          >
            <input
              v-model="form.host"
              class="deck-input font-mono-num"
              placeholder="例如 10.7.107.102"
              :disabled="!isSingleMemberScope"
            />
            <div v-if="isSingleMemberScope && hostIPOptions.length > 0" class="flex flex-wrap gap-1.5 mt-1.5">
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
                @click="form.host = opt.ip"
              >
                {{ opt.ip }} ({{ opt.tag }})
              </button>
            </div>
          </FormField>

          <FormField label="容器镜像">
            <input v-model="form.image" class="deck-input font-mono-num" />
          </FormField>
        </div>
      </details>

      <div
        v-if="isModeChanging"
        class="rounded-md border px-3 py-2 text-xs leading-relaxed"
        style="border-color: var(--accent); background: var(--accent-soft); color: var(--text-primary)"
      >
        即将把运行模式从 <code class="font-mono-num font-semibold">{{ node.mode }}</code> 切换为
        <code class="font-mono-num font-semibold">{{ form.mode }}</code>：Agent 将保留原持久化数据卷并按新模式重建容器（切换瞬间会有数秒闪断）；切到 Cluster/Sentinel 后可直接点击「加成员」继续在线扩容。
      </div>

      <!-- Redis 专项参数 -->
      <template v-if="engineType === 'redis'">
        <div class="grid grid-cols-1 sm:grid-cols-3 gap-3">
          <FormField label="内存上限 (MB)" hint="支持热生效并同步落盘到容器启动参数">
            <input v-model.number="form.max_memory_mb" type="number" min="64" max="131072" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="内存淘汰策略 (maxmemory-policy)">
            <select v-model="form.max_memory_policy" class="deck-select">
              <option value="allkeys-lru">allkeys-lru（推荐，全局 LRU）</option>
              <option value="volatile-lru">volatile-lru（仅淘汰带过期 Key）</option>
              <option value="allkeys-lfu">allkeys-lfu（全局最不常用）</option>
              <option value="noeviction">noeviction（写满报错不淘汰）</option>
            </select>
          </FormField>
          <FormField label="AOF 持久化 (appendonly)">
            <label class="flex items-center gap-2 text-xs h-9 cursor-pointer">
              <input v-model="form.append_only" type="checkbox" />
              <span>{{ form.append_only ? '已开启（推荐，重启不丢 KV）' : '已关闭（纯内存缓存）' }}</span>
            </label>
          </FormField>
        </div>

        <div v-if="form.mode === 'sentinel'" class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <FormField label="哨兵监听端口" hint="默认 26380，自动拉起同机哨兵容器监控主库">
            <input v-model.number="form.sentinel_port" type="number" min="1" max="65535" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="哨兵 Master 名称">
            <input v-model="form.master_name" class="deck-input font-mono-num" placeholder="mymaster" />
          </FormField>
        </div>
      </template>

      <!-- PostgreSQL 专项参数 -->
      <template v-else>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <FormField label="最大连接数 (max_connections)" hint="修改后保留数据卷重建容器生效">
            <input v-model.number="form.max_connections" type="number" min="20" max="10000" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="共享缓冲区 (shared_buffers)" hint="例如 128MB、256MB、512MB、1GB">
            <input v-model="form.shared_buffers" class="deck-input font-mono-num" placeholder="128MB" />
          </FormField>
        </div>
      </template>
    </div>

    <template #footer>
      <button type="button" class="deck-btn" :disabled="saving" @click="emit('close')">取消</button>
      <button
        type="button"
        class="deck-btn deck-btn-primary"
        :disabled="saving || !node"
        @click="handleSave"
      >
        <SlidersHorizontal class="w-3.5 h-3.5" />
        {{ saving ? '下发并应用配置中...' : '应用参数并保存' }}
      </button>
    </template>
  </BaseModal>
</template>
