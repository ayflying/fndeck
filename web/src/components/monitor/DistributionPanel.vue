<script setup lang="ts">
import { computed } from 'vue';
import type { DashboardData } from '@/types/api';
import MonitorChart from './MonitorChart.vue';

const props = withDefaults(defineProps<{ data: DashboardData; range: string; showNodes?: boolean }>(), {
  showNodes: true,
});
const states: Record<string, [string, string]> = {
  running: ['运行中', 'var(--ok)'], static: ['静态托管', '#0ea5e9'], deploying: ['部署中', 'var(--accent)'],
  error: ['异常', 'var(--danger)'], sleeping: ['休眠', '#9176db'], created: ['已创建', 'var(--text-muted)'],
};
const tooltip = { renderMode: 'richText', confine: true };
function pie(title: string, ring: boolean, values: [string, number, string][]) {
  const items = values.filter(([, count]) => count > 0).map(([name, value, color]) => ({ name, value, itemStyle: { color } }));
  return { title, items, option: {
    tooltip: { ...tooltip, formatter: '{b}  {c}（{d}%）' },
    series: [{ type: 'pie', radius: ring ? ['61%', '87%'] : '87%', label: { show: false }, data: items }],
  } };
}
const distributions = computed(() => {
  const list = [
    pie('应用状态', true, Object.entries(props.data.app_statuses || {}).map(([key, count]) => {
      const [name, color] = states[key] ?? [key, 'var(--text-muted)'];
      return [name, count, color];
    })),
  ];
  if (props.showNodes) {
    list.push(
      pie('在线节点类型', false, [['Docker', props.data.docker_online_nodes, 'var(--accent)'], ['K3s', props.data.k3s_online_nodes, '#9176db']]),
    );
  }
  return list;
});
const requests = computed(() => {
  const points = props.data.traffic.series || [];
  const axisLabel = { color: 'var(--text-muted)', hideOverlap: true };
  return {
    tooltip: { ...tooltip, trigger: 'axis' },
    legend: { right: 0, itemWidth: 10, itemHeight: 10, textStyle: { color: 'var(--text-secondary)' } },
    grid: { left: 4, top: 37, right: 8, bottom: 2, containLabel: true },
    xAxis: { type: 'category', data: points.map(p => p.time), axisLabel, axisTick: { show: false } },
    yAxis: { type: 'value', minInterval: 1, splitNumber: 3, axisLabel, splitLine: { lineStyle: { color: 'var(--border-line)' } } },
    series: [
      { type: 'bar', name: '成功', stack: '请求', color: 'var(--accent)', data: points.map(p => p.requests - p.errors) },
      { type: 'bar', name: '错误', stack: '请求', color: 'var(--danger)', data: points.map(p => p.errors) },
    ],
  };
});
</script>

<template>
  <section class="grid grid-cols-1 md:grid-cols-2 gap-4" :class="showNodes ? 'xl:grid-cols-4' : 'xl:grid-cols-3'">
    <div v-for="chart in distributions" :key="chart.title" class="deck-panel p-5">
      <h2 class="font-semibold">{{ chart.title }}</h2>
      <div v-if="chart.items.length" class="flex items-center gap-3 flex-wrap mt-3">
        <MonitorChart class="basis-28 flex-1 max-w-44" :height="132" :option="chart.option" aria-hidden="true" />
        <ul class="flex-1 min-w-24 grid gap-2 text-sm">
          <li v-for="item in chart.items" :key="item.name" class="flex items-center gap-2">
            <span class="size-2 rounded-full" :style="{background:item.itemStyle.color}" />{{ item.name }}
            <strong class="ml-auto">{{ item.value.toLocaleString() }}</strong>
          </li>
        </ul>
      </div>
      <p v-else class="empty">暂无{{ chart.title === '应用状态' ? '应用' : '在线节点' }}</p>
    </div>
    <div class="deck-panel p-5 md:col-span-2">
      <h2 class="font-semibold">每分钟请求结果 <small class="text-(--text-muted) font-normal">{{ range }}</small></h2>
      <MonitorChart v-if="data.traffic.total_requests" :height="150" :option="requests" role="img" :aria-label="`共 ${data.traffic.total_requests} 次请求，其中 ${data.traffic.total_errors} 次错误`" />
      <p v-else class="empty">暂无网关请求</p>
    </div>
  </section>
</template>

<style scoped>
.empty { display: grid; place-items: center; min-height: 120px; color: var(--text-muted); font-size: 14px; }
</style>
