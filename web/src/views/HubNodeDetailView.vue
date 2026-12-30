<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import {
  Cpu,
  Network,
  PauseCircle,
  PlayCircle,
  Radio,
  RefreshCw,
  Save,
  Server,
  ShieldCheck,
  Trash2,
} from 'lucide-vue-next';
import type { HubDetailRes } from '@/types/api';
import { deleteHubApi, drainHubApi, getHubDetailApi, updateHubApi } from '@/api/nodes';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';
import { formatNodeVersion, shortBuildCommit } from '@/utils/nodeVersion';
import PageHeader from '@/components/ui/PageHeader.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import ConfirmModal from '@/components/ui/ConfirmModal.vue';
import FormField from '@/components/ui/FormField.vue';
import HelpTip from '@/components/ui/HelpTip.vue';

const route = useRoute();
const router = useRouter();
const { isSuperAdmin } = useSession();
const toast = useToast();

const hubId = computed(() => String(route.query.id || '').trim());
const detail = ref<HubDetailRes | null>(null);
const loading = ref(false);
const saving = ref(false);
const drainingBusy = ref(false);
const deleteOpen = ref(false);
const deleting = ref(false);

const editForm = reactive({
  hostname: '',
  region: '',
  note: '',
});

const displayHostname = computed(() => {
  const h = detail.value?.hub;
  if (!h) return hubId.value || 'Hub 控制面节点';
  return (h.hostname || h.system_hostname || h.peer_url || h.id).trim();
});

const effectiveLatestVersion = computed(
  () => detail.value?.hub_latest_version || detail.value?.hub_version || '',
);
const effectiveLatestCommit = computed(
  () => detail.value?.hub_latest_commit || detail.value?.hub_build_commit || '',
);

const versionTipLines = computed(() => {
  const d = detail.value;
  if (!d) return [];
  const lines: string[] = [];
  if (effectiveLatestVersion.value) {
    lines.push(
      `集群最新版本：${formatNodeVersion(effectiveLatestVersion.value)}${effectiveLatestCommit.value ? ` (${shortBuildCommit(effectiveLatestCommit.value)})` : ''}`,
    );
  }
  lines.push(
    `当前运行版本：${formatNodeVersion(d.hub.version)}${d.hub.commit ? ` (${shortBuildCommit(d.hub.commit)})` : ''}`,
  );
  if (d.hub_cluster_message) {
    lines.push(`集群共识状态：${d.hub_cluster_message}`);
  }
  return lines;
});

function formatDateTime(ts?: string) {
  if (!ts) return '-';
  const d = new Date(ts);
  if (Number.isNaN(d.getTime())) {
    return ts.slice(0, 19).replace('T', ' ');
  }
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

function roleLabel(role?: string) {
  return role === 'control' ? '纯总控 (control)' : '综合入口 (all)';
}

function syncFormFromDetail() {
  const h = detail.value?.hub;
  if (!h) return;
  editForm.hostname = h.hostname || '';
  editForm.region = h.region || '';
  editForm.note = h.note || '';
}

async function loadDetail(silent = false) {
  if (!hubId.value) return;
  if (!silent) loading.value = true;
  try {
    detail.value = await getHubDetailApi(hubId.value);
    syncFormFromDetail();
  } catch (err) {
    if (!silent) {
      toast.error(err instanceof Error ? err.message : '加载 Hub 控制面节点详情失败');
    }
  } finally {
    if (!silent) loading.value = false;
  }
}

async function saveMeta() {
  const h = detail.value?.hub;
  if (!h) return;
  saving.value = true;
  try {
    await updateHubApi({
      id: h.id,
      hostname: editForm.hostname.trim(),
      region: editForm.region.trim(),
      note: editForm.note.trim(),
    });
    toast.success('已保存 Hub 节点信息并同步全集群');
    await loadDetail(true);
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存 Hub 节点信息失败');
  } finally {
    saving.value = false;
  }
}

async function toggleDraining() {
  const h = detail.value?.hub;
  if (!h) return;
  drainingBusy.value = true;
  try {
    const res = await drainHubApi({ id: h.id, draining: !h.draining });
    toast.success(res.message || (!h.draining ? '已开启 Hub 排空维护' : '已恢复 Hub 对外服务'));
    await loadDetail(true);
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '切换 Hub 排空状态失败');
  } finally {
    drainingBusy.value = false;
  }
}

async function confirmDelete() {
  const h = detail.value?.hub;
  if (!h) return;
  deleting.value = true;
  try {
    const res = await deleteHubApi(h.id);
    toast.success(res.message || `已移除离线 Hub 节点「${displayHostname.value}」`);
    deleteOpen.value = false;
    await router.push('/nodes/hub');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '删除 Hub 节点失败');
  } finally {
    deleting.value = false;
  }
}

watch(hubId, () => void loadDetail());
onMounted(() => void loadDetail());
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <PageHeader
      :title="displayHostname"
      :subtitle="
        detail
          ? `${detail.hub.peer_url || detail.hub.id}${detail.hub.system_hostname ? ` · 系统主机名 ${detail.hub.system_hostname}` : ''}${detail.hub.region ? ` · 地域 ${detail.hub.region}` : ''}`
          : '正在加载 Hub 控制面节点详情...'
      "
      back-to="/nodes/hub"
    >
      <template #badges>
        <StatusBadge v-if="detail" :value="detail.hub.status" />
        <StatusBadge
          v-if="detail"
          :value="detail.hub.role === 'control' ? 'control' : 'public'"
          :label="roleLabel(detail.hub.role)"
        />
        <span
          v-if="detail?.hub.is_current"
          class="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium"
          style="background: var(--info-soft); color: var(--info)"
        >
          当前响应
        </span>
        <span
          v-if="detail?.hub.version"
          class="inline-flex items-center gap-1 px-2 py-0.5 rounded text-xs font-mono-num"
          style="background: var(--bg-subtle); color: var(--text-primary); border: 1px solid var(--border-line)"
        >
          <span>Hub {{ formatNodeVersion(detail.hub.version) }}</span>
          <span v-if="detail.hub.commit" style="color: var(--text-muted)">
            {{ shortBuildCommit(detail.hub.commit) }}
          </span>
          <HelpTip v-if="versionTipLines.length > 0" title="Hub 版本与集群共识" :lines="versionTipLines" />
        </span>
        <span
          v-if="detail?.hub.update_available"
          class="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium"
          style="background: var(--warn-soft); color: var(--warn)"
        >
          可更新
        </span>
        <span
          v-else-if="detail?.hub.online"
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
            :class="detail.hub.draining ? 'deck-btn-primary' : ''"
            :disabled="drainingBusy"
            @click="toggleDraining"
          >
            <PlayCircle v-if="detail.hub.draining" class="w-3.5 h-3.5" />
            <PauseCircle v-else class="w-3.5 h-3.5" />
            <span>{{ detail.hub.draining ? '恢复服务' : '排空维护' }}</span>
          </button>
          <button
            type="button"
            class="deck-btn deck-btn-danger"
            :disabled="detail.hub.is_current || detail.hub.online"
            :title="
              detail.hub.is_current
                ? '不能删除当前正在响应请求的 Hub 实例'
                : detail.hub.online
                  ? '请先排空并停止该 Hub 容器后再删除记录'
                  : '删除该离线 Hub 节点记录'
            "
            @click="deleteOpen = true"
          >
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
        v-if="detail.hub.draining || detail.hub.status === 'draining'"
        class="deck-panel px-4 py-3 flex flex-wrap items-center justify-between gap-2 text-xs"
        style="border-color: var(--warn); background: var(--warn-soft)"
      >
        <div style="color: var(--text-primary)">
          <strong>当前 Hub 控制面节点处于排空维护态（draining）</strong>：<code>/health</code> 返回 HTTP 503，上游反向代理与负载均衡将自动摘除此实例流量；同时多 Hub 共识门禁会暂缓下游自动滚动更新，直至恢复服务或下线。
        </div>
      </div>

      <!-- 概览 KPI 卡片 -->
      <section class="w-full grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-3.5">
        <div class="deck-panel p-4 flex flex-col gap-1.5">
          <div class="flex items-center justify-between text-xs" style="color: var(--text-muted)">
            <span>集群运行模式</span>
            <Server class="w-4 h-4" />
          </div>
          <div class="text-lg font-semibold">
            {{ detail.hub_cluster_mode ? '多 Hub 集群' : '单机模式' }}
          </div>
          <div class="text-[11px] font-mono-num" style="color: var(--text-muted)">
            启动时间：{{ formatDateTime(detail.hub.started_at) }}
          </div>
        </div>

        <div class="deck-panel p-4 flex flex-col gap-1.5">
          <div class="flex items-center justify-between text-xs" style="color: var(--text-muted)">
            <span>集群最新版本</span>
            <ShieldCheck class="w-4 h-4" />
          </div>
          <div class="text-lg font-semibold font-mono-num">
            {{ formatNodeVersion(effectiveLatestVersion) }}
            <span v-if="effectiveLatestCommit" class="text-xs font-normal" style="color: var(--text-muted)">
              {{ shortBuildCommit(effectiveLatestCommit) }}
            </span>
          </div>
          <div class="text-[11px]" style="color: var(--text-muted)">
            {{ detail.hub_cluster_ready ? '版本共识已齐平就绪' : detail.hub_cluster_message || '等待集群齐平' }}
          </div>
        </div>

        <div class="deck-panel p-4 flex flex-col gap-1.5">
          <div class="flex items-center justify-between text-xs" style="color: var(--text-muted)">
            <span>直连算力节点</span>
            <Cpu class="w-4 h-4" />
          </div>
          <div class="text-xl font-semibold font-mono-num">
            {{ detail.hub.connected_agents || 0 }}
          </div>
          <div class="text-[11px]" style="color: var(--text-muted)">
            当前接入本 Hub 副本的 Agent 控制隧道数
          </div>
        </div>

        <div class="deck-panel p-4 flex flex-col gap-1.5">
          <div class="flex items-center justify-between text-xs" style="color: var(--text-muted)">
            <span>直连边缘网关</span>
            <Radio class="w-4 h-4" />
          </div>
          <div class="text-xl font-semibold font-mono-num">
            {{ detail.hub.connected_gateways || 0 }}
          </div>
          <div class="text-[11px] font-mono-num" style="color: var(--text-muted)">
            最近心跳：{{ formatDateTime(detail.hub.updated_at) }}
          </div>
        </div>
      </section>

      <!-- 编辑节点基本信息（主机名、地域、备注） -->
      <section class="deck-panel p-4 flex flex-col gap-3.5">
        <div class="flex items-center justify-between gap-2">
          <h2 class="text-sm font-semibold">节点基本信息（可在线编辑）</h2>
          <span class="text-xs font-mono-num" style="color: var(--text-muted)">
            实例 ID：{{ detail.hub.id }}
          </span>
        </div>
        <form class="flex flex-col gap-3.5" @submit.prevent="saveMeta">
          <div class="grid grid-cols-1 md:grid-cols-3 gap-3.5">
            <FormField
              label="主机名"
              help="用于在控制台展示易读节点名，修改后立即持久化并同步至集群全部 Hub 副本；留空则恢复原始系统主机名。"
            >
              <input
                v-model="editForm.hostname"
                class="deck-input"
                :placeholder="detail.hub.system_hostname || '留空恢复系统默认主机名'"
              />
            </FormField>
            <FormField label="所属地域 / 机房">
              <input v-model="editForm.region" class="deck-input font-mono-num" placeholder="如 cn-home / hk-vps" />
            </FormField>
            <FormField label="备注说明">
              <input v-model="editForm.note" class="deck-input" placeholder="如 主控入口 / 异地容灾副本" />
            </FormField>
          </div>
          <div class="flex items-center justify-between gap-2 pt-1">
            <span class="text-xs font-mono-num" style="color: var(--text-muted)">
              原始系统主机名：{{ detail.hub.system_hostname || '-' }}
            </span>
            <button v-if="isSuperAdmin" type="submit" class="deck-btn deck-btn-primary" :disabled="saving">
              <Save class="w-3.5 h-3.5" />
              <span>{{ saving ? '保存中...' : '保存修改' }}</span>
            </button>
          </div>
        </form>
      </section>

      <!-- 通讯地址与多 IP 池 -->
      <section class="deck-panel p-4 flex flex-col gap-3">
        <div class="flex items-center gap-2">
          <Network class="w-4 h-4" style="color: var(--accent)" />
          <h2 class="text-sm font-semibold">通讯地址与多 IP 候选池</h2>
        </div>
        <div class="grid grid-cols-1 md:grid-cols-2 gap-3 text-xs">
          <div class="rounded-md border p-3 flex flex-col gap-1" style="border-color: var(--border-line)">
            <div style="color: var(--text-muted)">主通讯地址 (Peer URL)</div>
            <div class="font-mono-num break-all font-medium">
              {{ detail.hub.peer_url || detail.hub.id }}
            </div>
          </div>
          <div class="rounded-md border p-3 flex flex-col gap-1" style="border-color: var(--border-line)">
            <div style="color: var(--text-muted)">
              全网候选通讯路径池（共 {{ detail.hub.peer_urls?.length || 0 }} 条）
            </div>
            <div v-if="detail.hub.peer_urls && detail.hub.peer_urls.length > 0" class="flex flex-wrap gap-1.5 pt-0.5">
              <span
                v-for="u in detail.hub.peer_urls"
                :key="u"
                class="px-1.5 py-0.5 rounded font-mono-num text-[11px]"
                style="background: var(--bg-subtle); color: var(--text-secondary)"
              >
                {{ u }}
              </span>
            </div>
            <div v-else style="color: var(--text-muted)">单路径模式（无额外候选地址）</div>
          </div>
        </div>
      </section>

      <!-- 本 Hub 直连的算力节点与边缘网关 -->
      <section class="w-full grid grid-cols-1 xl:grid-cols-2 gap-4">
        <div class="deck-panel overflow-hidden">
          <div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border-line)">
            <h2 class="text-sm font-semibold">本 Hub 直连算力节点</h2>
            <span class="text-xs font-mono-num" style="color: var(--text-muted)">
              {{ detail.connected_agents.length }} 台
            </span>
          </div>
          <EmptyState
            v-if="detail.connected_agents.length === 0"
            title="暂无直连算力节点"
            description="算力节点当前可能连在其他 Hub 副本或尚未上线"
          />
          <div v-else class="deck-table-wrap">
            <table class="deck-table">
              <thead>
                <tr>
                  <th>节点名称</th>
                  <th>节点池</th>
                  <th>地域</th>
                  <th>状态</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="a in detail.connected_agents" :key="a.node_uid">
                  <td class="font-medium">
                    <RouterLink
                      v-if="a.node_id > 0"
                      :to="`/nodes/compute/${a.node_id}`"
                      class="hover:underline"
                      style="color: var(--accent)"
                    >
                      {{ a.name }}
                    </RouterLink>
                    <span v-else>{{ a.name }}</span>
                  </td>
                  <td class="font-mono-num text-xs">{{ a.pool_slug || '-' }}</td>
                  <td class="font-mono-num text-xs">{{ a.region || '-' }}</td>
                  <td><StatusBadge :value="a.status" /></td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>

        <div class="deck-panel overflow-hidden">
          <div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border-line)">
            <h2 class="text-sm font-semibold">本 Hub 直连边缘网关</h2>
            <span class="text-xs font-mono-num" style="color: var(--text-muted)">
              {{ detail.connected_gateways.length }} 台
            </span>
          </div>
          <EmptyState
            v-if="detail.connected_gateways.length === 0"
            title="暂无直连边缘网关"
            description="边缘网关当前可能连在其他 Hub 副本或尚未上线"
          />
          <div v-else class="deck-table-wrap">
            <table class="deck-table">
              <thead>
                <tr>
                  <th>网关名称</th>
                  <th>区域</th>
                  <th>版本</th>
                  <th>状态</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="gw in detail.connected_gateways" :key="gw.gateway_uid">
                  <td class="font-medium">
                    <RouterLink
                      v-if="gw.gateway_id > 0"
                      :to="`/nodes/gateway/${gw.gateway_id}`"
                      class="hover:underline"
                      style="color: var(--accent)"
                    >
                      {{ gw.name }}
                    </RouterLink>
                    <span v-else>{{ gw.name }}</span>
                  </td>
                  <td class="font-mono-num text-xs">{{ gw.region || '全局' }}</td>
                  <td class="font-mono-num text-xs">{{ formatNodeVersion(gw.version) }}</td>
                  <td><StatusBadge :value="gw.status" /></td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </section>
    </template>

    <ConfirmModal
      :open="deleteOpen"
      title="确认删除 Hub 节点记录"
      :message="`确定移除离线 Hub 节点「${displayHostname}」（${detail?.hub.id || ''}）吗？`"
      confirm-text="确认删除"
      danger
      :loading="deleting"
      @close="deleteOpen = false"
      @confirm="confirmDelete"
    />
  </div>
</template>
