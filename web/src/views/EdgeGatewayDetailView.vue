<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import {
  Activity,
  ArrowUpCircle,
  Cpu,
  KeyRound,
  Network,
  PauseCircle,
  Pencil,
  PlayCircle,
  Radio,
  RefreshCw,
  ShieldAlert,
  Trash2,
} from 'lucide-vue-next';
import type { EdgeGatewayDetailRes } from '@/types/api';
import {
  deleteGatewayApi,
  getGatewayDetailApi,
  resetGatewayTokenApi,
  setGatewayDrainingApi,
  updateGatewayApi,
  upgradeGatewayApi,
} from '@/api/gateways';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';
import { formatNodeVersion, shortBuildCommit } from '@/utils/nodeVersion';
import PageHeader from '@/components/ui/PageHeader.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import ConfirmModal from '@/components/ui/ConfirmModal.vue';
import FormField from '@/components/ui/FormField.vue';
import HelpTip from '@/components/ui/HelpTip.vue';
import EdgeGatewayDeployModal, { type GatewayTokenInfo } from '@/components/nodes/EdgeGatewayDeployModal.vue';

const route = useRoute();
const router = useRouter();
const { isSuperAdmin } = useSession();
const toast = useToast();

const gatewayId = computed(() => Number(route.params.id || 0));
const detail = ref<EdgeGatewayDetailRes | null>(null);
const loading = ref(false);
const busy = ref(false);
const upgrading = ref(false);
const editOpen = ref(false);
const savingEdit = ref(false);
const deleteOpen = ref(false);
const deleting = ref(false);
const tokenModalOpen = ref(false);
const issuedTokenInfo = ref<GatewayTokenInfo | null>(null);
let pollTimer: ReturnType<typeof setInterval> | null = null;

const editForm = reactive({
  name: '',
  region: '',
  public_url: '',
  agent_ws_url: '',
  peer_url: '',
  weight: 100,
  max_agents: 0,
});

const effectivePublicUrl = computed(() => {
  const d = detail.value;
  if (!d) return '';
  return d.gateway.public_url?.trim() || d.reported_public_url?.trim() || '';
});

const endpointSourceLabel = computed(() => {
  const d = detail.value;
  if (!d) return '';
  if (d.gateway.agent_ws_url?.trim() || d.agent_ws_source === 'manual') return '手动覆盖';
  if (d.agent_ws_source === 'reported') return '编排上报';
  if (d.agent_ws_source === 'auto') return '自动发现';
  return '';
});

const versionTipLines = computed(() => {
  const d = detail.value;
  if (!d) return [];
  const lines: string[] = [];
  if (d.hub_version) {
    lines.push(
      `最新版本：${formatNodeVersion(d.hub_version)}${d.hub_build_commit ? ` (${shortBuildCommit(d.hub_build_commit)})` : ''}`,
    );
  }
  if (d.gateway.running_image) {
    lines.push(`当前镜像：${d.gateway.running_image}`);
  }
  if (d.gateway.self_update_capable) {
    lines.push(`自更新方式：${d.gateway.self_update_method || 'docker'}（先排空摘流再重建，失败自动回滚）`);
  } else if (d.gateway.self_update_hint) {
    lines.push(`未启用自更新：${d.gateway.self_update_hint}`);
  }
  if (d.gateway.update_message) {
    lines.push(`最近状态：${d.gateway.update_message}`);
  }
  return lines;
});

function stopPolling() {
  if (pollTimer) {
    clearInterval(pollTimer);
    pollTimer = null;
  }
}

function ensurePolling() {
  if (pollTimer) return;
  pollTimer = setInterval(() => {
    void loadDetail(true);
  }, 4000);
}

async function loadDetail(silent = false) {
  if (!gatewayId.value) return;
  if (!silent) loading.value = true;
  try {
    detail.value = await getGatewayDetailApi(gatewayId.value);
    if (detail.value?.gateway.update_status === 'updating') {
      ensurePolling();
    } else {
      stopPolling();
    }
  } catch (err) {
    if (!silent) {
      toast.error(err instanceof Error ? err.message : '加载边缘网关详情失败');
    }
  } finally {
    if (!silent) loading.value = false;
  }
}

function openEditModal() {
  const gw = detail.value?.gateway;
  if (!gw) return;
  editForm.name = gw.name;
  editForm.region = gw.region || '';
  editForm.public_url = gw.public_url || '';
  editForm.agent_ws_url = gw.agent_ws_url || '';
  editForm.peer_url = gw.peer_url || '';
  editForm.weight = gw.weight || 100;
  editForm.max_agents = gw.max_agents || 0;
  editOpen.value = true;
}

async function saveEdit() {
  const gw = detail.value?.gateway;
  if (!gw) return;
  if (!editForm.name.trim()) {
    toast.error('请填写网关名称');
    return;
  }
  savingEdit.value = true;
  try {
    await updateGatewayApi(gw.id, {
      name: editForm.name.trim(),
      region: editForm.region.trim(),
      public_url: editForm.public_url.trim(),
      agent_ws_url: editForm.agent_ws_url.trim(),
      peer_url: editForm.peer_url.trim(),
      weight: Number(editForm.weight) || 100,
      max_agents: Math.max(0, Number(editForm.max_agents) || 0),
    });
    toast.success('已更新边缘网关配置并触发 Agent 调度同步');
    editOpen.value = false;
    await loadDetail(true);
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存边缘网关配置失败');
  } finally {
    savingEdit.value = false;
  }
}

async function toggleDraining() {
  const gw = detail.value?.gateway;
  if (!gw) return;
  busy.value = true;
  try {
    await setGatewayDrainingApi(gw.id, !gw.draining);
    toast.success(!gw.draining ? `已将「${gw.name}」设为排空维护（/health 返回 503）` : `已恢复「${gw.name}」对外服务`);
    await loadDetail(true);
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '切换排空状态失败');
  } finally {
    busy.value = false;
  }
}

async function handleUpgrade() {
  const gw = detail.value?.gateway;
  if (!gw) return;
  upgrading.value = true;
  try {
    const res = await upgradeGatewayApi(gw.id);
    if (res.status === 'updating') {
      toast.success(res.message || '已下发边缘网关在线更新指令');
      ensurePolling();
    } else if (res.status === 'up_to_date') {
      toast.info(res.message || '边缘网关已是最新镜像');
    } else {
      toast.error(res.message || '该网关暂不支持在线更新');
    }
    await loadDetail(true);
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '触发边缘网关更新失败');
  } finally {
    upgrading.value = false;
  }
}

async function handleResetToken() {
  const gw = detail.value?.gateway;
  if (!gw) return;
  busy.value = true;
  try {
    const res = await resetGatewayTokenApi(gw.id);
    issuedTokenInfo.value = {
      gateway_uid: res.gateway_uid || gw.gateway_uid,
      gateway_token: res.gateway_token,
      connect_path: res.connect_path || '/gateway/connect',
      name: gw.name,
      public_url: effectivePublicUrl.value,
    };
    tokenModalOpen.value = true;
    toast.success('已重置网关令牌，旧会话已断开');
    await loadDetail(true);
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '重置令牌失败');
  } finally {
    busy.value = false;
  }
}

async function confirmDelete() {
  const gw = detail.value?.gateway;
  if (!gw) return;
  deleting.value = true;
  try {
    await deleteGatewayApi(gw.id);
    toast.success(`已移除边缘网关「${gw.name}」`);
    deleteOpen.value = false;
    await router.push('/nodes/gateway');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '移除边缘网关失败');
  } finally {
    deleting.value = false;
  }
}

watch(gatewayId, () => void loadDetail());
onMounted(() => void loadDetail());
onBeforeUnmount(() => stopPolling());
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <PageHeader
      :title="detail?.gateway.name || `边缘网关 #${gatewayId}`"
      :subtitle="
        detail
          ? `${detail.gateway.gateway_uid} · 区域 ${detail.gateway.region || '全局'} · 权重 ${detail.gateway.weight} · 架构 ${detail.gateway.arch || '-'}${effectivePublicUrl ? ` · 入口 ${effectivePublicUrl}` : ''}`
          : '正在加载边缘网关详情...'
      "
      back-to="/nodes/gateway"
    >
      <template #badges>
        <StatusBadge v-if="detail" :value="detail.gateway.status" />
        <span
          v-if="detail?.gateway.version"
          class="inline-flex items-center gap-1 px-2 py-0.5 rounded text-xs font-mono-num"
          style="background: var(--bg-subtle); color: var(--text-primary); border: 1px solid var(--border-line)"
        >
          <span>Gateway {{ formatNodeVersion(detail.gateway.version) }}</span>
          <span v-if="detail.gateway.build_commit" style="color: var(--text-muted)">
            {{ shortBuildCommit(detail.gateway.build_commit) }}
          </span>
          <HelpTip v-if="versionTipLines.length > 0" title="边缘网关版本与自动更新" :lines="versionTipLines" />
        </span>
        <span
          v-if="detail?.gateway.update_status === 'updating'"
          class="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium"
          style="background: var(--accent-soft); color: var(--accent)"
        >
          更新中
        </span>
        <span
          v-else-if="detail?.gateway.update_available"
          class="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium"
          style="background: var(--warn-soft); color: var(--warn)"
        >
          有新版本
        </span>
        <span
          v-else-if="detail?.gateway.update_status === 'failed'"
          class="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium"
          style="background: var(--danger-soft); color: var(--danger)"
        >
          更新失败
        </span>
        <span
          v-else-if="detail && (detail.tunnel_alive || detail.gateway.status === 'online')"
          class="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium"
          style="background: var(--ok-soft); color: var(--ok)"
        >
          已是最新
        </span>
      </template>

      <template #actions>
        <template v-if="isSuperAdmin && detail">
          <button
            type="button"
            class="deck-btn"
            :class="detail.gateway.draining ? 'deck-btn-primary' : ''"
            :disabled="busy"
            @click="toggleDraining"
          >
            <PlayCircle v-if="detail.gateway.draining" class="w-3.5 h-3.5" />
            <PauseCircle v-else class="w-3.5 h-3.5" />
            <span>{{ detail.gateway.draining ? '恢复服务' : '排空维护' }}</span>
          </button>
          <button
            v-if="detail.tunnel_alive || detail.gateway.status === 'online'"
            type="button"
            class="deck-btn"
            :disabled="upgrading || detail.gateway.update_status === 'updating' || detail.gateway.self_update_capable === false"
            :title="
              detail.gateway.self_update_capable === false
                ? detail.gateway.self_update_hint || '当前网关不支持在线更新'
                : '先排空并在线拉取最新镜像更新此网关'
            "
            @click="handleUpgrade"
          >
            <ArrowUpCircle
              class="w-3.5 h-3.5"
              :class="{ 'animate-pulse': upgrading || detail.gateway.update_status === 'updating' }"
            />
            <span>{{ detail.gateway.update_status === 'updating' ? '更新中...' : '更新网关' }}</span>
          </button>
          <button type="button" class="deck-btn" @click="openEditModal">
            <Pencil class="w-3.5 h-3.5" />
            <span>编辑</span>
          </button>
          <button type="button" class="deck-btn" :disabled="busy" @click="handleResetToken">
            <KeyRound class="w-3.5 h-3.5" />
            <span>重置令牌</span>
          </button>
          <button type="button" class="deck-btn deck-btn-danger" @click="deleteOpen = true">
            <Trash2 class="w-3.5 h-3.5" />
            <span>删除</span>
          </button>
        </template>
        <button type="button" class="deck-btn" :disabled="loading" @click="loadDetail()">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          <span>刷新</span>
        </button>
      </template>
    </PageHeader>

    <template v-if="detail">
      <!-- 排空维护提示条 -->
      <div
        v-if="detail.gateway.draining || detail.gateway.status === 'draining'"
        class="deck-panel px-4 py-3 flex flex-wrap items-center justify-between gap-2 text-xs"
        style="border-color: var(--warn); background: var(--warn-soft)"
      >
        <div style="color: var(--text-primary)">
          <strong>当前边缘网关处于排空维护态（draining）</strong>：<code>/health</code> 返回 HTTP 503 供上游反代/LB 摘流，同时停止向新算力节点分配该网关数据隧道。
        </div>
      </div>

      <!-- 核心运行指标 KPI 卡 -->
      <section class="w-full grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-3.5">
        <div class="deck-panel p-4 flex flex-col gap-1.5">
          <div class="flex items-center justify-between text-xs" style="color: var(--text-muted)">
            <span>已连算力节点</span>
            <Cpu class="w-4 h-4" />
          </div>
          <div class="text-xl font-semibold font-mono-num">
            {{ detail.gateway.connected_agents }}
            <span class="text-sm font-normal" style="color: var(--text-muted)">
              / {{ detail.gateway.max_agents > 0 ? detail.gateway.max_agents : '不限' }}
            </span>
          </div>
          <div class="text-[11px]" style="color: var(--text-muted)">
            控制面会话：{{ detail.tunnel_alive ? '在线' : '断开' }}
          </div>
        </div>

        <div class="deck-panel p-4 flex flex-col gap-1.5">
          <div class="flex items-center justify-between text-xs" style="color: var(--text-muted)">
            <span>活跃公网连接</span>
            <Activity class="w-4 h-4" />
          </div>
          <div class="text-xl font-semibold font-mono-num">
            {{ detail.gateway.active_conns }}
          </div>
          <div class="text-[11px] font-mono-num" style="color: var(--text-muted)">
            活跃长连接（WS / SSE）：{{ detail.active_long_conns }}
          </div>
        </div>

        <div class="deck-panel p-4 flex flex-col gap-1.5">
          <div class="flex items-center justify-between text-xs" style="color: var(--text-muted)">
            <span>联防拦截 IP</span>
            <ShieldAlert class="w-4 h-4" style="color: var(--warn)" />
          </div>
          <div class="text-xl font-semibold font-mono-num">
            {{ detail.gateway.blocked_ips_count }}
          </div>
          <div class="text-[11px]" style="color: var(--text-muted)">
            边缘 CC 清洗与全网同步黑名单实时生效数
          </div>
        </div>

        <div class="deck-panel p-4 flex flex-col gap-1.5">
          <div class="flex items-center justify-between text-xs" style="color: var(--text-muted)">
            <span>日志上报队列</span>
            <Network class="w-4 h-4" />
          </div>
          <div class="text-xl font-semibold font-mono-num">
            {{ detail.pending_logs }}
          </div>
          <div class="text-[11px] font-mono-num" :style="{ color: detail.dropped_logs > 0 ? 'var(--danger)' : 'var(--text-muted)' }">
            采样 / 过载丢弃：{{ detail.dropped_logs }}
          </div>
        </div>
      </section>

      <!-- 通讯地址池与运行环境信息 -->
      <section class="deck-panel p-4 flex flex-col gap-3">
        <div class="flex items-center justify-between gap-2">
          <div class="flex items-center gap-2">
            <Radio class="w-4 h-4" style="color: var(--accent)" />
            <h2 class="text-sm font-semibold">入口路由与多 IP 候选池</h2>
          </div>
          <span class="text-xs font-mono-num" style="color: var(--text-muted)">
            最近心跳：{{ detail.gateway.last_heartbeat_at || '从未连入' }}
          </span>
        </div>

        <div class="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-3 text-xs">
          <div class="rounded-md border p-3 flex flex-col gap-1" style="border-color: var(--border-line)">
            <div class="flex items-center gap-1.5" style="color: var(--text-muted)">
              <span>生效 Agent 隧道地址</span>
              <span
                v-if="endpointSourceLabel"
                class="px-1.5 py-0.5 rounded text-[10px]"
                style="background: var(--accent-soft); color: var(--accent)"
              >
                {{ endpointSourceLabel }}
              </span>
            </div>
            <div class="font-mono-num break-all font-medium">
              {{ detail.effective_agent_ws_url || '等待网关上报 / 自动发现' }}
            </div>
          </div>

          <div class="rounded-md border p-3 flex flex-col gap-1" style="border-color: var(--border-line)">
            <div style="color: var(--text-muted)">公网入口展示地址</div>
            <div class="font-mono-num break-all font-medium">
              {{ effectivePublicUrl || '-' }}
            </div>
          </div>

          <div class="rounded-md border p-3 flex flex-col gap-1" style="border-color: var(--border-line)">
            <div style="color: var(--text-muted)">跨网关兜底转发地址</div>
            <div class="font-mono-num break-all font-medium">
              {{ detail.effective_peer_url || '-' }}
            </div>
          </div>

          <div class="rounded-md border p-3 flex flex-col gap-1" style="border-color: var(--border-line)">
            <div style="color: var(--text-muted)">运行镜像</div>
            <div class="font-mono-num break-all">
              {{ detail.gateway.running_image || '-' }}
            </div>
          </div>

          <div class="rounded-md border p-3 flex flex-col gap-1" style="border-color: var(--border-line)">
            <div style="color: var(--text-muted)">在线自更新能力</div>
            <div class="font-medium">
              {{ detail.gateway.self_update_capable ? `已就绪（${detail.gateway.self_update_method || 'docker'}）` : '未启用' }}
            </div>
            <div v-if="!detail.gateway.self_update_capable && detail.gateway.self_update_hint" class="text-[11px]" style="color: var(--text-muted)">
              {{ detail.gateway.self_update_hint }}
            </div>
          </div>

          <div class="rounded-md border p-3 flex flex-col gap-1" style="border-color: var(--border-line)">
            <div style="color: var(--text-muted)">探测上报宿主机多 IP 池</div>
            <div v-if="detail.host_ips.length > 0" class="flex flex-wrap gap-1.5 pt-0.5">
              <span
                v-for="ip in detail.host_ips"
                :key="ip"
                class="px-1.5 py-0.5 rounded font-mono-num text-[11px]"
                style="background: var(--bg-subtle); color: var(--text-secondary)"
              >
                {{ ip }}
              </span>
            </div>
            <div v-else style="color: var(--text-muted)">暂未上报候选 IP</div>
          </div>
        </div>
      </section>

      <!-- 已连入该网关的算力节点 -->
      <section class="deck-panel overflow-hidden">
        <div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border-line)">
          <h2 class="text-sm font-semibold">已连入该网关的算力节点</h2>
          <span class="text-xs font-mono-num" style="color: var(--text-muted)">
            共 {{ detail.connected_agents.length }} 台
          </span>
        </div>
        <EmptyState
          v-if="detail.connected_agents.length === 0"
          title="当前暂无算力节点接入此边缘网关"
          description="当在线算力节点与该网关建立数据隧道后，将实时展示在此列表中"
        />
        <div v-else class="deck-table-wrap">
          <table class="deck-table">
            <thead>
              <tr>
                <th>节点名称</th>
                <th>节点 UID</th>
                <th>归属节点池</th>
                <th>所属地域</th>
                <th>架构</th>
                <th>状态</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="agent in detail.connected_agents" :key="agent.node_uid">
                <td class="font-medium">
                  <RouterLink
                    v-if="agent.node_id > 0"
                    :to="`/nodes/compute/${agent.node_id}`"
                    class="hover:underline"
                    style="color: var(--accent)"
                  >
                    {{ agent.name }}
                  </RouterLink>
                  <span v-else>{{ agent.name }}</span>
                </td>
                <td class="font-mono-num text-xs" style="color: var(--text-muted)">{{ agent.node_uid }}</td>
                <td class="font-mono-num text-xs">{{ agent.pool_slug || '-' }}</td>
                <td class="font-mono-num text-xs">{{ agent.region || '-' }}</td>
                <td class="font-mono-num text-xs">{{ agent.arch || '-' }}</td>
                <td><StatusBadge :value="agent.status" /></td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>
    </template>

    <!-- 编辑边缘网关弹框 -->
    <BaseModal
      :open="editOpen"
      :title="detail ? `编辑边缘网关「${detail.gateway.name}」` : '编辑边缘网关'"
      @close="editOpen = false"
    >
      <form class="flex flex-col gap-3.5" @submit.prevent="saveEdit">
        <FormField label="网关名称" required>
          <input v-model="editForm.name" class="deck-input" placeholder="例如：香港公网网关-1" />
        </FormField>
        <div class="grid grid-cols-1 md:grid-cols-3 gap-3">
          <FormField label="区域 / 分组标签">
            <input v-model="editForm.region" class="deck-input" placeholder="如 cn-hk" />
          </FormField>
          <FormField label="调度权重（1~1000）">
            <input v-model.number="editForm.weight" type="number" min="1" max="1000" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="最大 Agent 数" help="0 表示不限">
            <input v-model.number="editForm.max_agents" type="number" min="0" class="deck-input font-mono-num" />
          </FormField>
        </div>
        <details class="rounded-md border px-3 py-2" style="border-color: var(--border-line)">
          <summary class="text-xs font-medium cursor-pointer select-none" style="color: var(--text-secondary)">
            高级地址覆盖（可选，默认自动发现多 IP 池）
          </summary>
          <div class="flex flex-col gap-3 mt-3">
            <FormField label="公网入口地址（可选）">
              <input v-model="editForm.public_url" class="deck-input font-mono-num" placeholder="留空自动发现" />
            </FormField>
            <FormField label="Agent 隧道地址覆盖（可选）">
              <input v-model="editForm.agent_ws_url" class="deck-input font-mono-num" placeholder="留空自动下发多 IP 池" />
            </FormField>
            <FormField label="跨网关转发地址（可选）">
              <input v-model="editForm.peer_url" class="deck-input font-mono-num" placeholder="留空自动推导" />
            </FormField>
          </div>
        </details>
        <div class="flex justify-end gap-2 pt-2">
          <button type="button" class="deck-btn" @click="editOpen = false">取消</button>
          <button type="submit" class="deck-btn deck-btn-primary" :disabled="savingEdit">
            {{ savingEdit ? '保存中...' : '保存修改' }}
          </button>
        </div>
      </form>
    </BaseModal>

    <EdgeGatewayDeployModal
      :open="tokenModalOpen"
      :token-info="issuedTokenInfo"
      @close="tokenModalOpen = false"
    />

    <ConfirmModal
      :open="deleteOpen"
      title="移除边缘网关"
      :message="`确认移除边缘网关「${detail?.gateway.name || ''}」？移除后将立即断开其连接并通知 Agent 摘除对应隧道。`"
      confirm-text="确认移除"
      danger
      :loading="deleting"
      @close="deleteOpen = false"
      @confirm="confirmDelete"
    />
  </div>
</template>
