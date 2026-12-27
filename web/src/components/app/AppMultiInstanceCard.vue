<script setup lang="ts">
import { Server } from 'lucide-vue-next';
import type { AppItem } from '@/types/api';
import StatusBadge from '@/components/ui/StatusBadge.vue';

defineProps<{
  workspace: string;
  app: AppItem;
  disabled?: boolean;
}>();
</script>

<template>
  <div class="w-full">
    <!-- 跨节点多实例分布与实时副本清单（统一走边缘网关 HTTP/HTTPS/WebSocket 单入口） -->
    <div class="deck-panel p-5 flex flex-col gap-3">
      <div class="flex items-center justify-between gap-2">
        <div class="flex items-center gap-2">
          <Server class="w-4 h-4" style="color: var(--accent)" />
          <h2 class="text-sm font-semibold">跨节点多实例分布（纯 Docker / K3s 自动弹缩）</h2>
        </div>
        <span class="text-xs font-mono-num" style="color: var(--text-muted)">
          {{ app.deployments?.length || 0 }} 个节点
        </span>
      </div>

      <div v-if="!app.deployments || app.deployments.length === 0" class="text-xs py-4 text-center" style="color: var(--text-muted)">
        暂无多节点实例分布记录，发布版本后将自动在此展示各节点副本与活跃长连接数。
      </div>

      <div v-else class="flex flex-col gap-2.5">
        <div
          v-for="dep in app.deployments"
          :key="dep.id"
          class="p-3 rounded-lg border flex flex-col gap-2"
          style="border-color: var(--border-line)"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex items-center gap-2">
              <span class="text-xs font-semibold">{{ dep.node_name || dep.node_uid }}</span>
              <span class="text-[11px] font-mono-num" style="color: var(--text-muted)">{{ dep.node_uid }}</span>
              <StatusBadge :value="dep.draining ? 'draining' : dep.status" />
            </div>
            <div class="text-xs font-mono-num flex items-center gap-3" style="color: var(--text-muted)">
              <span>副本 {{ dep.ready_replicas }} / {{ dep.max_replicas }}</span>
              <span>连接 {{ dep.active_conns }}</span>
              <span>权重 {{ dep.weight }}</span>
            </div>
          </div>

          <div v-if="dep.instances && dep.instances.length > 0" class="flex flex-wrap gap-1.5">
            <span
              v-for="inst in dep.instances"
              :key="inst.instance_id"
              class="text-[11px] font-mono-num px-2 py-0.5 rounded border"
              style="border-color: var(--border-line); background: var(--surface-subtle)"
            >
              {{ inst.instance_id }} · {{ inst.draining ? '排空中' : inst.running ? '运行中' : '休眠' }} · {{ inst.active_conns }} 连接
            </span>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
