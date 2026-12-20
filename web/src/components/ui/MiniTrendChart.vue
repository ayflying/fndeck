<script setup lang="ts">
import { computed, ref, useId } from 'vue';
import type { SeriesPoint } from '@/types/api';

const props = defineProps<{ series: SeriesPoint[] }>();
const gradientId = useId();
const metrics = [
  { key: 'requests', title: '每分钟请求量', unit: '次', color: 'var(--accent)' },
  { key: 'p95_ms', title: 'P95 响应耗时', unit: '毫秒', color: 'var(--warn)' },
] as const;
const axisFormat = new Intl.NumberFormat('zh-CN', { notation: 'compact', maximumFractionDigits: 1 });
const last = computed(() => props.series.length - 1);
const hasTraffic = computed(() => props.series.some(point => point.requests > 0));
const x = (index: number) => last.value > 0 ? index / last.value * 100 : 50;
const ticks = computed(() => {
  const steps = Math.min(6, last.value);
  return Array.from({ length: steps + 1 }, (_, i) => Math.round(i * last.value / (steps || 1)));
});

const charts = computed(() => metrics.map(metric => {
  // 网关对无请求的分钟补零；此时耗时没有样本，要断开曲线而不是画成 0 毫秒。
  const values = props.series.map(point =>
    metric.key === 'p95_ms' && !point.requests ? null : point[metric.key],
  );
  const peak = Math.max(0, ...values.map(v => v ?? 0));
  const step = Math.max(metric.key === 'requests' ? 1 : 0.1, 10 ** Math.floor(Math.log10(peak || 1) - 1));
  const ceiling = Math.max(1, Math.ceil(peak / (2 * step))) * 2 * step;
  const ys = values.map(v => v === null ? null : 100 - v / ceiling * 100);
  const path = ys.map((y, i) => y === null ? '' : `${ys[i - 1] == null ? 'M' : 'L'}${x(i)},${y}`).join(' ');
  const isolated = ys.flatMap((y, i) => y !== null && ys[i - 1] == null && ys[i + 1] == null ? [i] : []);
  return { ...metric, values, peak, ceiling, ys, path, isolated };
}));

// 两张图共用同一分钟，刷新滑动窗口后仍对齐原时间。
const selectedTime = ref('');
const selected = computed(() => props.series.findIndex(point => point.time === selectedTime.value));
function select(index: number) {
  selectedTime.value = props.series[Math.min(last.value, Math.max(0, index))]?.time ?? '';
}
function pick(event: PointerEvent) {
  const bounds = (event.currentTarget as HTMLElement).getBoundingClientRect();
  select(Math.round((event.clientX - bounds.left) / bounds.width * last.value));
}
function describe(index: number) {
  const point = props.series[index];
  return point ? `${point.time}，请求 ${point.requests.toLocaleString()} 次，${point.requests ? `P95 耗时 ${point.p95_ms} 毫秒` : '无耗时样本'}` : '';
}
</script>

<template>
  <div v-if="!hasTraffic" class="grid min-h-44 place-content-center gap-1 text-center text-sm">
    <strong class="font-medium">{{ series.length ? '这段时间没有网关请求' : '暂无趋势数据' }}</strong>
    <p class="text-xs" style="color: var(--text-muted)">有请求后，这里会显示每分钟的请求量和 P95 响应耗时。</p>
  </div>
  <div v-else class="trends grid gap-5 tabular-nums">
    <section v-for="chart in charts" :key="chart.key" :style="{ '--line': chart.color }">
      <div class="flex flex-wrap items-baseline justify-between gap-x-2 text-xs">
        <h3 class="inline-flex items-center gap-2 text-sm font-medium">
          <span class="w-3 h-0.5 rounded-full" style="background: var(--line)" />{{ chart.title }}
        </h3>
        <span style="color: var(--text-muted)">
          {{ selected < 0 ? '峰值' : selectedTime }}
          <strong class="ml-1 font-semibold" style="color: var(--text-primary)">
            {{ selected < 0 ? chart.peak.toLocaleString() : chart.values[selected]?.toLocaleString() ?? '无请求' }}
          </strong>
          {{ selected < 0 || chart.values[selected] !== null ? chart.unit : '' }}
        </span>
      </div>
      <div
        class="plot" role="slider" tabindex="0"
        :aria-label="`${chart.title}，使用左右方向键逐分钟查看`"
        :aria-valuemax="last" :aria-valuenow="selected < 0 ? last : selected"
        :aria-valuetext="describe(selected < 0 ? last : selected)"
        @pointermove="pick" @pointerdown="pick"
        @pointerleave="$event.pointerType === 'mouse' && (selectedTime = '')"
        @pointercancel="selectedTime = ''" @blur="selectedTime = ''"
        @focus="selected < 0 && select(last)"
        @keydown.left.prevent="select((selected < 0 ? last : selected) - 1)"
        @keydown.right.prevent="select(selected + 1)"
        @keydown.home.prevent="select(0)" @keydown.end.prevent="select(last)"
        @keydown.esc="selectedTime = ''"
      >
        <div v-for="fraction in [0, 0.5, 1]" :key="fraction" class="gridline" :style="{ bottom: `${fraction * 100}%` }">
          <span>{{ axisFormat.format(chart.ceiling * fraction) }}</span>
        </div>
        <svg viewBox="0 0 100 100" preserveAspectRatio="none" class="absolute inset-0 h-full w-full overflow-visible" aria-hidden="true">
          <defs v-if="chart.key === 'requests'">
            <linearGradient :id="gradientId" x1="0" y1="0" x2="0" y2="1">
              <stop stop-color="var(--line)" stop-opacity="0.22" />
              <stop offset="1" stop-color="var(--line)" stop-opacity="0.02" />
            </linearGradient>
          </defs>
          <path v-if="chart.key === 'requests' && last > 0" :d="`${chart.path} L100,100 L0,100 Z`" :fill="`url(#${gradientId})`" />
          <path :d="chart.path" fill="none" stroke="var(--line)" stroke-width="2" stroke-linejoin="round" vector-effect="non-scaling-stroke" />
        </svg>
        <span v-for="i in chart.isolated" :key="`dot-${i}`" class="dot" :style="{ left: `${x(i)}%`, top: `${chart.ys[i]}%` }" />
        <div v-if="selected >= 0" class="cursor" :style="{ left: `${x(selected)}%` }">
          <span v-if="chart.ys[selected] !== null" class="dot active" :style="{ top: `${chart.ys[selected]}%` }" />
        </div>
        <div class="times">
          <span v-for="i in ticks" :key="i" :style="{ left: `${x(i)}%` }">{{ series[i]?.time }}</span>
        </div>
      </div>
    </section>
    <p class="text-xs -mt-2" style="color: var(--text-muted)">P95 表示约 95% 的请求在该时间内完成。无请求的分钟不计算耗时。</p>
  </div>
</template>

<style scoped>
.trends { container-type: inline-size; }
.plot {
  position: relative;
  height: 76px;
  margin: 15px 18px 24px 46px;
  font-size: 11px;
  color: var(--text-muted);
  touch-action: pan-y;
  cursor: crosshair;
  user-select: none;
}
.plot:focus-visible { outline: 2px solid var(--accent); outline-offset: 4px; }
.gridline { position: absolute; width: 100%; border-top: 1px dashed var(--border-line); }
.gridline span { position: absolute; right: calc(100% + 8px); transform: translateY(-50%); white-space: nowrap; }
.times span { position: absolute; top: calc(100% + 6px); transform: translateX(-50%); }
.cursor { position: absolute; inset-block: 0; width: 1px; background: var(--text-muted); }
.dot { position: absolute; width: 6px; height: 6px; border-radius: 50%; background: var(--line); transform: translate(-50%, -50%); }
.dot.active { width: 10px; height: 10px; border: 2px solid var(--bg-surface); }
@container (max-width: 420px) {
  .times span:nth-child(even):not(:last-child) { display: none; }
}
@container (max-width: 270px) {
  .times span:not(:first-child, :last-child) { display: none; }
}
</style>
