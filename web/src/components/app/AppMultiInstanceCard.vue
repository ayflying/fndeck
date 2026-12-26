<script setup lang="ts">
import { reactive, ref } from 'vue';
import { Network, Plus, Server, Trash2 } from 'lucide-vue-next';
import type { AppItem, AppPortItem } from '@/types/api';
import { createAppPortApi, deleteAppPortApi } from '@/api/apps';
import { useToast } from '@/composables/useToast';
import StatusBadge from '@/components/ui/StatusBadge.vue';

const props = defineProps<{
  workspace: string;
  app: AppItem;
  disabled?: boolean;
}>();

const emit = defineEmits<{
  (e: 'updated'): void;
}>();

const toast = useToast();
const addingPort = ref(false);
const deletingPortId = ref(0);
const portForm = reactive({
  protocol: 'udp' as 'tcp' | 'udp',
  container_port: 7777,
  public_port: 0,
  note: '',
});

async function addPort() {
  if (props.disabled) return;
  if (!portForm.container_port || portForm.container_port < 1 || portForm.container_port > 65535) {
    toast.error('请填写有效的容器端口（1~65535）');
    return;
  }
  addingPort.value = true;
  try {
    const res = await createAppPortApi(props.workspace, props.app.slug, {
      protocol: portForm.protocol,
      container_port: Number(portForm.container_port),
      public_port: Number(portForm.public_port) || 0,
      note: portForm.note.trim(),
    });
    toast.success(`已暴露 ${res.port.protocol.toUpperCase()} 公网端口 ${res.port.public_port} -> 容器 ${res.port.container_port}`);
    portForm.note = '';
    portForm.public_port = 0;
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '添加四层端口失败');
  } finally {
    addingPort.value = false;
  }
}

async function removePort(p: AppPortItem) {
  if (props.disabled) return;
  deletingPortId.value = p.id;
  try {
    await deleteAppPortApi(props.workspace, props.app.slug, p.id);
    toast.success(`已移除 ${p.protocol.toUpperCase()}/${p.public_port} 端口映射`);
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '移除四层端口失败');
  } finally {
    deletingPortId.value = 0;
  }
}
</script>

<template>
  <div class="w-full grid grid-cols-1 xl:grid-cols-12 gap-4">
    <!-- 跨节点多实例分布与实时副本清单 -->
    <div class="deck-panel p-5 xl:col-span-7 flex flex-col gap-3">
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

    <!-- 四层裸 TCP / UDP(KCP) 端口暴露管理 -->
    <div class="deck-panel p-5 xl:col-span-5 flex flex-col gap-3">
      <div class="flex items-center gap-2">
        <Network class="w-4 h-4" style="color: var(--accent)" />
        <h2 class="text-sm font-semibold">四层裸 TCP / UDP（KCP）端口暴露</h2>
      </div>
      <p class="text-xs" style="color: var(--text-muted)">
        供游戏服（KCP/UDP）、物联网或自定义 TCP 协议直接暴露边缘公网端口（需边缘网关配置 <code class="font-mono-num">FNDECK_L4_PORT_RANGE</code>，NAT 节点自动走 QUIC Datagram 零队头阻塞透传）。
      </p>

      <div class="flex flex-wrap items-center gap-2">
        <select v-model="portForm.protocol" class="deck-select !w-24" :disabled="disabled || addingPort">
          <option value="udp">UDP / KCP</option>
          <option value="tcp">TCP</option>
        </select>
        <input
          v-model.number="portForm.container_port"
          type="number"
          min="1"
          max="65535"
          class="deck-input font-mono-num !w-28"
          placeholder="容器端口"
          :disabled="disabled || addingPort"
        />
        <input
          v-model="portForm.note"
          class="deck-input flex-1 min-w-[110px]"
          placeholder="备注（如 KCP战斗服）"
          :disabled="disabled || addingPort"
        />
        <button type="button" class="deck-btn deck-btn-primary deck-btn-sm" :disabled="disabled || addingPort" @click="addPort">
          <Plus class="w-3.5 h-3.5" />
          暴露端口
        </button>
      </div>

      <div v-if="!app.ports || app.ports.length === 0" class="text-xs py-3 text-center" style="color: var(--text-muted)">
        暂未暴露四层 TCP/UDP 端口（默认仅暴露 HTTP / WebSocket 泛域名入口）。
      </div>

      <div v-else class="flex flex-col gap-2">
        <div
          v-for="p in app.ports"
          :key="p.id"
          class="px-3 py-2 rounded-md border flex items-center justify-between gap-2 text-xs"
          style="border-color: var(--border-line)"
        >
          <div class="flex flex-wrap items-center gap-2 font-mono-num">
            <span class="px-1.5 py-0.5 rounded uppercase font-semibold" style="background: var(--accent-soft); color: var(--accent)">
              {{ p.protocol }}
            </span>
            <span>公网 :{{ p.public_port }} → 容器 :{{ p.container_port }}</span>
            <span v-if="p.note" class="font-sans" style="color: var(--text-muted)">{{ p.note }}</span>
          </div>
          <button
            type="button"
            class="deck-btn deck-btn-sm deck-btn-danger !px-2"
            :disabled="disabled || deletingPortId === p.id"
            title="移除端口映射"
            @click="removePort(p)"
          >
            <Trash2 class="w-3.5 h-3.5" />
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
