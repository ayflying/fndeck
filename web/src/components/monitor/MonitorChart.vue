<script setup lang="ts">
import { onMounted, onBeforeUnmount, ref, watch } from 'vue';
import { init, use, type ECharts, type EChartsCoreOption } from 'echarts/core';
import { LineChart, PieChart, BarChart } from 'echarts/charts';
import { GridComponent, LegendComponent, TooltipComponent } from 'echarts/components';
import { SVGRenderer } from 'echarts/renderers';

use([LineChart, PieChart, BarChart, GridComponent, LegendComponent, TooltipComponent, SVGRenderer]);
const props = defineProps<{ option: EChartsCoreOption; height?: number }>();
const emit = defineEmits<{
  chartClick: [params: { dataIndex?: number; seriesName?: string; name?: string }];
}>();
const root = ref<HTMLDivElement>();
let chart: ECharts | undefined;
let resize: ResizeObserver | undefined;
let theme: MutationObserver | undefined;

function render() {
  if (!root.value || !chart) return;
  // 在主题变化时解析颜色。图表库还会计算渐变与悬停色，不能只依赖 SVG 的 CSS 继承。
  const style = getComputedStyle(root.value);
  const color = (key: string) => style.getPropertyValue(key).trim();
  const option = { animation: false, textStyle: { fontFamily: style.fontFamily, color: color('--text-secondary') }, ...props.option };
  function resolve(value: unknown): unknown {
    if (typeof value === 'string' && value.startsWith('var(--') && value.endsWith(')')) return color(value.slice(4, -1)) || value;
    if (Array.isArray(value)) return value.map(resolve);
    if (value && typeof value === 'object' && Object.getPrototypeOf(value) === Object.prototype) {
      return Object.fromEntries(Object.entries(value).map(([k, v]) => [k, resolve(v)]));
    }
    return value;
  }
  chart.setOption(resolve(option) as EChartsCoreOption, { notMerge: true, lazyUpdate: true });
}
watch(() => props.option, render);
onMounted(() => {
  chart = init(root.value!, undefined, { renderer: 'svg' });
  chart.on('click', (params) => {
    emit('chartClick', {
      dataIndex: typeof params.dataIndex === 'number' ? params.dataIndex : undefined,
      seriesName: typeof params.seriesName === 'string' ? params.seriesName : undefined,
      name: typeof params.name === 'string' ? params.name : undefined,
    });
  });
  resize = new ResizeObserver(() => chart?.resize());
  resize.observe(root.value!);
  theme = new MutationObserver(render);
  theme.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] });
  render();
});
onBeforeUnmount(() => {
  resize?.disconnect();
  theme?.disconnect();
  chart?.dispose();
});
</script>

<template>
  <div ref="root" class="min-w-0 w-full" :style="{height: `${height ?? 200}px`}" />
</template>
