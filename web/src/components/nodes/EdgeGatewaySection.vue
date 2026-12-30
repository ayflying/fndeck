<script setup lang="ts">
import { computed, reactive, ref } from 'vue';
import {
  ArrowUpCircle,
  KeyRound,
  PauseCircle,
  Pencil,
  PlayCircle,
  Plus,
  Radio,
  Settings,
  ShieldAlert,
  Trash2,
} from 'lucide-vue-next';
import type { EdgeGatewayItem } from '@/types/api';
import {
  createGatewayApi,
  deleteGatewayApi,
  resetGatewayTokenApi,
  setGatewayDrainingApi,
  updateGatewayApi,
  upgradeAllGatewaysApi,
  upgradeGatewayApi,
} from '@/api/gateways';
import { useToast } from '@/composables/useToast';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import ConfirmModal from '@/components/ui/ConfirmModal.vue';
import FormField from '@/components/ui/FormField.vue';
import HelpTip from '@/components/ui/HelpTip.vue';
import EdgeGatewayDeployModal, { type GatewayTokenInfo } from './EdgeGatewayDeployModal.vue';

const props = defineProps<{
  gateways: EdgeGatewayItem[];
  loading: boolean;
  isSuperAdmin: boolean;
  hubVersion?: string;
  hubBuildCommit?: string;
  autoUpdateEnabled?: boolean;
  autoUpdateBusy?: boolean;
  rolloutRunning?: boolean;
}>();

const emit = defineEmits<{
  (e: 'refresh'): void;
  (e: 'toggleAutoUpdate', enabled: boolean): void;
  (e: 'openAutoUpdateSettings'): void;
  (e: 'upgradeStarted'): void;
}>();

const toast = useToast();

const editorOpen = ref(false);
const saving = ref(false);
const editingGateway = ref<EdgeGatewayItem | null>(null);
const form = reactive({
  name: '',
  region: '',
  public_url: '',
  agent_ws_url: '',
  peer_url: '',
  weight: 100,
  max_agents: 0,
});

const tokenModalOpen = ref(false);
const issuedTokenInfo = ref<GatewayTokenInfo | null>(null);
const deleteTarget = ref<EdgeGatewayItem | null>(null);
const deleting = ref(false);
const busyId = ref<number>(0);
const upgradingId = ref<number>(0);
const upgradingAll = ref(false);

const upgradableCount = computed(
  () =>
    props.gateways.filter(
      (gw) => gw.status === 'online' && gw.update_available && gw.self_update_capable !== false,
    ).length,
);

const onlineCapableCount = computed(
  () => props.gateways.filter((gw) => gw.status === 'online' && gw.self_update_capable !== false).length,
);

function formatVersion(ver?: string) {
  const raw = (ver || '').trim();
  if (!raw) return '-';
  return raw.startsWith('v') ? raw : `v${raw}`;
}

function gatewayVersionTipLines(gw: EdgeGatewayItem): string[] {
  const lines: string[] = [];
  if (props.hubVersion) {
    lines.push(
      `当前 Hub 版本：${formatVersion(props.hubVersion)}${props.hubBuildCommit ? ` (${props.hubBuildCommit})` : ''}`,
    );
  }
  if (gw.running_image) {
    lines.push(`当前镜像：${gw.running_image}`);
  }
  if (gw.self_update_capable) {
    lines.push(`自更新方式：${gw.self_update_method || 'docker'}（保留原镜像源前缀，先排空后重建）`);
  } else if (gw.self_update_hint) {
    lines.push(`未启用自更新：${gw.self_update_hint}`);
  }
  if (gw.update_message) {
    lines.push(`最近状态：${gw.update_message}`);
  }
  return lines;
}

async function handleUpgradeGateway(gw: EdgeGatewayItem) {
  upgradingId.value = gw.id;
  try {
    const res = await upgradeGatewayApi(gw.id);
    if (res.status === 'updating') {
      toast.success(res.message || `已向网关「${gw.name}」下发在线更新指令`);
      emit('upgradeStarted');
    } else if (res.status === 'up_to_date') {
      toast.info(res.message || `网关「${gw.name}」已是最新镜像`);
    } else {
      toast.error(res.message || `网关「${gw.name}」暂不支持在线更新`);
    }
    emit('refresh');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '触发边缘网关更新失败');
  } finally {
    upgradingId.value = 0;
  }
}

async function handleUpgradeAllGateways() {
  upgradingAll.value = true;
  try {
    const res = await upgradeAllGatewaysApi({ force_restart: upgradableCount.value === 0 });
    if (res.started) {
      toast.success(res.message || `已启动 ${res.total} 台边缘网关顺序滚动更新`);
      emit('upgradeStarted');
    } else {
      toast.info(res.message || '当前无可更新的在线边缘网关');
    }
    emit('refresh');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '触发边缘网关批量更新失败');
  } finally {
    upgradingAll.value = false;
  }
}

function openCreateModal() {
  editingGateway.value = null;
  form.name = '';
  form.region = '';
  form.public_url = '';
  form.agent_ws_url = '';
  form.peer_url = '';
  form.weight = 100;
  form.max_agents = 0;
  editorOpen.value = true;
}

function openEditModal(gw: EdgeGatewayItem) {
  editingGateway.value = gw;
  form.name = gw.name;
  form.region = gw.region || '';
  form.public_url = gw.public_url || '';
  form.agent_ws_url = gw.agent_ws_url || '';
  form.peer_url = gw.peer_url || '';
  form.weight = gw.weight || 100;
  form.max_agents = gw.max_agents || 0;
  editorOpen.value = true;
}

// 统一构造创建/更新边缘网关请求体，避免字段裁剪与默认值规则在两处分叉
function buildGatewayPayload() {
  return {
    name: form.name.trim(),
    region: form.region.trim(),
    public_url: form.public_url.trim(),
    agent_ws_url: form.agent_ws_url.trim(),
    peer_url: form.peer_url.trim(),
    weight: Number(form.weight) || 100,
    max_agents: Math.max(0, Number(form.max_agents) || 0),
  };
}

async function submitForm() {
  if (!form.name.trim()) {
    toast.error('请填写网关名称');
    return;
  }
  saving.value = true;
  try {
    const payload = buildGatewayPayload();
    if (editingGateway.value) {
      await updateGatewayApi(editingGateway.value.id, payload);
      toast.success('已更新边缘网关配置并触发 Agent 调度同步');
      editorOpen.value = false;
      emit('refresh');
    } else {
      const res = await createGatewayApi(payload);
      editorOpen.value = false;
      issuedTokenInfo.value = {
        gateway_uid: res.gateway?.gateway_uid || '',
        gateway_token: res.gateway_token,
        connect_path: res.connect_path || '/gateway/connect',
        name: res.gateway?.name || payload.name,
        public_url: res.gateway?.public_url || payload.public_url || '',
      };
      tokenModalOpen.value = true;
      toast.success('已注册边缘网关，请复制下方部署清单并填入该网关的外网入口地址');
      emit('refresh');
    }
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存边缘网关失败');
  } finally {
    saving.value = false;
  }
}

async function toggleDraining(gw: EdgeGatewayItem) {
  busyId.value = gw.id;
  try {
    await setGatewayDrainingApi(gw.id, !gw.draining);
    toast.success(!gw.draining ? `已将「${gw.name}」设为排空维护（/health 返回 503）` : `已恢复「${gw.name}」对外服务`);
    emit('refresh');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '切换排空状态失败');
  } finally {
    busyId.value = 0;
  }
}

async function handleResetToken(gw: EdgeGatewayItem) {
  busyId.value = gw.id;
  try {
    const res = await resetGatewayTokenApi(gw.id);
    issuedTokenInfo.value = {
      gateway_uid: res.gateway_uid || gw.gateway_uid,
      gateway_token: res.gateway_token,
      connect_path: res.connect_path || '/gateway/connect',
      name: gw.name,
      public_url: gw.public_url || metricString(gw, 'reported_public_url'),
    };
    tokenModalOpen.value = true;
    toast.success('已重置网关令牌，旧会话已断开');
    emit('refresh');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '重置令牌失败');
  } finally {
    busyId.value = 0;
  }
}

async function confirmDelete() {
  if (!deleteTarget.value) return;
  deleting.value = true;
  try {
    await deleteGatewayApi(deleteTarget.value.id);
    toast.success(`已移除边缘网关「${deleteTarget.value.name}」`);
    deleteTarget.value = null;
    emit('refresh');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '移除边缘网关失败');
  } finally {
    deleting.value = false;
  }
}

function metricNumber(gw: EdgeGatewayItem, key: string): number {
  const val = gw.metrics?.[key];
  return typeof val === 'number' ? val : 0;
}

function metricString(gw: EdgeGatewayItem, key: string): string {
  const val = gw.metrics?.[key];
  return typeof val === 'string' ? val.trim() : '';
}

function effectiveAgentWsUrl(gw: EdgeGatewayItem): string {
  return gw.agent_ws_url?.trim() || metricString(gw, 'effective_agent_ws_url');
}

function effectivePublicUrl(gw: EdgeGatewayItem): string {
  return gw.public_url?.trim() || metricString(gw, 'reported_public_url');
}

function endpointSourceLabel(gw: EdgeGatewayItem): string {
  if (gw.agent_ws_url?.trim()) return '手动覆盖';
  const src = metricString(gw, 'agent_ws_source');
  if (src === 'reported') return '编排上报';
  if (src === 'auto') return '自动发现';
  return '';
}
</script>

<template>
  <section class="w-full flex flex-col gap-3.5">
    <div class="deck-panel px-4 py-3 flex flex-wrap items-center justify-between gap-3">
      <div class="flex items-center gap-2 flex-wrap">
        <Radio class="w-4 h-4" style="color: var(--accent)" />
        <span class="text-sm font-semibold">边缘入口网关</span>
        <span
          v-if="hubVersion"
          class="text-[11px] font-mono-num px-1.5 py-0.5 rounded"
          style="background: var(--bg-subtle); color: var(--text-muted)"
        >
          Hub {{ formatVersion(hubVersion) }}{{ hubBuildCommit ? ` · ${hubBuildCommit}` : '' }}
        </span>
        <HelpTip
          title="纯边缘零主库入口网关"
          :lines="[
            '独立边缘网关不连数据库与 Redis，仅连 Hub 同步内存路由快照与联防黑名单。',
            '网关挂载 /var/run/docker.sock 后支持自动与一键在线滚动更新：更新前自动进入排空，单台确认重连后再推进下一台，失败自动回滚。',
          ]"
        />
      </div>
      <div v-if="isSuperAdmin" class="flex items-center gap-2 flex-wrap">
        <label
          class="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-md border text-xs cursor-pointer select-none"
          style="border-color: var(--border-line); background: var(--bg-subtle)"
        >
          <input
            type="checkbox"
            :checked="!!autoUpdateEnabled"
            :disabled="autoUpdateBusy"
            @change="emit('toggleAutoUpdate', ($event.target as HTMLInputElement).checked)"
          />
          <span>自动更新</span>
          <HelpTip
            title="边缘网关自动更新"
            :lines="[
              '开启后 Hub 定期巡检：当在线网关版本或提交号落后于 Hub 时，按金丝雀顺序逐台排空并拉取原仓库最新镜像升级。',
              '单台未在等待窗口内重连会立即熔断暂停，保障入口高可用。',
            ]"
          />
        </label>
        <button
          type="button"
          class="deck-btn deck-btn-sm !px-2"
          title="自动更新策略设置"
          @click="emit('openAutoUpdateSettings')"
        >
          <Settings class="w-3.5 h-3.5" />
        </button>
        <button
          type="button"
          class="deck-btn deck-btn-sm"
          :disabled="upgradingAll || rolloutRunning || onlineCapableCount === 0"
          :title="
            onlineCapableCount === 0
              ? '暂无支持自更新的在线网关（需挂载 /var/run/docker.sock）'
              : upgradableCount > 0
                ? `顺序滚动更新 ${upgradableCount} 台待更新网关`
                : '拉取最新镜像并顺序滚动更新全部在线网关'
          "
          @click="handleUpgradeAllGateways"
        >
          <ArrowUpCircle class="w-3.5 h-3.5" :class="{ 'animate-pulse': upgradingAll || rolloutRunning }" />
          <span>{{ rolloutRunning ? '滚动更新中' : upgradableCount > 0 ? `滚动更新 (${upgradableCount})` : '检查更新' }}</span>
        </button>
        <button type="button" class="deck-btn deck-btn-primary" @click="openCreateModal">
          <Plus class="w-3.5 h-3.5" />
          接入边缘网关
        </button>
      </div>
    </div>

    <div class="deck-panel overflow-hidden">
      <EmptyState
        v-if="!loading && gateways.length === 0"
        title="暂未接入独立边缘网关"
        description="点击右上角「接入边缘网关」生成部署配置，上线后 Hub 将自动把在线算力节点调度分配至各边缘入口。"
      />
      <div v-else class="overflow-x-auto">
        <table class="deck-table">
          <thead>
            <tr>
              <th>网关名称 / UID</th>
              <th>状态</th>
              <th>区域 / 权重</th>
              <th>Agent 数据隧道地址</th>
              <th>已连 Agent</th>
              <th>活跃连接</th>
              <th>联防拦截 IP</th>
              <th>日志队列</th>
              <th>版本 / 心跳</th>
              <th class="text-right">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="gw in gateways" :key="gw.id">
              <td>
                <div class="font-medium text-sm">{{ gw.name }}</div>
                <div class="text-xs font-mono-num" style="color: var(--text-muted)">{{ gw.gateway_uid }}</div>
              </td>
              <td>
                <StatusBadge :value="gw.status" />
              </td>
              <td>
                <div class="text-xs">{{ gw.region || '全局' }}</div>
                <div class="text-xs font-mono-num" style="color: var(--text-muted)">权重 {{ gw.weight }}</div>
              </td>
              <td>
                <div class="flex flex-wrap items-center gap-1.5">
                  <span class="text-xs font-mono-num break-all">
                    {{ effectiveAgentWsUrl(gw) || '等待网关上报 / 自动发现' }}
                  </span>
                  <span
                    v-if="endpointSourceLabel(gw)"
                    class="text-[10px] px-1.5 py-0.5 rounded"
                    style="background: var(--accent-soft); color: var(--accent)"
                  >
                    {{ endpointSourceLabel(gw) }}
                  </span>
                </div>
                <div v-if="effectivePublicUrl(gw)" class="text-[11px] font-mono-num" style="color: var(--text-muted)">
                  入口：{{ effectivePublicUrl(gw) }}
                </div>
              </td>
              <td class="font-mono-num text-xs">
                {{ gw.connected_agents }}<span v-if="gw.max_agents > 0" style="color: var(--text-muted)"> / {{ gw.max_agents }}</span>
              </td>
              <td class="font-mono-num text-xs">{{ gw.active_conns }}</td>
              <td>
                <span class="inline-flex items-center gap-1 text-xs font-mono-num">
                  <ShieldAlert class="w-3.5 h-3.5" style="color: var(--warning)" />
                  {{ gw.blocked_ips_count }}
                </span>
              </td>
              <td class="font-mono-num text-xs">
                <div>待发 {{ metricNumber(gw, 'pending_logs') }}</div>
                <div v-if="metricNumber(gw, 'dropped_logs') > 0" class="text-[11px]" style="color: var(--danger)">
                  采样丢弃 {{ metricNumber(gw, 'dropped_logs') }}
                </div>
              </td>
              <td class="font-mono-num text-xs">
                <div class="flex items-center gap-1.5 flex-wrap">
                  <span>{{ formatVersion(gw.version) }}</span>
                  <span v-if="gw.build_commit" class="text-[11px]" style="color: var(--text-muted)">
                    {{ gw.build_commit }}
                  </span>
                  <span v-if="gw.arch" class="text-[11px]" style="color: var(--text-muted)">({{ gw.arch }})</span>
                  <span
                    v-if="gw.update_status === 'updating'"
                    class="px-1.5 py-0.5 rounded text-[10px] font-medium"
                    style="background: var(--accent-soft); color: var(--accent)"
                  >
                    更新中
                  </span>
                  <span
                    v-else-if="gw.update_available"
                    class="px-1.5 py-0.5 rounded text-[10px] font-medium"
                    style="background: var(--warn-soft); color: var(--warn)"
                  >
                    可更新
                  </span>
                  <span
                    v-else-if="gw.update_status === 'failed'"
                    class="px-1.5 py-0.5 rounded text-[10px] font-medium"
                    style="background: var(--danger-soft); color: var(--danger)"
                  >
                    失败
                  </span>
                  <span
                    v-else-if="gw.update_status === 'succeeded'"
                    class="px-1.5 py-0.5 rounded text-[10px] font-medium"
                    style="background: var(--ok-soft); color: var(--ok)"
                  >
                    已更新
                  </span>
                  <HelpTip
                    v-if="gatewayVersionTipLines(gw).length > 0"
                    :title="`网关「${gw.name}」版本与更新`"
                    :lines="gatewayVersionTipLines(gw)"
                  />
                </div>
                <div class="text-[11px]" style="color: var(--text-muted)">{{ gw.last_heartbeat_at || '从未连入' }}</div>
              </td>
              <td class="text-right">
                <div v-if="isSuperAdmin" class="inline-flex items-center justify-end gap-1.5">
                  <button
                    v-if="gw.status === 'online'"
                    type="button"
                    class="deck-btn deck-btn-sm !px-2"
                    :disabled="upgradingId === gw.id || gw.update_status === 'updating' || gw.self_update_capable === false"
                    :title="
                      gw.self_update_capable === false
                        ? gw.self_update_hint || '未挂载 /var/run/docker.sock，无法在线更新'
                        : '先排空并在线更新此网关至最新镜像'
                    "
                    @click="handleUpgradeGateway(gw)"
                  >
                    <ArrowUpCircle
                      class="w-3.5 h-3.5"
                      :class="{ 'animate-pulse': upgradingId === gw.id || gw.update_status === 'updating' }"
                    />
                    <span>更新</span>
                  </button>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm !px-2"
                    :disabled="busyId === gw.id"
                    :title="gw.draining ? '恢复对外服务' : '进入排空维护（/health 返回 503）'"
                    @click="toggleDraining(gw)"
                  >
                    <PlayCircle v-if="gw.draining" class="w-3.5 h-3.5" />
                    <PauseCircle v-else class="w-3.5 h-3.5" />
                    <span>{{ gw.draining ? '恢复' : '排空' }}</span>
                  </button>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm !px-2"
                    :disabled="busyId === gw.id"
                    title="重置令牌并查看部署清单"
                    @click="handleResetToken(gw)"
                  >
                    <KeyRound class="w-3.5 h-3.5" />
                  </button>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm !px-2"
                    title="编辑网关配置"
                    @click="openEditModal(gw)"
                  >
                    <Pencil class="w-3.5 h-3.5" />
                  </button>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                    title="删除边缘网关"
                    @click="deleteTarget = gw"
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

    <!-- 新建/编辑边缘网关弹框 -->
    <BaseModal
      :open="editorOpen"
      :title="editingGateway ? `编辑边缘网关「${editingGateway.name}」` : '接入新边缘网关'"
      @close="editorOpen = false"
    >
      <form class="flex flex-col gap-3.5" @submit.prevent="submitForm">
        <FormField label="网关名称" required>
          <input v-model="form.name" class="deck-input" placeholder="例如：香港公网网关-1" />
        </FormField>
        <div class="grid grid-cols-1 md:grid-cols-3 gap-3">
          <FormField label="区域 / 分组标签">
            <input v-model="form.region" class="deck-input" placeholder="如 cn-hk" />
          </FormField>
          <FormField label="调度权重（1~1000）">
            <input v-model.number="form.weight" type="number" min="1" max="1000" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="最大 Agent 数" hint="0 表示不限">
            <input v-model.number="form.max_agents" type="number" min="0" class="deck-input font-mono-num" />
          </FormField>
        </div>
        <div class="text-xs p-2.5 rounded-md" style="background: var(--accent-soft); color: var(--text-primary)">
          边缘网关启动时仅需填写 <b>1 个 Hub 地址</b>，自动采集本机物理与虚拟组网 IP 池上报给 Hub 并供全网 Agent 并发测速择优。以下地址覆盖项默认无需填写。
        </div>
        <details class="rounded-md border px-3 py-2" style="border-color: var(--border-line)">
          <summary class="text-xs font-medium cursor-pointer select-none" style="color: var(--text-secondary)">
            高级地址覆盖（可选，默认自动发现多 IP 池）
          </summary>
          <div class="flex flex-col gap-3 mt-3">
            <FormField label="公网入口地址（可选）" help="若网关前端有独立公网域名或反代入口可填，留空自动上报宿主机多 IP 池。">
              <input v-model="form.public_url" class="deck-input font-mono-num" placeholder="留空自动发现（如 https://gw.example.com）" />
            </FormField>
            <FormField label="Agent 隧道地址覆盖（可选）" help="仅在需要强制指定单条隧道地址时填写，留空自动下发完整多 IP 候选池。">
              <input v-model="form.agent_ws_url" class="deck-input font-mono-num" placeholder="留空自动下发多 IP 池" />
            </FormField>
            <FormField label="跨网关转发地址（可选）" help="留空自动由网关入口与多 IP 池推导。">
              <input v-model="form.peer_url" class="deck-input font-mono-num" placeholder="留空自动推导" />
            </FormField>
          </div>
        </details>
        <div class="flex justify-end gap-2 pt-2">
          <button type="button" class="deck-btn" @click="editorOpen = false">取消</button>
          <button type="submit" class="deck-btn deck-btn-primary" :disabled="saving">
            {{ saving ? '保存中...' : editingGateway ? '保存修改' : '创建并签发令牌' }}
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
      :open="Boolean(deleteTarget)"
      title="移除边缘网关"
      :message="`确认移除边缘网关「${deleteTarget?.name || ''}」？移除后将立即断开其连接并通知 Agent 摘除对应隧道。`"
      confirm-text="确认移除"
      danger
      :loading="deleting"
      @close="deleteTarget = null"
      @confirm="confirmDelete"
    />
  </section>
</template>
