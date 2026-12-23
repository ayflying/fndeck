<script setup lang="ts">
import { computed } from 'vue';
import HelpTip from '@/components/ui/HelpTip.vue';

const props = withDefaults(
  defineProps<{
    title: string;
    caption: string;
    valueText: string;
    limitText: string;
    percent?: number | null;
    tipTitle?: string;
    tipLines?: string[];
    tipExample?: string;
  }>(),
  {
    percent: null,
    tipTitle: '',
    tipLines: undefined,
    tipExample: '',
  },
);

const radius = 62;
const circumference = 2 * Math.PI * radius;

const clampedPercent = computed(() => {
  if (props.percent === null || props.percent === undefined || Number.isNaN(props.percent)) {
    return 0;
  }
  return Math.max(0, Math.min(100, props.percent));
});

const strokeOffset = computed(() => circumference * (1 - clampedPercent.value / 100));

const statusColor = computed(() => {
  if (props.percent !== null && props.percent !== undefined) {
    if (props.percent >= 100) return 'var(--danger)';
    if (props.percent >= 80) return 'var(--warn)';
  }
  return 'var(--ok)';
});
</script>

<template>
  <div class="flex flex-col items-center gap-2.5">
    <h3 class="text-xs font-semibold tracking-tight inline-flex items-center gap-1" style="color: var(--text-primary)">
      <span>{{ title }}</span>
      <HelpTip
        v-if="tipLines && tipLines.length > 0"
        :title="tipTitle || title"
        :lines="tipLines"
        :example="tipExample"
        :aria-label="`查看${title}说明`"
      />
    </h3>

    <div class="relative w-[164px] h-[164px] flex items-center justify-center">
      <svg class="w-full h-full -rotate-90" viewBox="0 0 148 148" aria-hidden="true">
        <!-- 底层轨道圆环 -->
        <circle
          cx="74"
          cy="74"
          :r="radius"
          fill="none"
          stroke="var(--border-line)"
          stroke-width="8"
        />
        <!-- 实际占比圆弧（未设上限时保持干净底环，仅展示顶部状态点） -->
        <circle
          v-if="clampedPercent > 0"
          cx="74"
          cy="74"
          :r="radius"
          fill="none"
          :stroke="statusColor"
          stroke-width="8"
          stroke-linecap="round"
          :stroke-dasharray="circumference"
          :stroke-dashoffset="strokeOffset"
          class="transition-all duration-300"
        />
      </svg>

      <!-- 顶部状态圆点 -->
      <span
        class="w-2.5 h-2.5 rounded-full absolute top-[8px] left-1/2 -translate-x-1/2 ring-2"
        :style="{ background: statusColor, '--tw-ring-color': 'var(--bg-surface)' }"
      />

      <!-- 中心数值区：严格限制在内切安全宽度内，防止文字越出圆环边框 -->
      <div class="absolute inset-0 flex flex-col items-center justify-center text-center pointer-events-none">
        <div class="w-[106px] flex flex-col items-center">
          <span class="text-[11px] leading-tight" style="color: var(--text-muted)">{{ caption }}</span>
          <span
            class="text-base font-semibold font-mono-num mt-0.5 leading-tight max-w-full truncate"
            :title="valueText"
            style="color: var(--text-primary)"
          >
            {{ valueText }}
          </span>
          <span
            class="text-[10px] font-mono-num mt-1 leading-snug max-w-[96px] break-words"
            style="color: var(--text-muted)"
          >
            {{ limitText }}
          </span>
        </div>
      </div>
    </div>
  </div>
</template>
