<script setup lang="ts">
import { computed, reactive, ref } from 'vue';
import {
  ExternalLink,
  PauseCircle,
  Pencil,
  PlayCircle,
  Plus,
  Settings,
  Trash2,
} from 'lucide-vue-next';
import type { HubInstanceItem } from '@/types/api';
import { deleteHubApi, drainHubApi, updateHubApi } from '@/api/nodes';
import { hubNodeDetailPath } from '@/router';
import { useToast } from '@/composables/useToast';
import { formatLatestVersionBadge, formatNodeVersion, shortBuildCommit } from '@/utils/nodeVersion';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import HelpTip from '@/components/ui/HelpTip.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import ConfirmModal from '@/components/ui/ConfirmModal.vue';
import FormField from '@/components/ui/FormField.vue';
import NodeVersionCell from './NodeVersionCell.vue';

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
  latestVersion?: string;
  latestCommit?: string;
}>();

const emit = defineEmits<{
  (e: 'openAutoUpdateSettings'): void;
  (e: 'addHub'): void;
  (e: 'refresh'): void;
}>();

const toast = useToast();

const effectiveLatestVersion = computed(() => props.latestVersion || props.hubVersion || '');
const effectiveLatestCommit = computed(() => props.latestCommit || props.hubBuildCommit || '');
const latestBadgeText = computed(() =>
  formatLatestVersionBadge(effectiveLatestVersion.value, effectiveLatestCommit.value),
);

const displayExpected = computed(() =>
  Math.max(props.expectedCount || 0, props.instances.length, 1),
);

const totalConnectedAgents = computed(() =>
  props.instances.reduce((sum, item) => sum + (item.online ? item.connected_agents || 0 : 0), 0),
);

const totalConnectedGateways = computed(() =>
  props.instances.reduce((sum, item) => sum + (item.online ? item.connected_gateways || 0 : 0), 0),
);

// 编辑 Hub 节点信息弹框
const editOpen = ref(false);
const savingEdit = ref(false);
const editingHub = ref<HubInstanceItem | null>(null);
const editForm = reactive({
  hostname: '',
  region: '',
  note: '',
});

// 排空与删除状态
const busyHubId = ref('');
const deleteTarget = ref<HubInstanceItem | null>(null);
const deleting = ref(false);

function displayHostname(item: HubInstanceItem): string {
  return (item.hostname || item.system_hostname || item.peer_url || item.id).trim();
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

function isHubUpdateAvailable(item: HubInstanceItem): boolean {
  if (!item.online) return false;
  if (typeof item.update_available === 'boolean') return item.update_available;
  if (effectiveLatestVersion.value && item.version && item.version !== effectiveLatestVersion.value) return true;
  if (effectiveLatestCommit.value && item.commit && item.commit !== effectiveLatestCommit.value) return true;
  return false;
}

function hubVersionTipLines(item: HubInstanceItem): string[] {
  const lines: string[] = [];
  if (effectiveLatestVersion.value) {
    lines.push(
      `集群最新版本：${formatNodeVersion(effectiveLatestVersion.value)}${effectiveLatestCommit.value ? ` (${shortBuildCommit(effectiveLatestCommit.value)})` : ''}`,
    );
  }
  lines.push(
    `当前运行版本：${formatNodeVersion(item.version)}${item.commit ? ` (${shortBuildCommit(item.commit)})` : ''}`,
  );
  if (item.system_hostname && item.system_hostname !== item.hostname) {
    lines.push(`原始系统主机名：${item.system_hostname}`);
  }
  lines.push(
    isHubUpdateAvailable(item)
      ? '该副本版本落后于集群最新副本，请通过容器编排拉取最新 fndeck 镜像并滚动重建。'
      : '该副本已与集群最新版本齐平。',
  );
  return lines;
}

function roleLabel(role?: string) {
  return role === 'control' ? '纯总控 (control)' : '综合入口 (all)';
}

function openEditModal(item: HubInstanceItem) {
  editingHub.value = item;
  editForm.hostname = item.hostname || '';
  editForm.region = item.region || '';
  editForm.note = item.note || '';
  editOpen.value = true;
}

async function saveHubEdit() {
  if (!editingHub.value) return;
  savingEdit.value = true;
  try {
    await updateHubApi({
      id: editingHub.value.id,
      hostname: editForm.hostname.trim(),
      region: editForm.region.trim(),
      note: editForm.note.trim(),
    });
    toast.success('已更新 Hub 控制面节点信息');
    editOpen.value = false;
    emit('refresh');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '更新 Hub 节点信息失败');
  } finally {
    savingEdit.value = false;
  }
}

async function toggleDraining(item: HubInstanceItem) {
  busyHubId.value = item.id;
  try {
    const res = await drainHubApi({ id: item.id, draining: !item.draining });
    toast.success(
      res.message || (!item.draining ? `已将 Hub「${displayHostname(item)}」设为排空维护` : `已恢复 Hub「${displayHostname(item)}」服务`),
    );
    emit('refresh');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '切换 Hub 排空状态失败');
  } finally {
    busyHubId.value = '';
  }
}

async function confirmDeleteHub() {
  if (!deleteTarget.value) return;
  deleting.value = true;
  try {
    const res = await deleteHubApi(deleteTarget.value.id);
    toast.success(res.message || `已删除 Hub 节点「${displayHostname(deleteTarget.value)}」`);
    deleteTarget.value = null;
    emit('refresh');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '删除 Hub 节点失败');
  } finally {
    deleting.value = false;
  }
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
          <span class="text-xs font-medium" style="color: var(--text-muted)">集群最新版本</span>
        </div>
        <div class="text-xl font-semibold font-mono-num flex items-baseline gap-2 flex-wrap">
          <span>{{ formatNodeVersion(effectiveLatestVersion) }}</span>
          <span v-if="effectiveLatestCommit" class="text-xs font-normal" style="color: var(--text-muted)">
            {{ shortBuildCommit(effectiveLatestCommit) }}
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
          <span
            v-if="latestBadgeText"
            class="text-[11px] font-mono-num px-1.5 py-0.5 rounded"
            style="background: var(--bg-subtle); color: var(--text-muted)"
          >
            最新 {{ latestBadgeText }}
          </span>
          <HelpTip
            title="多 Hub 节点发现与维护机制"
            :lines="[
              '每台 Hub 配置共享 Redis 后每 10 秒上报一次心跳并自动出现在本列表中；点击主机名可进入详情编辑别名与地域。',
              '开启排空维护后该 Hub 的 /health 将立即返回 503 供上游反代摘流；已停机离线的副本支持直接删除清理。',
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
              <th>主机名</th>
              <th>实例通讯地址 / ID</th>
              <th>运行角色</th>
              <th>Hub 版本</th>
              <th>直连隧道</th>
              <th>状态</th>
              <th>启动 / 最近心跳</th>
              <th class="text-right">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="item in instances" :key="item.id">
              <td class="font-medium">
                <div class="inline-flex items-center gap-1.5 flex-wrap">
                  <RouterLink
                    :to="hubNodeDetailPath(item.id)"
                    class="hover:underline"
                    style="color: var(--accent)"
                  >
                    {{ displayHostname(item) }}
                  </RouterLink>
                  <span
                    v-if="item.is_current"
                    class="px-1.5 py-0.5 rounded text-[10px] font-medium"
                    style="background: var(--info-soft); color: var(--info)"
                  >
                    当前响应
                  </span>
                </div>
                <div
                  v-if="item.region || item.note"
                  class="text-[11px] truncate max-w-[220px]"
                  style="color: var(--text-muted)"
                >
                  {{ [item.region, item.note].filter(Boolean).join(' · ') }}
                </div>
              </td>
              <td class="font-mono-num text-xs">
                <div class="inline-flex items-center gap-1.5 flex-wrap">
                  <span style="color: var(--text-secondary)">
                    {{ item.peer_url || item.id }}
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
              <td>
                <StatusBadge
                  :value="item.role === 'control' ? 'control' : 'public'"
                  :label="roleLabel(item.role)"
                />
              </td>
              <td class="whitespace-nowrap">
                <NodeVersionCell
                  :version="item.version"
                  :commit="item.commit"
                  :online="item.online"
                  :update-available="isHubUpdateAvailable(item)"
                  :tip-title="`Hub「${displayHostname(item)}」版本状态`"
                  :tip-lines="hubVersionTipLines(item)"
                />
              </td>
              <td class="font-mono-num text-xs" style="color: var(--text-secondary)">
                算力 {{ item.connected_agents || 0 }} · 网关 {{ item.connected_gateways || 0 }}
              </td>
              <td>
                <StatusBadge :value="item.status || (item.online ? (item.draining ? 'draining' : 'online') : 'offline')" />
              </td>
              <td class="font-mono-num text-xs" style="color: var(--text-muted)">
                <div>{{ formatDateTime(item.updated_at) }}</div>
                <div v-if="item.started_at" class="text-[11px] opacity-80">
                  启动 {{ formatDateTime(item.started_at) }}
                </div>
              </td>
              <td class="text-right">
                <div class="inline-flex items-center justify-end gap-1.5">
                  <RouterLink
                    :to="hubNodeDetailPath(item.id)"
                    class="deck-btn deck-btn-sm !px-2"
                    title="查看 Hub 节点详情并编辑主机名等信息"
                  >
                    <ExternalLink class="w-3.5 h-3.5" />
                    <span>详情</span>
                  </RouterLink>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm !px-2"
                    :disabled="busyHubId === item.id"
                    :title="item.draining ? '取消排空并恢复 /health 200 对外服务' : '进入排空维护（/health 返回 503）'"
                    @click="toggleDraining(item)"
                  >
                    <PlayCircle v-if="item.draining" class="w-3.5 h-3.5" />
                    <PauseCircle v-else class="w-3.5 h-3.5" />
                    <span>{{ item.draining ? '恢复' : '排空' }}</span>
                  </button>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm !px-2"
                    title="编辑主机名与备注信息"
                    @click="openEditModal(item)"
                  >
                    <Pencil class="w-3.5 h-3.5" />
                  </button>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                    :disabled="item.is_current || item.online"
                    :title="
                      item.is_current
                        ? '不能删除当前正在响应请求的 Hub 实例'
                        : item.online
                          ? '请先排空并停止该 Hub 容器后再删除记录'
                          : '移除该离线 Hub 节点记录'
                    "
                    @click="deleteTarget = item"
                  >
                    <Trash2 class="w-3.5 h-3.5" />
                  </button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- 编辑 Hub 控制面节点弹框 -->
    <BaseModal
      :open="editOpen"
      :title="editingHub ? `编辑 Hub 节点「${displayHostname(editingHub)}」` : '编辑 Hub 节点'"
      :subtitle="editingHub ? `实例 ID：${editingHub.id}` : ''"
      width="md"
      @close="editOpen = false"
    >
      <form class="flex flex-col gap-3.5" @submit.prevent="saveHubEdit">
        <FormField
          label="主机名"
          help="支持自定义可读主机名（如 fnos-hub-01），留空则自动恢复显示容器/宿主机原始主机名。"
        >
          <input
            v-model="editForm.hostname"
            class="deck-input"
            :placeholder="editingHub?.system_hostname || '留空恢复系统默认主机名'"
          />
        </FormField>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
          <FormField label="所属地域 / 机房（可选）">
            <input v-model="editForm.region" class="deck-input font-mono-num" placeholder="如 cn-home / hk-vps" />
          </FormField>
          <FormField label="备注说明（可选）">
            <input v-model="editForm.note" class="deck-input" placeholder="如 主控入口 / 灾备副本" />
          </FormField>
        </div>
        <div class="flex justify-end gap-2 pt-2">
          <button type="button" class="deck-btn" @click="editOpen = false">取消</button>
          <button type="submit" class="deck-btn deck-btn-primary" :disabled="savingEdit">
            {{ savingEdit ? '保存中...' : '保存修改' }}
          </button>
        </div>
      </form>
    </BaseModal>

    <ConfirmModal
      :open="Boolean(deleteTarget)"
      title="确认删除 Hub 节点记录"
      :message="`确定移除离线 Hub 节点「${deleteTarget ? displayHostname(deleteTarget) : ''}」（${deleteTarget?.id || ''}）吗？将立即清理其集群成员缓存与自定义备注。`"
      confirm-text="确认删除"
      danger
      :loading="deleting"
      @close="deleteTarget = null"
      @confirm="confirmDeleteHub"
    />
  </div>
</template>
