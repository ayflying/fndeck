<script setup lang="ts">
import { computed } from 'vue';
import type { SeriesPoint } from '@/types/api';

const props = defineProps<{
  series: SeriesPoint[];
}>();

const viewW = 720;
const viewH = 190;
const padL = 36;
const padR = 14;
const padT = 16;
const padB = 26;

const maxReq = computed(() => {
  const m = Math.max(...props.series.map((s) => s.requests), 0);
  return m <= 0 ? 4 : Math.ceil(m * 1.2);
});

const maxLat = computed(() => {
  const m = Math.max(...props.series.map((s) => s.p95_ms), 0);
  return m <= 0 ? 10 : Math.ceil(m * 1.25);
});

function xPos(idx: number) {
  const count = Math.max(props.series.length - 1, 1);
  return padL + ((viewW - padL - padR) * idx) / count;
}

function yReq(val: number) {
  const h = viewH - padT - padB;
  return padT + h - (h * val) / maxReq.value;
}

function yLat(val: number) {
  const h = viewH - padT - padB;
  return padT + h - (h * val) / maxLat.value;
}

const reqPath = computed(() => {
  if (!props.series.length) return '';
  return props.series
    .map((pt, i) => `${i === 0 ? 'M' : 'L'} ${xPos(i).toFixed(1)} ${yReq(pt.requests).toFixed(1)}`)
    .join(' ');
});

const reqAreaPath = computed(() => {
  if (!props.series.length) return '';
  const baseY = viewH - padB;
  return `${reqPath.value} L ${xPos(props.series.length - 1).toFixed(1)} ${baseY} L ${xPos(0).toFixed(1)} ${baseY} Z`;
});

const latPath = computed(() => {
  if (!props.series.length) return '';
  return props.series
    .map((pt, i) => `${i === 0 ? 'M' : 'L'} ${xPos(i).toFixed(1)} ${yLat(pt.p95_ms).toFixed(1)}`)
    .join(' ');
});

const xTicks = computed(() => {
  if (!props.series.length) return [];
  const step = Math.max(1, Math.floor(props.series.length / 5));
  const out: { x: number; label: string }[] = [];
  for (let i = 0; i < props.series.length; i += step) {
    out.push({ x: xPos(i), label: props.series[i].time });
  }
  const lastIdx = props.series.length - 1;
  if (out.length === 0 || out[out.length - 1].label !== props.series[lastIdx].time) {
    out.push({ x: xPos(lastIdx), label: props.series[lastIdx].time });
  }
  return out;
});
</script>

<template>
  <div class="w-full">
    <svg :viewBox="`0 0 ${viewW} ${viewH}`" class="w-full h-48 block overflow-visible">
      <defs>
        <linearGradient id="reqAreaGrad" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stop-color="var(--accent)" stop-opacity="0.28" />
          <stop offset="100%" stop-color="var(--accent)" stop-opacity="0.02" />
        </linearGradient>
      </defs>

      <!-- 水平刻度参考线 -->
      <g v-for="frac in [0, 0.5, 1]" :key="frac">
        <line
          :x1="padL"
          :x2="viewW - padR"
          :y1="padT + (viewH - padT - padB) * frac"
          :y2="padT + (viewH - padT - padB) * frac"
          stroke="var(--border-line)"
          stroke-dasharray="3 3"
          stroke-width="1"
        />
        <text
          :x="padL - 6"
          :y="padT + (viewH - padT - padB) * frac + 3"
          text-anchor="end"
          font-size="10"
          fill="var(--text-muted)"
          class="font-mono-num"
        >
          {{ Math.round(maxReq * (1 - frac)) }}
        </text>
      </g>

      <path v-if="reqAreaPath" :d="reqAreaPath" fill="url(#reqAreaGrad)" />
      <path
        v-if="reqPath"
        :d="reqPath"
        fill="none"
        stroke="var(--accent)"
        stroke-width="2"
        stroke-linejoin="round"
      />
      <path
        v-if="latPath"
        :d="latPath"
        fill="none"
        stroke="var(--warn)"
        stroke-width="1.6"
        stroke-dasharray="4 3"
      />

      <text
        v-for="tick in xTicks"
        :key="tick.label + tick.x"
        :x="tick.x"
        :y="viewH - 6"
        text-anchor="middle"
        font-size="10"
        fill="var(--text-muted)"
        class="font-mono-num"
      >
        {{ tick.label }}
      </text>
    </svg>
    <div class="flex items-center gap-4 text-[11px] mt-1" style="color: var(--text-muted)">
      <span class="inline-flex items-center gap-1.5">
        <span class="w-3 h-0.5 inline-block" style="background: var(--accent)" />
        请求量（次/分）
      </span>
      <span class="inline-flex items-center gap-1.5">
        <span class="w-3 h-0.5 inline-block border-t border-dashed" style="border-color: var(--warn)" />
        P95 延迟（ms，峰值 {{ maxLat }}ms）
      </span>
    </div>
  </div>
</template>
