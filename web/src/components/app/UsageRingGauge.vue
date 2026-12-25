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

const radius = 54;
const circumference = 2 * Math.PI * radius;

const hasLimit = computed(
  () => props.percent !== null && props.percent !== undefined && !Number.isNaN(props.percent),
);

const clampedPercent = computed(() => {
  if (!hasLimit.value) return 0;
  return Math.max(0, Math.min(100, props.percent as number));
});

const strokeOffset = computed(() => circumference * (1 - clampedPercent.value / 100));

const statusColor = computed(() => {
  if (hasLimit.value) {
    const p = props.percent as number;
    if (p >= 100) return 'var(--danger)';
    if (p >= 80) return 'var(--warn)';
  }
  return 'var(--ok)';
});

const percentBadge = computed(() => {
  if (!hasLimit.value) return '';
  return `${Math.min(999, Math.round(props.percent as number))}%`;
});
</script>

<template>
  <div class="flex flex-col items-center gap-2 min-w-0">
    <h3
      class="text-xs font-semibold tracking-tight inline-flex items-center justify-center gap-1 max-w-full"
      style="color: var(--text-primary)"
    >
      <span class="truncate">{{ title }}</span>
      <HelpTip
        v-if="tipLines && tipLines.length > 0"
        :title="tipTitle || title"
        :lines="tipLines"
        :example="tipExample"
        :aria-label="`查看${title}说明`"
      />
    </h3>

    <div class="relative w-[138px] h-[138px] flex items-center justify-center shrink-0">
      <svg class="w-full h-full -rotate-90" viewBox="0 0 132 132" aria-hidden="true">
        <!-- 底层轨道圆环 -->
        <circle
          cx="66"
          cy="66"
          :r="radius"
          fill="none"
          stroke="var(--border-line)"
          stroke-width="7"
        />
        <!-- 无上限指标：用柔和低透明度完整装饰环保持图形一致，避免误导为满载预警 -->
        <circle
          v-if="!hasLimit"
          cx="66"
          cy="66"
          :r="radius"
          fill="none"
          stroke="var(--ok)"
          stroke-opacity="0.22"
          stroke-width="7"
        />
        <!-- 有上限指标：实际占比圆弧（绿/黄/红状态预警） -->
        <circle
          v-else-if="clampedPercent > 0"
          cx="66"
          cy="66"
          :r="radius"
          fill="none"
          :stroke="statusColor"
          stroke-width="7"
          stroke-linecap="round"
          :stroke-dasharray="circumference"
          :stroke-dashoffset="strokeOffset"
          class="transition-all duration-300"
        />
      </svg>

      <!-- 顶部状态圆点 -->
      <span
        class="w-2 h-2 rounded-full absolute top-[9px] left-1/2 -translate-x-1/2 ring-2"
        :style="{ background: statusColor, '--tw-ring-color': 'var(--bg-surface)' }"
      />

      <!-- 中心数值区：严格限制在内切安全宽度内，防止文字越出圆环边框 -->
      <div class="absolute inset-0 flex flex-col items-center justify-center text-center pointer-events-none">
        <div class="w-[96px] flex flex-col items-center">
          <span class="text-[10px] leading-tight inline-flex items-center gap-1" style="color: var(--text-muted)">
            <span>{{ caption }}</span>
            <span
              v-if="percentBadge"
              class="font-mono-num"
              :style="{ color: (percent ?? 0) >= 80 ? statusColor : 'var(--text-muted)' }"
            >
              {{ percentBadge }}
            </span>
          </span>
          <span
            class="text-sm font-semibold font-mono-num mt-0.5 leading-tight max-w-full truncate"
            :title="valueText"
            style="color: var(--text-primary)"
          >
            {{ valueText }}
          </span>
          <span
            class="text-[10px] font-mono-num mt-1 leading-snug max-w-[90px] break-words"
            style="color: var(--text-muted)"
          >
            {{ limitText }}
          </span>
        </div>
      </div>
    </div>
  </div>
</template>
