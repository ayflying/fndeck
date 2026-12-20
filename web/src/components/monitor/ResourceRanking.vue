<script setup lang="ts">
import { computed, ref } from 'vue';
import { ArrowDown, ArrowUp, ArrowUpDown } from 'lucide-vue-next';
import type { ResourceNode } from '@/types/api';
import { bytes, gauges, percent, present, usageColor } from './resourceMetrics';

const props = defineProps<{ nodes: ResourceNode[]; uid: string }>();
const emit = defineEmits<{ select: [uid: string] }>();
const sort = ref('cpu_percent');
const desc = ref(true);
const value = (n: ResourceNode, key: string) => n.online ? n.metrics?.[key] : undefined;
const sorted = computed(() => [...props.nodes].sort((a, b) => {
  const x = value(a, sort.value), y = value(b, sort.value);
  if (present(x) && present(y)) return desc.value ? y - x : x - y;
  return Number(present(y)) - Number(present(x));
}));
function orderBy(key: string) {
  desc.value = key === sort.value ? !desc.value : true;
  sort.value = key;
}
</script>

<template>
  <div class="deck-table-wrap max-h-80">
    <table class="deck-table">
      <thead class="sticky top-0">
        <tr>
          <th>服务器 / 节点池</th><th>状态</th>
          <th v-for="g in gauges" :key="g.key" :aria-sort="sort !== g.key ? 'none' : desc ? 'descending' : 'ascending'">
            <button type="button" :class="{ 'text-(--accent)': sort === g.key }" @click="orderBy(g.key)">
              {{ g.label }}
              <component :is="sort !== g.key ? ArrowUpDown : desc ? ArrowDown : ArrowUp" class="size-3.5" />
            </button>
          </th>
          <th>下载 / 上传</th><th>采样时间</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="node in sorted" :key="node.uid" :class="{ selected: uid === node.uid }">
          <td>
            <button type="button" :aria-pressed="uid === node.uid" :title="node.uid" class="text-(--accent) hover:underline" @click="emit('select', node.uid === uid ? '' : node.uid)">
              <span class="max-w-52 truncate">{{ node.name || node.uid }}</span>
            </button>
            <span class="block text-xs text-(--text-muted) max-w-52 truncate">{{ node.pool }}</span>
          </td>
          <td><span :class="node.online ? 'text-(--ok)' : 'text-(--danger)'">{{ node.online ? '在线' : '离线' }}</span></td>
          <td v-for="g in gauges" :key="g.key">
            <span>{{ percent(value(node, g.key)) }}</span>
            <div v-if="present(value(node, g.key))" class="track">
              <div :style="{ width: `${Math.min(100, value(node, g.key) ?? 0)}%`, background: usageColor(value(node, g.key), g.color) }" />
            </div>
          </td>
          <td>{{ bytes(value(node, 'rx_bps'), true) }} / {{ bytes(value(node, 'tx_bps'), true) }}</td>
          <td>{{ node.time ? new Date(node.time * 1000).toLocaleString('zh-CN', { hour12: false }) : '—' }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<style scoped>
button { display: inline-flex; align-items: center; gap: 5px; cursor: pointer; font-weight: 600; }
td { white-space: nowrap; }
.selected { background: var(--accent-soft); }
.track { background: var(--border-line); border-radius: 6px; margin-top: 5px; min-width: 64px; height: 4px; }
.track div { height: 100%; border-radius: inherit; }
</style>
