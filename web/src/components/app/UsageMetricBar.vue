<script setup lang="ts">
import { computed } from 'vue';
import HelpTip from '@/components/ui/HelpTip.vue';

const props = withDefaults(
  defineProps<{
    label: string;
    periodTag: string;
    summaryText: string;
    percent?: number | null;
    hint?: string;
    tipTitle?: string;
    tipLines?: string[];
    tipExample?: string;
  }>(),
  {
    percent: null,
    hint: '',
    tipTitle: '',
    tipLines: undefined,
    tipExample: '',
  },
);

const clamped = computed(() => {
  if (props.percent === null || props.percent === undefined || Number.isNaN(props.percent)) {
    return 0;
  }
  return Math.max(0, Math.min(100, props.percent));
});

const barColor = computed(() => {
  if (props.percent !== null && props.percent !== undefined) {
    if (props.percent >= 100) return 'var(--danger)';
    if (props.percent >= 80) return 'var(--warn)';
  }
  return 'var(--ok)';
});
</script>

<template>
  <div class="flex flex-col gap-1.5">
    <div class="flex items-center justify-between gap-2">
      <div class="flex items-center gap-1.5 min-w-0">
        <span class="text-xs font-medium truncate" style="color: var(--text-primary)">
          {{ label }}
        </span>
        <HelpTip
          v-if="tipLines && tipLines.length > 0"
          :title="tipTitle || label"
          :lines="tipLines"
          :example="tipExample"
          :aria-label="`查看${label}说明`"
        />
        <span
          class="text-[10px] px-1.5 py-0.5 rounded font-medium shrink-0"
          style="background: var(--ok-soft); color: var(--ok)"
        >
          {{ periodTag }}
        </span>
      </div>
      <span
        v-if="percent !== null && percent !== undefined"
        class="text-[11px] font-mono-num shrink-0"
        :style="{ color: percent >= 80 ? barColor : 'var(--text-muted)' }"
      >
        {{ Math.min(999, Math.round(percent)) }}%
      </span>
    </div>

    <div
      class="w-full h-2 rounded-full overflow-hidden"
      style="background: var(--bg-subtle)"
    >
      <div
        class="h-full rounded-full transition-all duration-300"
        :style="{ width: `${clamped}%`, background: barColor }"
      />
    </div>

    <div class="text-[11px] font-mono-num leading-snug" style="color: var(--text-muted)">
      {{ summaryText }}
    </div>
    <div v-if="hint" class="text-[11px] leading-snug" style="color: var(--text-muted)">
      {{ hint }}
    </div>
  </div>
</template>
