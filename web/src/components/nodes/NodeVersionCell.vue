<script setup lang="ts">
import { computed } from 'vue';
import { formatNodeVersion, shortBuildCommit } from '@/utils/nodeVersion';
import HelpTip from '@/components/ui/HelpTip.vue';

const props = defineProps<{
  version?: string;
  commit?: string;
  arch?: string;
  online?: boolean;
  updateAvailable?: boolean;
  updateStatus?: string;
  tipTitle?: string;
  tipLines?: string[];
}>();

const versionText = computed(() => formatNodeVersion(props.version));
const commitText = computed(() => shortBuildCommit(props.commit));

const statusTag = computed<{ label: string; bg: string; color: string } | null>(() => {
  if (props.updateStatus === 'updating') {
    return { label: '更新中', bg: 'var(--accent-soft)', color: 'var(--accent)' };
  }
  if (props.updateAvailable) {
    return { label: '可更新', bg: 'var(--warn-soft)', color: 'var(--warn)' };
  }
  if (props.updateStatus === 'failed') {
    return { label: '失败', bg: 'var(--danger-soft)', color: 'var(--danger)' };
  }
  if (props.updateStatus === 'succeeded') {
    return { label: '已更新', bg: 'var(--ok-soft)', color: 'var(--ok)' };
  }
  if (props.online && versionText.value !== '-') {
    return { label: '已是最新', bg: 'var(--ok-soft)', color: 'var(--ok)' };
  }
  return null;
});
</script>

<template>
  <div class="inline-flex items-center gap-1.5 flex-wrap font-mono-num text-xs">
    <span>{{ versionText }}</span>
    <span v-if="commitText" class="text-[11px]" style="color: var(--text-muted)">
      {{ commitText }}
    </span>
    <span v-if="arch" class="text-[11px]" style="color: var(--text-muted)">({{ arch }})</span>
    <span
      v-if="statusTag"
      class="px-1.5 py-0.5 rounded text-[10px] font-medium"
      :style="{ background: statusTag.bg, color: statusTag.color }"
    >
      {{ statusTag.label }}
    </span>
    <HelpTip
      v-if="tipLines && tipLines.length > 0"
      :title="tipTitle || '版本与更新状态'"
      :lines="tipLines"
    />
  </div>
</template>
