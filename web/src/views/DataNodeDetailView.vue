<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { appDetailPath } from '@/router';
import {
  Activity,
  ArrowLeftRight,
  ArrowRightLeft,
  Cpu,
  Database,
  GitBranchPlus,
  HardDrive,
  Layers,
  Loader2,
  RefreshCw,
  Server,
  SlidersHorizontal,
  Terminal,
  Trash2,
} from 'lucide-vue-next';
import type { DataNodeAppMigrationItem, DataNodeDetailRes, DataNodeMemberDetail } from '@/types/api';
import { getDataNodeDetailApi, listDataNodeMigrationsApi, removeDataNodeMemberApi } from '@/api/datapools';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';
import PageHeader from '@/components/ui/PageHeader.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import ConfirmModal from '@/components/ui/ConfirmModal.vue';
import DataNodeMemberModal from '@/components/nodes/DataNodeMemberModal.vue';
import DataNodeMigrateModal from '@/components/nodes/DataNodeMigrateModal.vue';
import ManagedNodeConfigModal from '@/components/nodes/ManagedNodeConfigModal.vue';
import SwitchRoleModal from '@/components/nodes/SwitchRoleModal.vue';
import DataNodeProvisionLogModal from '@/components/nodes/DataNodeProvisionLogModal.vue';

const route = useRoute();
const router = useRouter();
const { isSuperAdmin } = useSession();
const toast = useToast();

const engineType = computed<'pg' | 'redis'>(() => (route.params.engine === 'redis' ? 'redis' : 'pg'));
const nodeId = computed(() => Number(route.params.id || 0));
const backPath = computed(() => `/nodes/${engineType.value}`);

const detail = ref<DataNodeDetailRes | null>(null);
const loading = ref(false);
const selectedAddr = ref('');
const memberModalOpen = ref(false);

const removeTarget = ref<DataNodeMemberDetail | null>(null);
const removeKeepContainer = ref(false);
const removing = ref(false);

const switchRoleTarget = ref<DataNodeMemberDetail | null>(null);
const configModalOpen = ref(false);
const configTargetAddr = ref('');
const migrateModalOpen = ref(false);
const migrateInitialAppId = ref<number | undefined>(undefined);
const migrations = ref<DataNodeAppMigrationItem[]>([]);
const expandedMigId = ref<number>(0);
const migHistoryOpen = ref(false);
const provLogOpen = ref(false);
let migPollTimer: number | null = null;
let provPollTimer: number | null = null;
let lastRunningCount = 0;

// 仅在存在进行中/排队中的迁移任务时在主界面展示实时进度卡；已结束任务自动收起至「迁移记录」弹窗
const activeMigrations = computed(() =>
  migrations.value.filter((m) => m.status === 'running' || m.status === 'pending'),
);

const isProvisionRunning = computed(
  () => detail.value?.node.status === 'provisioning' || detail.value?.node.provision_task?.status === 'running',
);

function stopProvPolling() {
  if (provPollTimer !== null) {
    window.clearInterval(provPollTimer);
    provPollTimer = null;
  }
}

function ensureProvPolling() {
  if (provPollTimer !== null) return;
  provPollTimer = window.setInterval(() => {
    void loadDetail(true);
  }, 2500);
}

const selectedMember = computed<DataNodeMemberDetail | null>(() => {
  const list = detail.value?.members || [];
  if (list.length === 0) return null;
  if (selectedAddr.value) {
    const found = list.find((m) => m.addr === selectedAddr.value);
    if (found) return found;
  }
  return list[0] || null;
});

const canExpand = computed(() => {
  const n = detail.value?.node;
  if (!n) return false;
  return n.engine_type === 'pg' || n.mode === 'sentinel' || n.mode === 'cluster';
});

function canSwitchRole(m: DataNodeMemberDetail) {
  const n = detail.value?.node;
  if (!n || !isSuperAdmin.value) return false;
  return (
    n.engine_type === 'redis' &&
    n.mode === 'cluster' &&
    m.status === 'online' &&
    (m.role === 'master' || m.role === 'replica') &&
    (detail.value?.members.length || 0) >= 2
  );
}

function selectMember(addr: string) {
  selectedAddr.value = addr;
  void router.replace({ path: route.path, query: { member: addr } });
}

function openConfigModal(targetAddr = '') {
  configTargetAddr.value = targetAddr;
  configModalOpen.value = true;
}

function openMigrateModal(appId?: number) {
  migrateInitialAppId.value = appId;
  migrateModalOpen.value = true;
}

function migStageLabel(stage: string) {
  const map: Record<string, string> = {
    preflight: '环境预检',
    migrate_pg: '搬迁 PG Schema 与行数校验',
    migrate_redis: '搬迁 Redis KV',
    deploy_target: '刷新直连环境',
    cutover: '原子切流',
    cleanup: '清理源库副本',
    rolling_back: '自动回退中',
    done: '已结束',
  };
  return map[stage] || stage || '-';
}

function stopMigPolling() {
  if (migPollTimer !== null) {
    window.clearInterval(migPollTimer);
    migPollTimer = null;
  }
}

async function loadMigrations() {
  if (!nodeId.value || !isSuperAdmin.value) return;
  try {
    const res = await listDataNodeMigrationsApi(nodeId.value, 20);
    migrations.value = res.items || [];
    const curRunning = res.running_count || 0;
    if (curRunning > 0 && migPollTimer === null) {
      migPollTimer = window.setInterval(() => void loadMigrations(), 3000);
    } else if (curRunning === 0 && migPollTimer !== null) {
      stopMigPolling();
    }
    // 任意一批/单个任务刚完成时自动刷新节点详情，让绑定应用数实时归零并在全部完成时提示
    if (lastRunningCount > curRunning) {
      void loadDetail();
      if (curRunning === 0) {
        toast.success('数据集群平滑迁移任务已全部结束');
      }
    }
    lastRunningCount = curRunning;
  } catch {
    // 忽略迁移历史查询失败，不影响节点详情展示
  }
}

function handleMigrationStarted() {
  void loadDetail();
  void loadMigrations();
}

function openRemoveConfirm(m: DataNodeMemberDetail) {
  removeTarget.value = m;
  removeKeepContainer.value = false;
}

function formatBytes(bytes: number) {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let idx = 0;
  let val = bytes;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val >= 100 ? val.toFixed(0) : val.toFixed(1)} ${units[idx]}`;
}

function formatUptime(sec: number) {
  if (!sec || sec <= 0) return '-';
  const days = Math.floor(sec / 86400);
  const hours = Math.floor((sec % 86400) / 3600);
  const mins = Math.floor((sec % 3600) / 60);
  if (days > 0) return `${days}天 ${hours}小时`;
  if (hours > 0) return `${hours}小时 ${mins}分`;
  return `${mins}分钟`;
}

function cpuSourceLabel(src: string, hostName: string) {
  if (src === 'redis_process') return 'Redis 进程';
  if (src === 'host_agent') return hostName ? `宿主机 ${hostName}` : '同机算力节点';
  return '无宿主机代理';
}

function modeLabel(mode: string) {
  switch (mode) {
    case 'primary_replica':
      return '主从读写分离';
    case 'sentinel':
      return '哨兵高可用';
    case 'cluster':
      return '分片集群';
    default:
      return '单机模式';
  }
}

async function loadDetail(silent = false) {
  if (!nodeId.value) return;
  if (!silent) loading.value = true;
  try {
    const res = await getDataNodeDetailApi(nodeId.value);
    detail.value = res;
    const queryMember = String(route.query.member || '').trim();
    if (queryMember && res.members.some((m) => m.addr === queryMember)) {
      selectedAddr.value = queryMember;
    } else if (!selectedAddr.value || !res.members.some((m) => m.addr === selectedAddr.value)) {
      selectedAddr.value = res.members[0]?.addr || '';
    }
    if (res.node.status === 'provisioning' || res.node.provision_task?.status === 'running') {
      ensureProvPolling();
    } else {
      stopProvPolling();
    }
  } catch (err) {
    if (!silent) {
      toast.error(err instanceof Error ? err.message : '加载数据节点详情失败');
    }
  } finally {
    if (!silent) loading.value = false;
  }
}

async function confirmRemoveMember() {
  if (!removeTarget.value || !detail.value) return;
  removing.value = true;
  try {
    const res = await removeDataNodeMemberApi(detail.value.node.id, {
      addr: removeTarget.value.addr,
      role: removeTarget.value.role,
      keep_container: removeTarget.value.managed ? removeKeepContainer.value : undefined,
    });
    toast.success(res.message || '成员已移除');
    removeTarget.value = null;
    await loadDetail();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '移除成员失败');
  } finally {
    removing.value = false;
  }
}

watch([nodeId, () => route.query.member], ([id, qMember]) => {
  if (qMember && detail.value?.members.some((m) => m.addr === String(qMember))) {
    selectedAddr.value = String(qMember);
  }
  if (id && (!detail.value || detail.value.node.id !== id)) {
    stopMigPolling();
    void loadDetail();
    void loadMigrations();
  }
});

onMounted(() => {
  void loadDetail();
  void loadMigrations();
});

onBeforeUnmount(() => {
  stopMigPolling();
  stopProvPolling();
});
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <PageHeader
      :title="detail?.node.name || `数据节点 #${nodeId}`"
      :subtitle="
        detail
          ? `${engineType === 'pg' ? 'PostgreSQL' : 'Redis'} · ${modeLabel(detail.node.mode)} · 归属池 ${detail.node.pool_slug} · 共 ${detail.members.length} 个成员实例`
          : '正在采集各成员实时运行指标...'
      "
      :back-to="backPath"
    >
      <template #badges>
        <StatusBadge v-if="detail" :value="detail.node.status" />
        <span
          v-if="detail?.node.version"
          class="inline-flex items-center px-2 py-0.5 rounded text-xs font-mono-num font-medium"
          style="background: var(--bg-subtle); color: var(--text-primary); border: 1px solid var(--border-line)"
        >
          {{ detail.node.version }}
        </span>
        <span
          v-if="detail?.node.managed"
          class="inline-flex items-center gap-1 px-2 py-0.5 rounded text-xs font-medium"
          style="background: var(--accent-soft); color: var(--accent)"
        >
          <Cpu class="w-3.5 h-3.5" />
          算力托管
        </span>
        <span
          v-else-if="detail"
          class="inline-flex items-center px-2 py-0.5 rounded text-xs"
          style="background: var(--bg-subtle); color: var(--text-muted); border: 1px solid var(--border-line)"
        >
          手动/外部接入
        </span>
      </template>
      <template #actions>
        <button
          v-if="detail?.node.provision_task"
          type="button"
          class="deck-btn"
          @click="provLogOpen = true"
        >
          <Loader2 v-if="isProvisionRunning" class="w-3.5 h-3.5 animate-spin" style="color: var(--accent)" />
          <Terminal v-else class="w-3.5 h-3.5" />
          {{ isProvisionRunning ? `创建进度 ${detail.node.provision_task.progress}%` : '创建日志' }}
        </button>
        <button
          v-if="isSuperAdmin && migrations.length > 0 && activeMigrations.length === 0"
          type="button"
          class="deck-btn"
          @click="migHistoryOpen = true"
        >
          <ArrowRightLeft class="w-3.5 h-3.5" />
          迁移记录 ({{ migrations.length }})
        </button>
        <button type="button" class="deck-btn" :disabled="loading" @click="loadDetail(false)">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新指标
        </button>
        <button
          v-if="isSuperAdmin && detail && detail.bound_apps.length > 0"
          type="button"
          class="deck-btn"
          @click="openMigrateModal()"
        >
          <ArrowRightLeft class="w-3.5 h-3.5" />
          排空并迁移应用
        </button>
        <button
          v-if="isSuperAdmin && detail?.node.managed"
          type="button"
          class="deck-btn"
          @click="openConfigModal('')"
        >
          <SlidersHorizontal class="w-3.5 h-3.5" />
          修改参数 / 模式
        </button>
        <button
          v-if="isSuperAdmin && canExpand"
          type="button"
          class="deck-btn deck-btn-primary"
          @click="memberModalOpen = true"
        >
          <GitBranchPlus class="w-3.5 h-3.5" />
          {{ engineType === 'pg' ? '添加只读从库' : '添加集群成员' }}
        </button>
      </template>
    </PageHeader>

    <template v-if="detail">
      <!-- 后台异步创建 / 扩容实时进度条幅 -->
      <div
        v-if="isProvisionRunning && detail.node.provision_task"
        class="deck-panel p-4 border flex flex-col gap-2.5"
        style="border-color: var(--accent); background: var(--accent-soft)"
      >
        <div class="flex items-center justify-between gap-2 flex-wrap">
          <div class="flex items-center gap-2 text-xs font-semibold" style="color: var(--accent)">
            <Loader2 class="w-4 h-4 animate-spin shrink-0" />
            <span>
              {{ detail.node.provision_task.stage || '正在算力节点后台部署容器...' }}
              （{{ detail.node.provision_task.progress }}%）
            </span>
          </div>
          <button type="button" class="deck-btn deck-btn-sm" @click="provLogOpen = true">
            <Terminal class="w-3.5 h-3.5" />
            查看实时日志
          </button>
        </div>
        <div class="w-full h-1.5 rounded-full overflow-hidden" style="background: rgba(0, 0, 0, 0.08)">
          <div
            class="h-full rounded-full transition-all duration-500"
            :style="{
              width: `${Math.max(8, Math.min(100, detail.node.provision_task.progress))}%`,
              background: 'var(--accent)',
            }"
          />
        </div>
      </div>

      <!-- 集群成员拓扑与实时指标总表 -->
      <section class="deck-panel overflow-hidden">
        <div class="px-4 py-3 border-b flex items-center justify-between gap-2" style="border-color: var(--border-line)">
          <div class="flex items-center gap-2">
            <Database v-if="engineType === 'pg'" class="w-4 h-4" style="color: var(--accent)" />
            <Layers v-else class="w-4 h-4" style="color: var(--accent)" />
            <h2 class="text-sm font-semibold">集群成员实例列表（点击任意成员查看下方深度详情）</h2>
          </div>
          <span class="text-xs font-mono-num" style="color: var(--text-muted)">
            已绑定 {{ detail.bound_apps.length }} 个应用
          </span>
        </div>

        <EmptyState v-if="detail.members.length === 0" title="暂未解析到成员实例" description="请检查该节点连接串配置" />

        <div v-else class="deck-table-wrap">
          <table class="deck-table">
            <thead>
              <tr>
                <th>成员地址</th>
                <th>角色</th>
                <th>状态</th>
                <th>CPU</th>
                <th>{{ engineType === 'pg' ? '连接 / 库体积' : '内存 / QPS' }}</th>
                <th>同步 / 槽位</th>
                <th>延迟</th>
                <th v-if="isSuperAdmin">操作</th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="m in detail.members"
                :key="`${m.role}-${m.addr}`"
                class="cursor-pointer transition-colors"
                :style="selectedMember?.addr === m.addr ? { background: 'var(--accent-soft)' } : undefined"
                @click="selectMember(m.addr)"
              >
                <td class="font-mono-num text-xs font-medium">
                  <div class="flex items-center gap-1.5 flex-wrap">
                    <span
                      class="inline-block w-1.5 h-1.5 rounded-full shrink-0"
                      :style="{ background: m.status === 'online' ? 'var(--ok)' : 'var(--danger)' }"
                    />
                    <span>{{ m.addr }}</span>
                    <span
                      v-if="m.managed"
                      class="px-1.5 py-0.5 rounded text-[10px]"
                      style="background: var(--accent-soft); color: var(--accent)"
                      :title="m.container_name ? `容器：${m.container_name}` : '算力节点自动托管'"
                    >
                      {{ m.agent_node_name ? `算力·${m.agent_node_name}` : '托管' }}
                    </span>
                  </div>
                  <div v-if="m.version" class="text-[11px] mt-0.5" style="color: var(--text-muted)">
                    {{ m.version }}
                  </div>
                </td>
                <td class="text-xs">
                  <span
                    class="inline-flex items-center px-2 py-0.5 rounded text-[11px] font-medium"
                    style="background: var(--bg-subtle); color: var(--text-primary)"
                  >
                    {{ m.role_label }}
                  </span>
                </td>
                <td><StatusBadge :value="m.status" /></td>
                <td class="font-mono-num text-xs">
                  <template v-if="m.cpu_percent >= 0">
                    <div class="font-semibold">{{ m.cpu_percent.toFixed(1) }}%</div>
                    <div class="text-[10px]" style="color: var(--text-muted)">
                      {{ cpuSourceLabel(m.cpu_source, m.host_node_name) }}
                    </div>
                  </template>
                  <span v-else class="text-[11px]" style="color: var(--text-muted)">-</span>
                </td>
                <td class="font-mono-num text-xs">
                  <template v-if="engineType === 'pg'">
                    <div>连接 {{ m.connections }}{{ m.max_connections > 0 ? ` / ${m.max_connections}` : '' }}</div>
                    <div class="text-[11px]" style="color: var(--text-muted)">
                      体积 {{ formatBytes(m.db_size_bytes) }}
                    </div>
                  </template>
                  <template v-else>
                    <div>
                      内存 {{ formatBytes(m.memory_used_bytes)
                      }}{{ m.memory_percent >= 0 ? ` (${m.memory_percent.toFixed(0)}%)` : '' }}
                    </div>
                    <div class="text-[11px]" style="color: var(--text-muted)">
                      {{ m.ops_per_sec }} ops/s · {{ m.connections }} 连接
                    </div>
                  </template>
                </td>
                <td class="text-xs max-w-xs">
                  <div v-if="m.slots" class="font-mono-num text-[11px]" style="color: var(--accent)">
                    槽位：{{ m.slots }}
                  </div>
                  <div class="text-[11px] truncate" style="color: var(--text-secondary)">
                    {{ m.error || m.repl_state || '-' }}
                  </div>
                </td>
                <td class="font-mono-num text-xs" style="color: var(--text-muted)">
                  {{ m.latency_ms }}ms
                </td>
                <td v-if="isSuperAdmin" @click.stop>
                  <div class="inline-flex items-center gap-1.5 flex-wrap">
                    <button
                      v-if="m.managed"
                      type="button"
                      class="deck-btn deck-btn-sm !px-2"
                      title="修改此托管成员运行参数或端口"
                      @click="openConfigModal(m.addr)"
                    >
                      <SlidersHorizontal class="w-3.5 h-3.5" />
                      <span>改参数</span>
                    </button>
                    <button
                      v-if="canSwitchRole(m)"
                      type="button"
                      class="deck-btn deck-btn-sm !px-2"
                      :title="m.role === 'master' ? '将 0 槽主分片在线切为从副本（副分片）' : '将从副本提升为主分片'"
                      @click="switchRoleTarget = m"
                    >
                      <ArrowLeftRight class="w-3.5 h-3.5" />
                      <span>{{ m.role === 'master' ? '转副分片' : '升主分片' }}</span>
                    </button>
                    <button
                      v-if="m.removable"
                      type="button"
                      class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                      title="从集群单独移除此成员"
                      @click="openRemoveConfirm(m)"
                    >
                      <Trash2 class="w-3.5 h-3.5" />
                      <span>移除</span>
                    </button>
                    <span v-else-if="!m.managed && !canSwitchRole(m)" class="text-[11px]" style="color: var(--text-muted)">
                      不可单删
                    </span>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>

      <!-- 当前选中成员深度详情区 -->
      <section v-if="selectedMember" class="flex flex-col gap-4">
        <div class="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-3.5">
          <!-- CPU 卡 -->
          <div class="deck-panel p-4 flex flex-col gap-1.5">
            <div class="flex items-center justify-between text-xs" style="color: var(--text-muted)">
              <span>CPU 使用率</span>
              <Cpu class="w-4 h-4" />
            </div>
            <div class="text-xl font-semibold font-mono-num">
              {{ selectedMember.cpu_percent >= 0 ? `${selectedMember.cpu_percent.toFixed(1)}%` : '未采集' }}
            </div>
            <div class="text-[11px]" style="color: var(--text-muted)">
              来源：{{ cpuSourceLabel(selectedMember.cpu_source, selectedMember.host_node_name) }}
              <template v-if="selectedMember.host_node_name && selectedMember.cpu_source === 'redis_process' && selectedMember.host_cpu_percent >= 0">
                · 宿主机 {{ selectedMember.host_cpu_percent.toFixed(1) }}%
              </template>
            </div>
          </div>

          <!-- 内存 / 体积卡 -->
          <div class="deck-panel p-4 flex flex-col gap-1.5">
            <div class="flex items-center justify-between text-xs" style="color: var(--text-muted)">
              <span>{{ engineType === 'pg' ? '数据库磁盘占用' : 'Redis 内存使用' }}</span>
              <HardDrive class="w-4 h-4" />
            </div>
            <div class="text-xl font-semibold font-mono-num">
              {{
                engineType === 'pg'
                  ? formatBytes(selectedMember.db_size_bytes)
                  : formatBytes(selectedMember.memory_used_bytes)
              }}
            </div>
            <div class="text-[11px]" style="color: var(--text-muted)">
              <template v-if="engineType === 'pg'">
                缓存命中率：{{ selectedMember.hit_rate >= 0 ? `${selectedMember.hit_rate.toFixed(1)}%` : '-' }}
                <template v-if="selectedMember.host_mem_percent >= 0">
                  · 宿主机内存 {{ selectedMember.host_mem_percent.toFixed(0) }}%
                </template>
              </template>
              <template v-else>
                上限：{{ selectedMember.memory_limit_bytes > 0 ? formatBytes(selectedMember.memory_limit_bytes) : '不限' }}
                {{ selectedMember.memory_percent >= 0 ? `（${selectedMember.memory_percent.toFixed(1)}%）` : '' }}
              </template>
            </div>
          </div>

          <!-- 连接与吞吐卡 -->
          <div class="deck-panel p-4 flex flex-col gap-1.5">
            <div class="flex items-center justify-between text-xs" style="color: var(--text-muted)">
              <span>{{ engineType === 'pg' ? '客户端连接 / 活跃查询' : '实时吞吐 / Key 数' }}</span>
              <Activity class="w-4 h-4" />
            </div>
            <div class="text-xl font-semibold font-mono-num">
              <template v-if="engineType === 'pg'">
                {{ selectedMember.connections }}
                <span class="text-xs font-normal" style="color: var(--text-muted)">
                  / {{ selectedMember.max_connections || '-' }}
                </span>
              </template>
              <template v-else>
                {{ selectedMember.ops_per_sec }}
                <span class="text-xs font-normal" style="color: var(--text-muted)">ops/s</span>
              </template>
            </div>
            <div class="text-[11px]" style="color: var(--text-muted)">
              <template v-if="engineType === 'pg'">
                当前活跃 SQL：{{ selectedMember.active_queries }} 条
              </template>
              <template v-else>
                总 Key 数：{{ selectedMember.key_count }} · 命中率 {{ selectedMember.hit_rate >= 0 ? `${selectedMember.hit_rate.toFixed(1)}%` : '-' }}
              </template>
            </div>
          </div>

          <!-- 运行与同步卡 -->
          <div class="deck-panel p-4 flex flex-col gap-1.5">
            <div class="flex items-center justify-between text-xs" style="color: var(--text-muted)">
              <span>运行时长与角色</span>
              <Server class="w-4 h-4" />
            </div>
            <div class="text-base font-semibold truncate">
              {{ selectedMember.role_label }} · {{ formatUptime(selectedMember.uptime_sec) }}
            </div>
            <div class="text-[11px] truncate" style="color: var(--text-muted)" :title="selectedMember.repl_state || selectedMember.error">
              {{ selectedMember.error || selectedMember.repl_state || '运行正常' }}
            </div>
          </div>
        </div>

        <!-- PG 当前活跃会话表 -->
        <div v-if="engineType === 'pg'" class="deck-panel overflow-hidden">
          <div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border-line)">
            <h3 class="text-sm font-semibold">当前数据库会话活动（{{ selectedMember.addr }}）</h3>
            <span class="text-xs" style="color: var(--text-muted)">最多展示 15 条</span>
          </div>
          <EmptyState
            v-if="!selectedMember.top_queries || selectedMember.top_queries.length === 0"
            title="当前无其他客户端会话"
            description="当应用执行查询或连接池保持长连接时将在此实时展示"
          />
          <div v-else class="deck-table-wrap">
            <table class="deck-table">
              <thead>
                <tr>
                  <th>PID</th>
                  <th>用户</th>
                  <th>状态</th>
                  <th>耗时</th>
                  <th>SQL 摘要</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="q in selectedMember.top_queries" :key="q.pid">
                  <td class="font-mono-num text-xs">{{ q.pid }}</td>
                  <td class="font-mono-num text-xs">{{ q.username || '-' }}</td>
                  <td class="text-xs">{{ q.state || '-' }}</td>
                  <td class="font-mono-num text-xs">{{ q.duration_ms }}ms</td>
                  <td class="font-mono-num text-xs max-w-xl truncate" :title="q.query">{{ q.query || '-' }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>

        <!-- Redis 扩展运行参数 -->
        <div
          v-else-if="selectedMember.extra_stats && Object.keys(selectedMember.extra_stats).length > 0"
          class="deck-panel p-4 flex flex-col gap-2.5"
        >
          <h3 class="text-sm font-semibold">节点运行参数快照（{{ selectedMember.addr }}）</h3>
          <div class="grid grid-cols-1 min-[400px]:grid-cols-2 sm:grid-cols-3 lg:grid-cols-5 gap-2.5">
            <div
              v-for="(val, key) in selectedMember.extra_stats"
              :key="key"
              class="rounded-md border px-3 py-2 text-xs"
              style="border-color: var(--border-line); background: var(--bg-subtle)"
            >
              <div class="text-[11px]" style="color: var(--text-muted)">{{ key }}</div>
              <div class="font-mono-num font-medium mt-0.5 truncate">{{ val }}</div>
            </div>
          </div>
        </div>
      </section>

      <!-- 进行中的应用平滑迁移进度（全部结束后自动收起，历史记录可在右上角「迁移记录」查看） -->
      <section v-if="isSuperAdmin && activeMigrations.length > 0" class="deck-panel overflow-hidden">
        <div class="px-4 py-3 border-b flex items-center justify-between gap-2" style="border-color: var(--border-line)">
          <div class="flex items-center gap-2">
            <ArrowRightLeft class="w-4 h-4" style="color: var(--accent)" />
            <h2 class="text-sm font-semibold">数据集群平滑迁移任务进度</h2>
          </div>
          <button type="button" class="deck-btn deck-btn-sm" @click="loadMigrations">
            <RefreshCw class="w-3 h-3" />
            刷新进度
          </button>
        </div>
        <div class="divide-y" style="border-color: var(--border-line)">
          <div v-for="m in activeMigrations" :key="m.id" class="px-4 py-3 flex flex-col gap-2 text-xs">
            <div class="flex items-center justify-between gap-3 flex-wrap">
              <div class="flex items-center gap-2 flex-wrap font-mono-num">
                <StatusBadge :value="m.status" />
                <span class="font-semibold">{{ m.app_slug || `app#${m.app_id}` }}</span>
                <span style="color: var(--text-muted)">({{ m.workspace_slug || '-' }})</span>
                <span style="color: var(--text-secondary)">
                  {{
                    m.migrate_pg
                      ? `PG #${m.source_pg_node_id} → #${m.target_pg_node_id}`
                      : `Redis #${m.source_redis_node_id} → #${m.target_redis_node_id}`
                  }}
                </span>
                <span class="px-1.5 py-0.5 rounded text-[11px]" style="background: var(--bg-subtle); color: var(--text-secondary)">
                  {{ migStageLabel(m.stage) }} · {{ m.progress }}%
                </span>
              </div>
              <button
                type="button"
                class="underline cursor-pointer"
                style="color: var(--accent)"
                @click="expandedMigId = expandedMigId === m.id ? 0 : m.id"
              >
                {{ expandedMigId === m.id ? '收起日志' : '查看日志' }}
              </button>
            </div>
            <div class="w-full h-1.5 rounded-full overflow-hidden" style="background: var(--bg-subtle)">
              <div
                class="h-full transition-all"
                :style="{
                  width: `${Math.min(Math.max(m.progress, 0), 100)}%`,
                  background: m.status === 'succeeded' ? 'var(--ok)' : m.status === 'running' ? 'var(--accent)' : 'var(--danger)',
                }"
              />
            </div>
            <div v-if="m.error_message" class="text-[11px]" style="color: var(--danger)">
              {{ m.error_message }}
            </div>
            <pre
              v-if="expandedMigId === m.id && m.logs_text"
              class="m-0 p-2.5 rounded text-[11px] font-mono-num overflow-x-auto max-h-48"
              style="background: var(--bg-subtle); color: var(--text-secondary)"
            >{{ m.logs_text }}</pre>
          </div>
        </div>
      </section>

      <!-- 绑定在此集群的应用列表 -->
      <section class="deck-panel overflow-hidden">
        <div class="px-4 py-3 border-b flex items-center justify-between gap-2 flex-wrap" style="border-color: var(--border-line)">
          <h2 class="text-sm font-semibold">绑定到此数据集群的应用</h2>
          <div class="flex items-center gap-2.5">
            <span class="text-xs" style="color: var(--text-muted)">共 {{ detail.bound_apps.length }} 个应用</span>
            <button
              v-if="isSuperAdmin && detail.bound_apps.length > 0"
              type="button"
              class="deck-btn deck-btn-sm deck-btn-primary"
              @click="openMigrateModal()"
            >
              <ArrowRightLeft class="w-3 h-3" />
              一键全部平滑迁移
            </button>
          </div>
        </div>
        <EmptyState
          v-if="detail.bound_apps.length === 0"
          title="暂未绑定任何应用"
          description="新建应用选择本数据池（或本池设为默认池）后，将自动落到此数据集群；若为旧版本排空集群，现在可安全停机删除"
        />
        <div v-else class="deck-table-wrap">
          <table class="deck-table">
            <thead>
              <tr>
                <th>应用标识</th>
                <th>所属空间</th>
                <th v-if="engineType === 'pg'">独立 PG Schema</th>
                <th v-if="engineType === 'pg'">Schema 空间占用</th>
                <th v-if="isSuperAdmin">操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="app in detail.bound_apps" :key="app.app_id">
                <td class="font-mono-num text-xs font-medium">
                  <RouterLink
                    v-if="app.app_id"
                    :to="appDetailPath(app.app_id)"
                    class="hover:underline"
                    style="color: var(--accent)"
                  >
                    {{ app.app_slug }}
                  </RouterLink>
                  <span v-else>{{ app.app_slug }}</span>
                </td>
                <td class="font-mono-num text-xs">{{ app.workspace_slug || '-' }}</td>
                <td v-if="engineType === 'pg'" class="font-mono-num text-xs">{{ app.pg_schema_name || '-' }}</td>
                <td v-if="engineType === 'pg'" class="font-mono-num text-xs">
                  {{ formatBytes(app.schema_size_bytes) }}
                </td>
                <td v-if="isSuperAdmin">
                  <button type="button" class="deck-btn deck-btn-sm" @click="openMigrateModal(app.app_id)">
                    <ArrowRightLeft class="w-3 h-3" />
                    平滑迁移
                  </button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>
    </template>

    <DataNodeMemberModal
      v-if="detail"
      :open="memberModalOpen"
      :engine-type="engineType"
      :candidates="[detail.node]"
      :initial-node-id="detail.node.id"
      @close="memberModalOpen = false"
      @joined="loadDetail"
    />

    <DataNodeMigrateModal
      v-if="detail"
      :open="migrateModalOpen"
      :source-node="detail.node"
      :bound-apps="detail.bound_apps"
      :initial-app-id="migrateInitialAppId"
      @close="migrateModalOpen = false"
      @started="handleMigrationStarted"
    />

    <ManagedNodeConfigModal
      v-if="detail"
      :open="configModalOpen"
      :node="detail.node"
      :initial-target-addr="configTargetAddr"
      @close="configModalOpen = false"
      @updated="loadDetail"
    />

    <SwitchRoleModal
      v-if="detail"
      :open="!!switchRoleTarget"
      :node-id="detail.node.id"
      :node-name="detail.node.name"
      :member="switchRoleTarget"
      :all-members="detail.members"
      @close="switchRoleTarget = null"
      @switched="loadDetail(false)"
    />

    <DataNodeProvisionLogModal
      :open="provLogOpen"
      :node="detail?.node || null"
      @close="provLogOpen = false"
      @refresh="loadDetail(false)"
    />

    <!-- 历史平滑迁移记录按需查看弹窗 -->
    <BaseModal
      :open="migHistoryOpen"
      title="数据集群历史迁移记录"
      subtitle="展示近期已完成或已回退的应用平滑迁移审计与执行日志"
      width="lg"
      @close="migHistoryOpen = false"
    >
      <div class="divide-y max-h-[60vh] overflow-y-auto" style="border-color: var(--border-line)">
        <div v-for="m in migrations" :key="m.id" class="py-3 flex flex-col gap-2 text-xs">
          <div class="flex items-center justify-between gap-3 flex-wrap">
            <div class="flex items-center gap-2 flex-wrap font-mono-num">
              <StatusBadge :value="m.status" />
              <span class="font-semibold">{{ m.app_slug || `app#${m.app_id}` }}</span>
              <span style="color: var(--text-muted)">({{ m.workspace_slug || '-' }})</span>
              <span style="color: var(--text-secondary)">
                {{
                  m.migrate_pg
                    ? `PG #${m.source_pg_node_id} → #${m.target_pg_node_id}`
                    : `Redis #${m.source_redis_node_id} → #${m.target_redis_node_id}`
                }}
              </span>
              <span class="px-1.5 py-0.5 rounded text-[11px]" style="background: var(--bg-subtle); color: var(--text-secondary)">
                {{ migStageLabel(m.stage) }} · {{ m.progress }}%
              </span>
            </div>
            <button
              type="button"
              class="underline cursor-pointer"
              style="color: var(--accent)"
              @click="expandedMigId = expandedMigId === m.id ? 0 : m.id"
            >
              {{ expandedMigId === m.id ? '收起日志' : '查看日志' }}
            </button>
          </div>
          <div v-if="m.error_message" class="text-[11px]" style="color: var(--danger)">
            {{ m.error_message }}
          </div>
          <pre
            v-if="expandedMigId === m.id && m.logs_text"
            class="m-0 p-2.5 rounded text-[11px] font-mono-num overflow-x-auto max-h-48"
            style="background: var(--bg-subtle); color: var(--text-secondary)"
          >{{ m.logs_text }}</pre>
        </div>
      </div>
      <template #footer>
        <button type="button" class="deck-btn" @click="migHistoryOpen = false">关闭</button>
      </template>
    </BaseModal>

    <ConfirmModal
      :open="!!removeTarget"
      title="确认移除集群成员"
      :message="
        removeTarget?.managed
          ? `确定从 ${detail?.node.name || ''} 移除算力托管成员 ${removeTarget.addr}（${removeTarget.role_label}）吗？将自动彻底删除该成员的宿主机容器与数据卷，不留残留。`
          : `确定从 ${detail?.node.name || ''} 中移除成员 ${removeTarget?.addr || ''}（${removeTarget?.role_label || ''}）吗？`
      "
      confirm-text="确认移除成员"
      :loading="removing"
      @close="removeTarget = null"
      @confirm="confirmRemoveMember"
    >
      <div
        v-if="removeTarget?.managed"
        class="mt-3 flex flex-col gap-2 text-xs rounded-md border px-3 py-2.5"
        style="border-color: var(--border-line); background: var(--bg-subtle)"
      >
        <label class="flex items-center gap-2 cursor-pointer" style="color: var(--text-muted)">
          <input v-model="removeKeepContainer" type="checkbox" />
          <span>跳过宿主机清理，仅删除集群记录（宿主机已永久离线时勾选）</span>
        </label>
      </div>
    </ConfirmModal>
  </div>
</template>
