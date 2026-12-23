<script setup lang="ts">
import { computed } from 'vue';
import { Server, Layers, Activity, Gauge, CircleCheck, TriangleAlert, Info } from 'lucide-vue-next';
import type { DashboardData } from '@/types/api';

const props = withDefaults(
  defineProps<{ data: DashboardData; updated: string; range: string; stale: boolean; showNodes?: boolean }>(),
  { showNodes: true },
);
const fmt = (n: number) => n.toLocaleString('zh-CN');
const status = computed(() => {
  const d = props.data;
  const offline = props.showNodes ? d.total_nodes - d.online_nodes : 0;
  const errors = d.traffic.total_errors;
  const notes = [];
  if (props.showNodes) {
    if (!d.total_nodes) notes.push('尚未接入节点');
    else if (offline) notes.push(`${fmt(offline)} 个节点离线`);
    else notes.push('全部节点在线');
  } else {
    notes.push(`运行中 ${fmt(d.running_apps)} / ${fmt(d.total_apps)} 个应用`);
  }
  if (!d.traffic.total_requests) notes.push(`${props.range}暂无请求`);
  else notes.push(errors ? `${props.range}有 ${fmt(errors)} 次请求错误` : `${props.range}无请求错误`);
  if (props.stale) return { icon: Info, title: '数据未更新', tone: 'warn', notes };
  if (errors || offline) return { icon: TriangleAlert, title: '需要关注', tone: 'danger', notes };
  if (props.showNodes && !d.total_nodes) return { icon: Info, title: '等待接入', tone: 'accent', notes };
  return {
    icon: CircleCheck,
    title: props.showNodes ? (d.traffic.total_requests ? '节点和请求正常' : '节点正常') : (d.traffic.total_requests ? '应用和请求正常' : '应用运行正常'),
    tone: 'ok',
    notes,
  };
});

function successRate(total: number, errors: number) {
  if (!total) return '—';
  const rate = (total - errors) * 100 / total;
  if (errors && rate > 99.99) return '>99.99%';
  if (rate > 0 && rate < 0.01) return '<0.01%';
  return `${+rate.toFixed(2)}%`;
}
const metrics = computed(() => {
  const d = props.data;
  const { total_requests: requests, total_errors: errors, p95_ms } = d.traffic;
  const list = [];
  if (props.showNodes) {
    list.push({ icon: Server, label: '在线节点', value: fmt(d.online_nodes), total: fmt(d.total_nodes), note: `Docker ${fmt(d.docker_online_nodes)} · K3s ${fmt(d.k3s_online_nodes)}`, alert: d.online_nodes < d.total_nodes });
  }
  list.push(
    { icon: Layers, label: '运行中的应用', value: fmt(d.running_apps), total: fmt(d.total_apps), note: `${fmt(d.total_apps - d.running_apps)} 个未运行 · ${fmt(d.total_replicas)} 个副本` },
    { icon: Activity, label: `请求总量 · ${props.range}`, value: fmt(requests), note: requests ? `95% 的请求耗时不超过 ${fmt(p95_ms)} ms` : '暂无耗时数据' },
    { icon: Gauge, label: '请求成功率', value: successRate(requests, errors), note: requests ? `${fmt(errors)} 次错误（HTTP 4xx / 5xx）` : '暂无请求，无法计算', alert: errors > 0 },
  );
  return list;
});
</script>

<template>
  <section class="deck-panel overflow-hidden">
    <div class="summary" :style="{ '--tone': `var(--${status.tone})` }">
      <strong role="status"><component :is="status.icon" class="size-5" />{{ status.title }}</strong>
      <span>{{ status.notes.join(' · ') }}</span>
      <span class="stamp">更新于 {{ updated }} · 每 15 秒刷新</span>
    </div>
    <div class="metrics" :class="{ 'metrics-3': !showNodes }">
      <div v-for="item in metrics" :key="item.label" class="metric">
        <div class="flex items-center gap-2"><component :is="item.icon" class="size-4 text-(--accent)" />{{ item.label }}</div>
        <div class="number" :class="{ alert: item.alert }">{{ item.value }} <small v-if="item.total">/ {{ item.total }}</small></div>
        <div class="note">{{ item.note }}</div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.summary, strong { display: flex; gap: 8px; align-items: center; }
.summary { flex-wrap: wrap; padding: 14px 20px; column-gap: 16px; background: color-mix(in srgb, var(--tone) 6%, transparent); }
strong { color: var(--tone); font-size: 15px; }
.summary, .metric { font-size: 14px; color: var(--text-secondary); }
.stamp { margin-inline-start: auto; font-size: 12px; }
.metrics { display: grid; grid-template-columns: repeat(4,minmax(0,1fr)); gap: 1px; padding-top: 1px; background: var(--border-line); }
.metrics.metrics-3 { grid-template-columns: repeat(3,minmax(0,1fr)); }
.metric { padding: 18px 20px; background: var(--bg-surface); overflow-wrap: anywhere; }
.number { font-size: clamp(26px,2vw,34px); font-weight: 650; letter-spacing: -.035em; line-height: 1.25; color: var(--text-primary); margin: 8px 0; }
.alert { color: var(--danger); }
small { font-size: 16px; font-weight: 500; color: var(--text-muted); }
.note { font-size: 13px; }
@media(max-width: 1199px) { .metrics, .metrics.metrics-3 { grid-template-columns: repeat(2,minmax(0,1fr)); } }
@media(max-width: 640px) { .summary { align-items: flex-start; flex-direction: column; } .stamp { margin: 0; } .metric { font-size: 13px; padding: 12px; } .note { font-size: 12px; } }
</style>
