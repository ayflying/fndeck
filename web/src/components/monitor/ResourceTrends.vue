<script setup lang="ts">
import { computed } from 'vue';
import type { EChartsCoreOption } from 'echarts/core';
import type { ResourcePoint } from '@/types/api';
import MonitorChart from './MonitorChart.vue';
import { bytes, gauges, percent, present } from './resourceMetrics';

const props = defineProps<{ points: ResourcePoint[] }>();
const plots = [
  { title: '资源使用率', kind: 'usage', lines: gauges },
  { title: '网络流量', kind: 'network', lines: [
    { key: 'rx_bps', label: '下载', color: '#0eaa93' },
    { key: 'tx_bps', label: '上传', color: '#3678e9' },
  ] },
  { title: '系统负载', kind: 'load', lines: [
    { key: 'load1', label: '1 分钟', color: '#3678e9' },
    { key: 'load5', label: '5 分钟', color: '#e39928' },
    { key: 'load15', label: '15 分钟', color: '#9471e8' },
  ] },
  { title: '磁盘读写', kind: 'disk', lines: [
    { key: 'read_bps', label: '读取', color: '#9471e8' },
    { key: 'write_bps', label: '写入', color: '#e39928' },
  ] },
] as const;

const timeFormat = new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit', hour12: false });
const times = computed(() => props.points.map(p => timeFormat.format(p.time * 1000)));
const charts = computed(() => plots.map(plot => {
  const usage = plot.kind === 'usage';
  const network = plot.kind === 'network';
  const format = (v: number) => usage ? percent(v) : plot.kind === 'load' ? String(+v.toFixed(2)) : bytes(Math.abs(v), true);
  const series = plot.lines.map(line => {
    // 上传仅在绘图时映射至负轴，刻度和提示均用真实速率。空桶保留断点，避免跨越停采区间。
    const sign = line.key === 'tx_bps' ? -1 : 1;
    const data = props.points.map(point => {
      const val = point.metrics?.[line.key];
      return present(val) ? sign * val : null;
    });
    return {
      name: line.label, type: 'line', data, color: line.color,
      lineStyle: { width: 2 }, areaStyle: network ? { opacity: 0.15 } : undefined,
      symbol: 'circle', symbolSize: (_: unknown, p: { dataIndex: number }) => {
        const i = p.dataIndex;
        return data[i - 1] == null && data[i + 1] == null ? 6 : 0;
      },
      showAllSymbol: true, connectNulls: false,
    };
  });
  const hasData = series.some(s => s.data.some(v => v !== null));
  const option: EChartsCoreOption = {
    animation: false,
    grid: { left: 5, right: 22, top: 46, bottom: 4, containLabel: true },
    legend: { left: 0, top: 0, itemHeight: 8, itemWidth: 12, icon: 'circle', textStyle: { color: 'var(--text-secondary)' } },
    tooltip: {
      trigger: 'axis', renderMode: 'richText', confine: true,
      valueFormatter: (v: unknown) => typeof v === 'number' && Number.isFinite(v) ? format(v) : '—',
    },
    xAxis: {
      type: 'category', data: times.value, boundaryGap: false,
      axisTick: { show: false }, axisLine: { lineStyle: { color: 'var(--border-strong)' } },
      axisLabel: { hideOverlap: true, color: 'var(--text-muted)' },
    },
    yAxis: {
      type: 'value', splitNumber: 4, min: network ? undefined : 0, max: usage ? 100 : undefined,
      splitLine: { lineStyle: { type: 'dashed', color: 'var(--border-line)' } },
      axisLabel: { formatter: format, color: 'var(--text-muted)' },
    }, series,
  };
  return { title: plot.title, option, hasData };
}));
</script>

<template>
  <div class="grid grid-cols-1 lg:grid-cols-2 gap-px bg-(--border-line)">
    <div v-for="chart in charts" :key="chart.title" class="min-w-0 bg-(--bg-surface) px-4 py-4 sm:px-5">
      <h3 class="font-semibold text-sm mb-2">{{ chart.title }}</h3>
      <MonitorChart v-if="chart.hasData" :option="chart.option" />
      <p v-else class="grid min-h-24 place-items-center text-xs text-(--text-muted)">此时段暂无{{ chart.title }}数据</p>
    </div>
  </div>
</template>
