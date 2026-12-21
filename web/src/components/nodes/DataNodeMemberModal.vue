<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue';
import { FileCode2, Link2, RefreshCw } from 'lucide-vue-next';
import type { DataNodeItem, DataNodeMemberComposeRes } from '@/types/api';
import { generateDataNodeMemberComposeApi, joinDataNodeMemberApi } from '@/api/datapools';
import { useToast } from '@/composables/useToast';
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
}>();

const emit = defineEmits<{
  close: [];
  joined: [];
}>();

const toast = useToast();
const generating = ref(false);
const joining = ref(false);
const composeRes = ref<DataNodeMemberComposeRes | null>(null);

const form = reactive({
  targetNodeId: 0,
  host: '',
  port: 6380,
  sentinel_port: 26380,
  role: 'master' as 'master' | 'replica',
  max_memory_mb: 512,
  member_name: '',
});

const selectedNode = computed(() => props.candidates.find((n) => n.id === form.targetNodeId) || null);
const isRedisSentinel = computed(() => props.engineType === 'redis' && selectedNode.value?.mode === 'sentinel');
const isRedisCluster = computed(() => props.engineType === 'redis' && selectedNode.value?.mode === 'cluster');

const modalTitle = computed(() =>
  props.engineType === 'pg' ? '向已有 PostgreSQL 主库添加只读从库' : '向已有 Redis 集群添加成员节点',
);

function resetDefaultsForTarget(nodeId: number) {
  form.targetNodeId = nodeId;
  form.port = props.engineType === 'pg' ? 5436 : 6380;
  form.sentinel_port = 26380;
  form.role = props.engineType === 'pg' ? 'replica' : 'master';
  form.max_memory_mb = 512;
  form.member_name = '';
  composeRes.value = null;
}

watch(
  () => [props.open, props.initialNodeId, props.candidates] as const,
  ([isOpen, initId, list]) => {
    if (!isOpen) return;
    const preferred = (initId && list.some((n) => n.id === initId) ? initId : list[0]?.id) || 0;
    resetDefaultsForTarget(preferred);
  },
  { immediate: true },
);

let autoRefreshTimer: number | null = null;

watch(
  () => [
    form.targetNodeId,
    form.host,
    form.port,
    form.sentinel_port,
    form.role,
    form.max_memory_mb,
    form.member_name,
  ],
  () => {
    if (!props.open) return;
    if (autoRefreshTimer) {
      window.clearTimeout(autoRefreshTimer);
      autoRefreshTimer = null;
    }
    // 填了有效 IP 后自动防抖刷新编排，避免出现端口/IP 改了但编排还是旧值的情况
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
    subtitle="只需选择已有集群并填写新机器 IP 与端口，系统自动复用原集群密码生成编排并自动并入连接串，全程零手填凭据"
    width="lg"
    @close="emit('close')"
  >
    <div class="flex flex-col gap-3.5">
      <FormField :label="engineType === 'pg' ? '选择已有 PostgreSQL 主库' : '选择要加入的已有 Redis 集群'" required>
        <select v-model.number="form.targetNodeId" class="deck-select">
          <option v-for="n in candidates" :key="n.id" :value="n.id">
            {{ n.name }}（{{ n.pool_slug }} · {{ n.mode }} · {{ n.endpoint_preview }}）
          </option>
        </select>
      </FormField>

      <div
        v-if="selectedNode"
        class="rounded-md border px-3 py-2 text-xs flex flex-wrap items-center justify-between gap-2"
        style="border-color: var(--border-line); background: var(--bg-subtle); color: var(--text-secondary)"
      >
        <span>
          当前已纳管入口：<code class="font-mono-num">{{ selectedNode.endpoint_preview }}</code>
        </span>
        <span v-if="selectedNode.read_endpoint_preview" style="color: var(--ok)">
          当前从库：<code class="font-mono-num">{{ selectedNode.read_endpoint_preview }}</code>
        </span>
        <span v-else-if="selectedNode.master_name" class="font-mono-num">
          Master: {{ selectedNode.master_name }}
        </span>
      </div>

      <div class="grid grid-cols-1 sm:grid-cols-3 gap-3">
        <FormField label="新成员服务器 IP" required hint="须填 Hub 与原集群可直连的内网/公网 IP">
          <input
            v-model="form.host"
            class="deck-input font-mono-num"
            placeholder="例如 192.168.50.243"
          />
        </FormField>
        <FormField :label="engineType === 'pg' ? '从库映射端口' : 'Redis 数据端口'" required>
          <input v-model.number="form.port" type="number" class="deck-input font-mono-num" />
        </FormField>
        <FormField v-if="isRedisSentinel" label="哨兵映射端口" required hint="默认 26380">
          <input v-model.number="form.sentinel_port" type="number" class="deck-input font-mono-num" />
        </FormField>
        <FormField v-else-if="isRedisCluster" label="加入角色" hint="前 3 个节点选主分片，第 4 个起可挂载从副本">
          <select v-model="form.role" class="deck-select">
            <option value="master">主分片 (master)</option>
            <option value="replica">从副本 (replica)</option>
          </select>
        </FormField>
        <FormField v-else label="可选：容器名后缀">
          <input v-model="form.member_name" class="deck-input font-mono-num" placeholder="如 pg-243-ro" />
        </FormField>
      </div>

      <div v-if="engineType === 'redis'" class="grid grid-cols-1 sm:grid-cols-2 gap-3">
        <FormField label="内存上限 (MB)">
          <input v-model.number="form.max_memory_mb" type="number" min="64" class="deck-input font-mono-num" />
        </FormField>
        <FormField label="可选：容器名后缀">
          <input v-model="form.member_name" class="deck-input font-mono-num" placeholder="留空自动命名" />
        </FormField>
      </div>

      <div class="flex items-center justify-between gap-2 pt-1">
        <span class="text-xs" style="color: var(--text-muted)">
          第 1 步：点右侧按钮自动复用原集群密码生成编排；贴到新机器启动后，再点左下角「测试并并入集群」。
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
    </div>

    <template #footer>
      <button type="button" class="deck-btn" @click="emit('close')">取消</button>
      <button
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
