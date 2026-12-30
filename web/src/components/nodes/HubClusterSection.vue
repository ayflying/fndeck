<script setup lang="ts">
import { computed } from 'vue';
import { Plus, Settings } from 'lucide-vue-next';
import type { HubInstanceItem } from '@/types/api';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import HelpTip from '@/components/ui/HelpTip.vue';

const props = defineProps<{
  instances: HubInstanceItem[];
  loading: boolean;
  clusterMode: boolean;
  clusterReady: boolean;
  onlineCount: number;
  expectedCount: number;
  clusterMessage: string;
  hubVersion?: string;
  hubBuildCommit?: string;
}>();

const emit = defineEmits<{
  (e: 'openAutoUpdateSettings'): void;
  (e: 'addHub'): void;
}>();

const displayExpected = computed(() =>
  Math.max(props.expectedCount || 0, props.instances.length, 1),
);

const totalConnectedAgents = computed(() =>
  props.instances.reduce((sum, item) => sum + (item.online ? item.connected_agents || 0 : 0), 0),
);

const totalConnectedGateways = computed(() =>
  props.instances.reduce((sum, item) => sum + (item.online ? item.connected_gateways || 0 : 0), 0),
);

function formatVersion(ver?: string) {
  const raw = (ver || '').trim();
  if (!raw) return '-';
  return raw.startsWith('v') ? raw : `v${raw}`;
}

function shortCommit(commit?: string) {
  const c = (commit || '').trim();
  if (!c) return '';
  return c.length > 7 ? c.slice(0, 7) : c;
}

function formatDateTime(ts?: string) {
  if (!ts) return '-';
  const d = new Date(ts);
  if (Number.isNaN(d.getTime())) {
    return ts.slice(0, 19).replace('T', ' ');
  }
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

function isVersionMismatch(item: HubInstanceItem): boolean {
  if (!item.online) return false;
  if (props.hubVersion && item.version && item.version !== props.hubVersion) return true;
  if (props.hubBuildCommit && item.commit && item.commit !== props.hubBuildCommit) return true;
  return false;
}

function roleLabel(role?: string) {
  return role === 'control' ? '纯总控 (control)' : '综合入口 (all)';
}
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <!-- Hub 集群状态概览卡 -->
    <section class="w-full grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-3.5">
      <div class="deck-panel p-4 flex flex-col gap-2">
        <div class="flex items-center justify-between gap-2">
          <span class="text-xs font-medium" style="color: var(--text-muted)">在线 Hub 副本</span>
          <StatusBadge :value="clusterMode ? 'cluster' : 'standalone'" />
        </div>
        <div class="text-xl font-semibold font-mono-num">
          <span>{{ onlineCount }}</span>
          <span class="text-sm font-normal" style="color: var(--text-muted)">
            / {{ displayExpected }} 台
          </span>
        </div>
        <div class="text-[11px]" style="color: var(--text-muted)">
          {{ clusterMode ? '基于共享 Redis 实时心跳发现（25s 存活 / 5m 成员窗）' : '当前为单机模式，配置 FNDECK_HUB_PEER_URL + Redis 即启用集群' }}
        </div>
      </div>

      <div class="deck-panel p-4 flex flex-col gap-2">
        <div class="flex items-center justify-between gap-2">
          <span class="text-xs font-medium" style="color: var(--text-muted)">版本共识门禁</span>
          <StatusBadge
            :value="clusterReady ? 'healthy' : 'warning'"
            :label="clusterReady ? '已齐平就绪' : '等待齐平'"
          />
        </div>
        <div class="text-sm font-medium leading-snug">
          {{ clusterMessage || (clusterReady ? '全部 Hub 版本已对齐' : '等待集群 Hub 副本齐平') }}
        </div>
      </div>

      <div class="deck-panel p-4 flex flex-col gap-2">
        <div class="flex items-center justify-between gap-2">
          <span class="text-xs font-medium" style="color: var(--text-muted)">当前响应 Hub 版本</span>
        </div>
        <div class="text-xl font-semibold font-mono-num flex items-baseline gap-2 flex-wrap">
          <span>{{ formatVersion(hubVersion) }}</span>
          <span v-if="hubBuildCommit" class="text-xs font-normal" style="color: var(--text-muted)">
            {{ shortCommit(hubBuildCommit) }}
          </span>
        </div>
        <div class="text-[11px]" style="color: var(--text-muted)">
          多副本滚动升级须全部 Hub 版本一致后放行下游组件
        </div>
      </div>

      <div class="deck-panel p-4 flex flex-col gap-2">
        <div class="flex items-center justify-between gap-2">
          <span class="text-xs font-medium" style="color: var(--text-muted)">集群直连控制隧道</span>
        </div>
        <div class="text-xl font-semibold font-mono-num">
          算力 {{ totalConnectedAgents }}
          <span class="text-sm font-normal" style="color: var(--text-muted)">·</span>
          网关 {{ totalConnectedGateways }}
        </div>
        <div class="text-[11px]" style="color: var(--text-muted)">
          全部在线 Hub 副本当前承载的直连 Agent 与边缘网关汇总
        </div>
      </div>
    </section>

    <!-- Hub 节点列表 -->
    <div class="deck-panel overflow-hidden">
      <div
        class="px-4 py-3 border-b flex flex-wrap items-center justify-between gap-2"
        style="border-color: var(--border-line)"
      >
        <div class="flex items-center gap-2 flex-wrap">
          <h2 class="text-sm font-semibold">Hub 控制面节点</h2>
          <HelpTip
            title="多 Hub 节点发现机制"
            :lines="[
              '每台 Hub 配置唯一的 FNDECK_HUB_PEER_URL 与共享 Redis 后，每 10 秒上报一次心跳并自动出现在本列表中。',
              '心跳超过 25 秒未续期即标记为离线，成员记录保留 5 分钟便于排查；重启排空期间会显示「排水中」。',
              '跨副本转发采用 FNDECK_MASTER_KEY 的 HMAC-SHA256 签名校验，请确保所有 Hub 密钥与系统时间一致。',
            ]"
          />
        </div>
        <div class="flex items-center gap-2">
          <button
            type="button"
            class="deck-btn deck-btn-sm"
            title="查看与配置多 Hub 联动自动更新策略"
            @click="emit('openAutoUpdateSettings')"
          >
            <Settings class="w-3.5 h-3.5" />
            <span>自动更新策略</span>
          </button>
          <button
            type="button"
            class="deck-btn deck-btn-sm deck-btn-primary"
            title="生成新 Hub 副本的手动部署清单"
            @click="emit('addHub')"
          >
            <Plus class="w-3.5 h-3.5" />
            <span>新增 Hub</span>
          </button>
        </div>
      </div>

      <EmptyState
        v-if="!loading && instances.length === 0"
        title="暂无 Hub 实例信息"
        description="请刷新页面重新拉取当前 Hub 集群心跳快照"
      />
      <div v-else class="deck-table-wrap">
        <table class="deck-table">
          <thead>
            <tr>
              <th>实例通讯地址 / ID</th>
              <th>主机名</th>
              <th>运行角色</th>
              <th>版本 / Commit</th>
              <th>直连隧道</th>
              <th>状态</th>
              <th>启动时间</th>
              <th>最近心跳</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="item in instances" :key="item.id">
              <td class="font-mono-num text-xs">
                <div class="inline-flex items-center gap-1.5 flex-wrap">
                  <span class="font-medium" style="color: var(--text-primary)">
                    {{ item.peer_url || item.id }}
                  </span>
                  <span
                    v-if="item.is_current"
                    class="px-1.5 py-0.5 rounded text-[10px] font-medium"
                    style="background: var(--info-soft); color: var(--info)"
                  >
                    当前响应
                  </span>
                  <span
                    v-if="(item.peer_urls?.length || 0) > 1"
                    class="inline-flex items-center gap-1 px-1.5 py-0.5 rounded text-[10px] font-medium"
                    style="background: var(--bg-subtle); color: var(--text-secondary)"
                  >
                    <span>{{ item.peer_urls?.length }} 条候选路径</span>
                    <HelpTip
                      title="Hub 多路径通讯 IP 池"
                      :lines="[
                        '其他 Hub、算力节点与边缘网关建连时将并发测速择优，断线自动切换：',
                        ...(item.peer_urls || []),
                      ]"
                    />
                  </span>
                </div>
              </td>
              <td class="font-mono-num text-xs" style="color: var(--text-secondary)">
                {{ item.hostname || '-' }}
              </td>
              <td>
                <StatusBadge
                  :value="item.role === 'control' ? 'control' : 'public'"
                  :label="roleLabel(item.role)"
                />
              </td>
              <td class="font-mono-num text-xs whitespace-nowrap">
                <div class="inline-flex items-center gap-1.5 flex-wrap">
                  <span>{{ formatVersion(item.version) }}</span>
                  <span v-if="item.commit" class="text-[11px]" style="color: var(--text-muted)">
                    {{ shortCommit(item.commit) }}
                  </span>
                  <span
                    v-if="isVersionMismatch(item)"
                    class="px-1.5 py-0.5 rounded text-[10px] font-medium"
                    style="background: var(--warn-soft); color: var(--warn)"
                  >
                    版本不一致
                  </span>
                </div>
              </td>
              <td class="font-mono-num text-xs" style="color: var(--text-secondary)">
                算力 {{ item.connected_agents || 0 }} · 网关 {{ item.connected_gateways || 0 }}
              </td>
              <td>
                <StatusBadge :value="item.status || (item.online ? (item.draining ? 'draining' : 'online') : 'offline')" />
              </td>
              <td class="font-mono-num text-xs" style="color: var(--text-muted)">
                {{ formatDateTime(item.started_at) }}
              </td>
              <td class="font-mono-num text-xs" style="color: var(--text-muted)">
                {{ formatDateTime(item.updated_at) }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</template>
