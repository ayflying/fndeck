<script setup lang="ts">
import { computed } from 'vue';
import type { DashboardData } from '@/types/api';
import ResourceRanking from './ResourceRanking.vue';
import ResourceTrends from './ResourceTrends.vue';
import { capacity, gauges, mean, percent, usageColor } from './resourceMetrics';

const props = defineProps<{ data: DashboardData; uid: string; minutes: number }>();
const emit = defineEmits<{ 'update:uid': [uid: string]; 'update:minutes': [minutes: number] }>();
const ranges = [[15, '15 分钟'], [60, '1 小时'], [360, '6 小时'], [1440, '24 小时']] as const;
const nodes = computed(() => props.data.resources ?? []);
const active = computed(() => nodes.value.filter(n => n.online && (!props.uid || n.uid === props.uid)));
const rings = computed(() => gauges.map(g => {
  const value = mean(active.value, g.key);
  return { ...g, value, tone: usageColor(value, g.color), capacity: capacity(active.value, g.key) };
}));
const load = computed(() => [1, 5, 15].map(period => ({
  period, value: mean(active.value, `load${period}`)?.toFixed(2) ?? '—',
})));
</script>

<template>
  <section class="deck-panel overflow-hidden tabular-nums" aria-label="服务器资源监控">
    <header class="flex items-center justify-between flex-wrap gap-3 p-4 sm:px-5">
      <h2 class="font-semibold">服务器资源监控</h2>
      <div class="controls">
        <select class="deck-select truncate" aria-label="选择监控服务器" :value="uid" @change="emit('update:uid', ($event.target as HTMLSelectElement).value)">
          <option value="">全部服务器</option>
          <option v-for="n in nodes" :key="n.uid" :value="n.uid">{{ n.name || n.uid }} · {{ n.pool }}{{ n.online ? '' : '（离线）' }}</option>
        </select>
        <select class="deck-select" aria-label="资源趋势时段" :value="minutes" @change="emit('update:minutes', Number(($event.target as HTMLSelectElement).value))">
          <option v-for="[value, label] in ranges" :key="value" :value="value">近 {{ label }}</option>
        </select>
      </div>
    </header>
    <p v-if="!nodes.length" class="text-center p-6 text-sm text-(--text-muted)">暂无可查看的服务器</p>
    <template v-else>
      <div class="overview-grid">
        <div v-for="ring in rings" :key="ring.key" class="gauge">
          <div class="dial">
            <svg viewBox="0 0 80 80" fill="none" stroke-width="7" aria-hidden="true">
              <circle cx="40" cy="40" r="35" stroke="var(--border-line)" />
              <circle v-if="ring.value" cx="40" cy="40" r="35" pathLength="100" :stroke="ring.tone" :stroke-dasharray="`${Math.min(100, ring.value)} 100`" transform="rotate(-90 40 40)" stroke-linecap="round" />
            </svg>
            <strong>{{ percent(ring.value) }}</strong>
          </div>
          <div>
            <h3>{{ ring.label }} 使用率</h3>
            <span>{{ active.length ? ring.capacity : '暂无在线服务器' }}</span>
          </div>
        </div>
        <div class="load">
          <h3>系统负载</h3>
          <dl class="flex justify-between gap-2 mt-2">
            <div v-for="item in load" :key="item.period">
              <dt>{{ item.period }} 分钟</dt>
              <dd class="text-base font-semibold text-(--text-primary)">{{ item.value }}</dd>
            </div>
          </dl>
        </div>
      </div>
      <p class="px-4 sm:px-5 pb-3 text-xs text-(--text-muted)">
        <template v-if="!uid">使用率和负载取已上报服务器均值，容量和速率求和。 </template>
        使用率 ≥ 80% 预警，≥ 90% 高危。未采集的指标显示为 —。
      </p>
      <div class="border-y border-(--border-line)">
        <ResourceTrends v-if="data.resource_series?.length" :points="data.resource_series" />
        <p v-else class="text-center p-6 text-sm text-(--text-muted)">此时段暂无历史采样，收到资源数据后将显示趋势。</p>
      </div>
      <h3 class="p-4 sm:px-5">服务器排行 <small class="font-normal text-(--text-muted)">点击列名排序，点击服务器名称切换监控</small></h3>
      <ResourceRanking :nodes="nodes" :uid="uid" @select="emit('update:uid', $event)" />
    </template>
  </section>
</template>

<style scoped>
.controls { display: grid; min-width: 0; grid-template-columns: minmax(0, 225px) auto; gap: 8px; }
.overview-grid { display: grid; border-top: 1px solid var(--border-line); grid-template-columns: repeat(4, minmax(0, 1fr)); }
.gauge, .load { padding: 16px 20px; color: var(--text-secondary); font-size: 13px; align-content: center; }
h3 { color: var(--text-primary); font-size: 14px; font-weight: 600; }
.gauge { display: flex; align-items: center; gap: 14px; }
.gauge h3 { margin-bottom: 4px; }
.dial { position: relative; width: 78px; flex: none; }
.dial strong { position: absolute; inset: 0; display: grid; place-items: center; color: var(--text-primary); font-size: 15px; }
@media (max-width: 1300px) { .overview-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
@media (max-width: 640px) {
  .controls { width: 100%; grid-template-columns: minmax(0, 1fr) auto; }
  .gauge, .load { padding: 12px 6px; text-align: center; font-size: 12px; }
  .gauge { flex-direction: column; gap: 8px; }
  .load dl { flex-direction: column; padding-inline: 6px; }
  .load dl div { display: flex; align-items: center; justify-content: space-between; }
}
</style>
