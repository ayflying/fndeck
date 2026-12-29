<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { ArrowRightLeft, CheckCircle2, AlertTriangle } from 'lucide-vue-next';
import type { DrainNodeRes, NodeItem } from '@/types/api';
import { drainNodeApi } from '@/api/nodes';
import { useToast } from '@/composables/useToast';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';

const props = defineProps<{
  node: NodeItem | null;
  allNodes: NodeItem[];
}>();

const emit = defineEmits<{
  close: [];
  done: [res: DrainNodeRes];
}>();

const toast = useToast();

const evictApps = ref(true);
const targetNodeId = ref<number>(0);
const submitting = ref(false);
const lastResult = ref<DrainNodeRes | null>(null);

// 同计算池内可用于承接驱逐应用的在线非排空候选算力节点
const candidateTargets = computed(() => {
  if (!props.node) return [];
  return props.allNodes.filter(
    (n) =>
      n.id !== props.node!.id &&
      n.pool_id === props.node!.pool_id &&
      n.status === 'online' &&
      !n.draining,
  );
});

watch(
  () => props.node,
  (n) => {
    lastResult.value = null;
    if (!n) return;
    evictApps.value = candidateTargets.value.length > 0;
    targetNodeId.value = 0;
  },
  { immediate: true },
);

async function handleSubmit() {
  if (!props.node) return;
  submitting.value = true;
  try {
    const res = await drainNodeApi(props.node.id, {
      draining: true,
      evict_apps: evictApps.value,
      target_node_id: evictApps.value ? targetNodeId.value : 0,
    });
    lastResult.value = res;
    if (res.failed_count > 0) {
      toast.info(res.message);
    } else {
      toast.success(res.message);
    }
    emit('done', res);
    if (!res.items || res.items.length === 0) {
      emit('close');
    }
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '执行算力节点排空失败');
  } finally {
    submitting.value = false;
  }
}

function actionLabel(action: string) {
  switch (action) {
    case 'moved':
      return '已迁移';
    case 'removed_replica':
      return '已摘除副本';
    case 'reassigned':
      return '已改绑';
    case 'skipped':
      return '已跳过';
    default:
      return '失败';
  }
}
</script>

<template>
  <BaseModal
    :open="!!node"
    :title="node ? `排空算力节点：${node.name}` : '排空算力节点'"
    subtitle="设为排空维护后停止向此节点调度新应用，并通知边缘网关优先绕行；同计算池驱逐不冻结 PG/Redis 数据"
    width="md"
    @close="emit('close')"
  >
    <div v-if="node" class="flex flex-col gap-3.5 text-sm">
      <div
        class="rounded-md border px-3 py-2.5 text-xs leading-relaxed"
        style="border-color: var(--border-line); background: var(--bg-subtle); color: var(--text-secondary)"
      >
        节点标识 <span class="font-mono-num font-medium">{{ node.node_uid }}</span> · 所属计算池
        <span class="font-mono-num font-medium">{{ node.pool_slug }}</span> · 同池其他在线节点
        <span class="font-mono-num font-semibold" style="color: var(--text-primary)">{{ candidateTargets.length }}</span> 台
      </div>

      <label
        class="flex items-start gap-2.5 rounded-md border px-3 py-2.5 cursor-pointer select-none"
        style="border-color: var(--border-line)"
      >
        <input v-model="evictApps" type="checkbox" class="mt-0.5" :disabled="submitting" />
        <div class="text-xs leading-relaxed">
          <div class="font-medium" style="color: var(--text-primary)">
            同时将本节点上的应用零停机平滑驱逐到同池其他在线节点
          </div>
          <div style="color: var(--text-muted)">
            先在目标节点预热并就绪，再原子切换路由与边缘快照，最后清理原节点容器；失败应用保留原位不中断。
          </div>
        </div>
      </label>

      <FormField
        v-if="evictApps"
        label="目标承接节点"
        help="留空自动按同池剩余资源与已绑应用数负载均衡挑选；同计算池驱逐不涉及跨池数据迁移。"
      >
        <select v-model.number="targetNodeId" class="deck-input" :disabled="submitting">
          <option :value="0">自动挑选同池最优在线节点（推荐）</option>
          <option v-for="cand in candidateTargets" :key="cand.id" :value="cand.id">
            {{ cand.name }}（{{ cand.node_uid }}{{ cand.client_ip ? ` · ${cand.client_ip}` : '' }}）
          </option>
        </select>
      </FormField>

      <div
        v-if="evictApps && candidateTargets.length === 0"
        class="rounded-md border px-3 py-2 text-xs flex items-center gap-2"
        style="border-color: var(--warn); background: var(--warn-soft); color: var(--warn)"
      >
        <AlertTriangle class="w-4 h-4 shrink-0" />
        <span>当前计算池暂无其他在线算力节点可承接应用，勾选驱逐时已绑定应用将保留在原节点不中断。</span>
      </div>

      <!-- 驱逐结果明细 -->
      <div
        v-if="lastResult && lastResult.items.length > 0"
        class="rounded-md border overflow-hidden"
        style="border-color: var(--border-line)"
      >
        <div
          class="px-3 py-2 text-xs font-medium flex items-center justify-between border-b"
          style="border-color: var(--border-line); background: var(--bg-subtle)"
        >
          <span class="inline-flex items-center gap-1.5">
            <CheckCircle2 class="w-3.5 h-3.5" style="color: var(--ok)" />
            驱逐执行结果（成功 {{ lastResult.evicted_count }} · 跳过 {{ lastResult.skipped_count }} · 失败 {{ lastResult.failed_count }}）
          </span>
        </div>
        <div class="max-h-48 overflow-y-auto divide-y" style="border-color: var(--border-line)">
          <div
            v-for="item in lastResult.items"
            :key="item.app_id"
            class="px-3 py-2 text-xs flex items-start justify-between gap-2"
          >
            <div class="min-w-0">
              <div class="font-medium font-mono-num" style="color: var(--text-primary)">
                {{ item.workspace_slug }}/{{ item.app_slug }}
                <span v-if="item.target_node_name" style="color: var(--text-muted)">→ {{ item.target_node_name }}</span>
              </div>
              <div class="mt-0.5" style="color: var(--text-muted)">{{ item.message }}</div>
            </div>
            <span
              class="shrink-0 px-1.5 py-0.5 rounded text-[11px] font-medium"
              :style="
                item.action === 'failed'
                  ? { background: 'var(--danger-soft)', color: 'var(--danger)' }
                  : item.action === 'skipped'
                    ? { background: 'var(--warn-soft)', color: 'var(--warn)' }
                    : { background: 'var(--ok-soft)', color: 'var(--ok)' }
              "
            >
              {{ actionLabel(item.action) }}
            </span>
          </div>
        </div>
      </div>
    </div>

    <template #footer>
      <button type="button" class="deck-btn" @click="emit('close')">
        {{ lastResult ? '关闭' : '取消' }}
      </button>
      <button
        v-if="!lastResult"
        type="button"
        class="deck-btn deck-btn-primary"
        :disabled="submitting"
        @click="handleSubmit"
      >
        <ArrowRightLeft class="w-3.5 h-3.5" :class="{ 'animate-pulse': submitting }" />
        <span>{{ submitting ? '排空处理中...' : evictApps ? '排空并驱逐应用' : '仅开启排空维护' }}</span>
      </button>
    </template>
  </BaseModal>
</template>
