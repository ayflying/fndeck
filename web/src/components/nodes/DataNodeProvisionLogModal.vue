<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue';
import { CheckCircle2, Copy, Loader2, RefreshCw, Terminal, XCircle } from 'lucide-vue-next';
import type { DataNodeItem } from '@/types/api';
import { useToast } from '@/composables/useToast';
import BaseModal from '@/components/ui/BaseModal.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';

const props = defineProps<{
  open: boolean;
  node: DataNodeItem | null;
}>();

const emit = defineEmits<{
  close: [];
  refresh: [];
}>();

const toast = useToast();
const logBoxRef = ref<HTMLElement | null>(null);

const task = computed(() => props.node?.provision_task || null);
const isRunning = computed(() => task.value?.status === 'running' || props.node?.status === 'provisioning');
const isFailed = computed(() => task.value?.status === 'failed');
const isSucceeded = computed(() => task.value?.status === 'succeeded');

const titleText = computed(() => {
  const name = props.node?.name || '数据节点';
  if (task.value?.action === 'provision_member') {
    return `成员扩容进度与日志：${name}`;
  }
  return `节点创建进度与日志：${name}`;
});

const subtitleText = computed(() => {
  const parts: string[] = [];
  if (task.value?.target) {
    parts.push(`目标：${task.value.target}`);
  }
  if (task.value?.started_at) {
    parts.push(`开始于 ${task.value.started_at.slice(0, 19).replace('T', ' ')}`);
  }
  if (task.value?.finished_at) {
    parts.push(`结束于 ${task.value.finished_at.slice(0, 19).replace('T', ' ')}`);
  }
  return parts.join(' · ') || '实时展示后台部署进度与执行步骤日志';
});

const progressPercent = computed(() => {
  if (isSucceeded.value) return 100;
  const p = task.value?.progress ?? 0;
  return Math.max(0, Math.min(100, p));
});

const badgeValue = computed(() => {
  if (isRunning.value) return 'provisioning';
  if (isFailed.value) return 'failed';
  if (isSucceeded.value) return 'succeeded';
  return props.node?.status || 'offline';
});

const badgeLabel = computed(() => {
  if (isRunning.value) return task.value?.action === 'provision_member' ? '扩容中' : '创建中';
  if (isFailed.value) return '部署失败';
  if (isSucceeded.value) return '已完成';
  return undefined;
});

watch(
  () => [props.open, task.value?.logs?.length ?? 0],
  async ([isOpen]) => {
    if (!isOpen) return;
    await nextTick();
    if (logBoxRef.value) {
      logBoxRef.value.scrollTop = logBoxRef.value.scrollHeight;
    }
  },
);

async function copyLogs() {
  const lines = task.value?.logs || [];
  if (lines.length === 0) {
    toast.info('暂无可复制的日志');
    return;
  }
  try {
    await navigator.clipboard.writeText(lines.join('\n'));
    toast.success('已复制完整创建日志');
  } catch {
    toast.error('复制失败，请手动选中复制');
  }
}
</script>

<template>
  <BaseModal :open="open" :title="titleText" :subtitle="subtitleText" width="lg" @close="emit('close')">
    <div v-if="task" class="flex flex-col gap-3.5">
      <!-- 进度条与当前阶段 -->
      <div
        class="rounded-lg border p-3.5 flex flex-col gap-2"
        style="border-color: var(--border-line); background: var(--bg-subtle)"
      >
        <div class="flex items-center justify-between gap-2 flex-wrap">
          <div class="flex items-center gap-2 text-xs font-medium min-w-0">
            <Loader2 v-if="isRunning" class="w-4 h-4 animate-spin shrink-0" style="color: var(--accent)" />
            <CheckCircle2 v-else-if="isSucceeded" class="w-4 h-4 shrink-0" style="color: var(--ok)" />
            <XCircle v-else-if="isFailed" class="w-4 h-4 shrink-0" style="color: var(--danger)" />
            <span class="truncate" style="color: var(--text-primary)">
              {{ task.stage || (isRunning ? '正在执行后台部署...' : '已结束') }}
            </span>
          </div>
          <div class="flex items-center gap-2 shrink-0">
            <StatusBadge :value="badgeValue" :label="badgeLabel" />
            <span class="font-mono-num text-xs font-semibold" style="color: var(--text-primary)">
              {{ progressPercent }}%
            </span>
          </div>
        </div>
        <div class="w-full h-2 rounded-full overflow-hidden" style="background: rgba(0, 0, 0, 0.08)">
          <div
            class="h-full rounded-full transition-all duration-500"
            :style="{
              width: `${Math.max(isRunning ? 8 : 0, progressPercent)}%`,
              background: isFailed ? 'var(--danger)' : isSucceeded ? 'var(--ok)' : 'var(--accent)',
            }"
          />
        </div>
        <p v-if="task.error" class="text-xs leading-relaxed break-all" style="color: var(--danger)">
          错误详情：{{ task.error }}
        </p>
      </div>

      <!-- 实时步骤日志 -->
      <div class="flex flex-col gap-1.5">
        <div class="flex items-center justify-between gap-2">
          <div class="flex items-center gap-1.5 text-xs font-medium" style="color: var(--text-secondary)">
            <Terminal class="w-3.5 h-3.5" />
            <span>创建日志（共 {{ task.logs?.length || 0 }} 行{{ isRunning ? ' · 每 2.5 秒自动刷新' : '' }}）</span>
          </div>
          <div class="flex items-center gap-1.5">
            <button type="button" class="deck-btn deck-btn-sm" @click="emit('refresh')">
              <RefreshCw class="w-3 h-3" :class="{ 'animate-spin': isRunning }" />
              刷新
            </button>
            <button type="button" class="deck-btn deck-btn-sm" @click="copyLogs">
              <Copy class="w-3 h-3" />
              复制日志
            </button>
          </div>
        </div>
        <div
          ref="logBoxRef"
          class="rounded-lg border p-3 font-mono-num text-xs leading-relaxed max-h-80 overflow-y-auto whitespace-pre-wrap break-all"
          style="border-color: var(--border-line); background: #0f172a; color: #e2e8f0"
        >
          <template v-if="task.logs && task.logs.length > 0">
            <div v-for="(line, idx) in task.logs" :key="idx" class="py-0.5">
              {{ line }}
            </div>
          </template>
          <div v-else style="color: #94a3b8">正在等待后台任务输出日志...</div>
        </div>
      </div>
    </div>

    <div v-else class="py-6 text-center text-xs" style="color: var(--text-muted)">
      暂无创建任务日志记录
    </div>

    <template #footer>
      <button type="button" class="deck-btn deck-btn-primary" @click="emit('close')">关闭</button>
    </template>
  </BaseModal>
</template>
