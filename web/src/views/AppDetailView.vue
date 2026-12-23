<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { ArrowRightLeft, Loader2, RefreshCw, Trash2 } from 'lucide-vue-next';
import type { AppDetailRes, AppMigrationItem, NodePoolItem } from '@/types/api';
import { deleteAppApi, getAppDetailApi, listAppMigrationsApi } from '@/api/apps';
import { listNodesApi } from '@/api/nodes';
import { fetchDashboardApi } from '@/api/dashboard';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';
import PageHeader from '@/components/ui/PageHeader.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import ConfirmModal from '@/components/ui/ConfirmModal.vue';
import AppOverviewTab from '@/components/app/AppOverviewTab.vue';
import AppReleasesTab from '@/components/app/AppReleasesTab.vue';
import AppEnvTab from '@/components/app/AppEnvTab.vue';
import AppDomainsTab from '@/components/app/AppDomainsTab.vue';
import AppCronsTab from '@/components/app/AppCronsTab.vue';
import AppLogsTab from '@/components/app/AppLogsTab.vue';
import AppKVTab from '@/components/app/AppKVTab.vue';
import AppSQLTab from '@/components/app/AppSQLTab.vue';
import AppFilesTab from '@/components/app/AppFilesTab.vue';
import AppStaticTab from '@/components/app/AppStaticTab.vue';
import AppMigrateModal from '@/components/app/AppMigrateModal.vue';

const route = useRoute();
const router = useRouter();
const { currentWorkspace, workspaces, setCurrentWorkspace } = useSession();
const toast = useToast();

// 优先从 URL 路径读取所属工作空间（用户名），确保不同用户同名应用互不串扰
const appWorkspace = computed(() => String(route.params.workspace || currentWorkspace.value || ''));
const appSlug = computed(() => String(route.params.slug || ''));
const activeTab = ref<'overview' | 'releases' | 'static' | 'files' | 'env' | 'domains' | 'crons' | 'logs' | 'kv' | 'sql'>((route.query.tab as any) || 'overview');
const detail = ref<AppDetailRes | null>(null);
const pools = ref<NodePoolItem[]>([]);
const otlpExternalUrlTpl = ref('');
const loading = ref(false);

const deleteOpen = ref(false);
const deleting = ref(false);

const migrateOpen = ref(false);
const activeMigration = ref<AppMigrationItem | null>(null);
const recentMigrations = ref<AppMigrationItem[]>([]);
let migPollTimer: ReturnType<typeof setInterval> | null = null;
let lastTrackedMigId = 0;

const isMigrating = computed(
  () => detail.value?.app.status === 'migrating' || activeMigration.value?.status === 'running',
);

const tabs = [
  { key: 'overview', label: '总览与配置' },
  { key: 'releases', label: '发版与版本' },
  { key: 'static', label: '静态托管' },
  { key: 'files', label: '云存储' },
  { key: 'env', label: '环境变量' },
  { key: 'domains', label: '自定义域名' },
  { key: 'crons', label: '定时任务' },
  { key: 'logs', label: '日志与指标' },
  { key: 'kv', label: '数据 · KV' },
  { key: 'sql', label: '数据 · SQL' },
] as const;

function stopMigrationPolling() {
  if (migPollTimer) {
    clearInterval(migPollTimer);
    migPollTimer = null;
  }
}

function startMigrationPolling() {
  if (migPollTimer) return;
  migPollTimer = setInterval(() => {
    void pollMigrationStatus();
  }, 2000);
}

async function pollMigrationStatus() {
  if (!appWorkspace.value || !appSlug.value) return;
  try {
    const res = await listAppMigrationsApi(appWorkspace.value, appSlug.value);
    activeMigration.value = res.active;
    recentMigrations.value = res.items || [];

    if (res.active) {
      lastTrackedMigId = res.active.id;
      startMigrationPolling();
      return;
    }

    stopMigrationPolling();
    // 刚结束的迁移任务触发一次详情刷新与结果提示
    if (lastTrackedMigId > 0) {
      const finished = recentMigrations.value.find((m) => m.id === lastTrackedMigId);
      lastTrackedMigId = 0;
      if (finished) {
        if (finished.status === 'succeeded') {
          toast.success(`应用已成功迁移至节点池 ${finished.target_pool_slug}`);
        } else if (finished.status === 'rolled_back') {
          toast.error(`迁移失败已自动回退：${finished.error_message || '源数据保持完好'}`);
        }
      }
      await loadDetail(true);
    }
  } catch {
    // 静默容错，等待下个轮询周期重试
  }
}

async function loadDetail(skipMigFetch = false) {
  if (!appWorkspace.value || !appSlug.value) return;
  loading.value = true;
  try {
    const [det, nodeRes, dash, migRes] = await Promise.all([
      getAppDetailApi(appWorkspace.value, appSlug.value),
      listNodesApi(appWorkspace.value),
      fetchDashboardApi(appWorkspace.value, 15).catch(() => null),
      skipMigFetch
        ? Promise.resolve(null)
        : listAppMigrationsApi(appWorkspace.value, appSlug.value).catch(() => null),
    ]);
    detail.value = det;
    pools.value = nodeRes.pools || [];
    otlpExternalUrlTpl.value = dash?.otlp_external_url_tpl || '';
    if (migRes) {
      activeMigration.value = migRes.active;
      recentMigrations.value = migRes.items || [];
      if (migRes.active) {
        lastTrackedMigId = migRes.active.id;
        startMigrationPolling();
      } else if (det.app.status === 'migrating') {
        startMigrationPolling();
      } else {
        stopMigrationPolling();
      }
    }
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载应用详情失败');
  } finally {
    loading.value = false;
  }
}

function handleMigrationStarted(mig: AppMigrationItem) {
  activeMigration.value = mig;
  lastTrackedMigId = mig.id;
  if (detail.value) {
    detail.value = {
      ...detail.value,
      app: { ...detail.value.app, status: 'migrating' },
    };
  }
  startMigrationPolling();
}

async function handleDelete() {
  if (!appWorkspace.value || !appSlug.value || isMigrating.value) return;
  deleting.value = true;
  try {
    await deleteAppApi(appWorkspace.value, appSlug.value);
    toast.success(`应用 ${appSlug.value} 已销毁`);
    deleteOpen.value = false;
    void router.push('/apps');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '删除应用失败');
  } finally {
    deleting.value = false;
  }
}

watch(
  [appWorkspace, appSlug],
  ([ws]) => {
    // 若 URL 指定的空间在当前用户可见空间列表中，同步顶部空间选择器保持一致
    if (ws && ws !== currentWorkspace.value && workspaces.value.some((w) => w.slug === ws)) {
      setCurrentWorkspace(ws);
    }
    stopMigrationPolling();
    lastTrackedMigId = 0;
    activeMigration.value = null;
    recentMigrations.value = [];
    void loadDetail();
  },
);
onMounted(() => {
  if (appWorkspace.value && appWorkspace.value !== currentWorkspace.value && workspaces.value.some((w) => w.slug === appWorkspace.value)) {
    setCurrentWorkspace(appWorkspace.value);
  }
  void loadDetail();
});
onUnmounted(() => stopMigrationPolling());
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <PageHeader
      :title="detail?.app.slug || appSlug"
      :subtitle="detail ? `空间 ${appWorkspace} · ${detail.app.url} · 节点池 ${detail.app.pool_slug}` : `空间 ${appWorkspace || '-'} · 加载应用工作区...`"
      back-to="/apps"
    >
      <template #badges>
        <StatusBadge v-if="detail" :value="detail.app.status" />
        <StatusBadge v-if="detail" :value="detail.app.driver_type" />
      </template>
      <template #actions>
        <button type="button" class="deck-btn" :disabled="loading" @click="loadDetail()">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
        <button
          type="button"
          class="deck-btn"
          :disabled="!detail"
          @click="migrateOpen = true"
        >
          <Loader2 v-if="isMigrating" class="w-3.5 h-3.5 animate-spin" style="color: var(--warn)" />
          <ArrowRightLeft v-else class="w-3.5 h-3.5" />
          {{ isMigrating ? `迁移中 ${activeMigration?.progress ?? 0}%` : '迁移节点池' }}
        </button>
        <button
          type="button"
          class="deck-btn deck-btn-danger"
          :disabled="isMigrating"
          :title="isMigrating ? '应用正在迁移中，禁止删除' : ''"
          @click="deleteOpen = true"
        >
          <Trash2 class="w-3.5 h-3.5" />
          删除应用
        </button>
      </template>
    </PageHeader>

    <!-- 跨节点池迁移进行中的全局顶部锁定与进度条幅 -->
    <div
      v-if="isMigrating"
      class="deck-panel p-4 border flex flex-col gap-2.5"
      style="border-color: var(--warn); background: var(--warn-soft)"
    >
      <div class="flex items-center justify-between gap-3 flex-wrap">
        <div class="flex items-center gap-2 text-xs font-semibold" style="color: var(--warn)">
          <Loader2 class="w-4 h-4 animate-spin" />
          <span>
            正在自动跨节点池迁移
            <template v-if="activeMigration">
              （{{ activeMigration.source_pool_slug }} → {{ activeMigration.target_pool_slug }} · {{ activeMigration.progress }}%）
            </template>
            — 迁移期间已锁定所有变更操作，出错将自动重试或回退，不丢失用户数据
          </span>
        </div>
        <button type="button" class="deck-btn text-xs py-1 px-2.5" @click="migrateOpen = true">
          查看实时进度与日志
        </button>
      </div>
      <div class="w-full h-1.5 rounded-full overflow-hidden" style="background: rgba(0, 0, 0, 0.08)">
        <div
          class="h-full rounded-full transition-all duration-500"
          :style="{
            width: `${Math.max(5, Math.min(100, activeMigration?.progress ?? 10))}%`,
            background: 'var(--warn)',
          }"
        />
      </div>
    </div>

    <!-- 整页顶部标签导航 -->
    <div
      class="w-full flex items-center gap-1 border-b overflow-x-auto"
      style="border-color: var(--border-line)"
    >
      <button
        v-for="tab in tabs"
        :key="tab.key"
        type="button"
        class="px-4 py-2.5 text-xs font-medium border-b-2 transition-colors cursor-pointer whitespace-nowrap"
        :style="
          activeTab === tab.key
            ? { borderColor: 'var(--accent)', color: 'var(--accent)' }
            : { borderColor: 'transparent', color: 'var(--text-muted)' }
        "
        @click="activeTab = tab.key"
      >
        {{ tab.label }}
      </button>
    </div>

    <template v-if="detail">
      <AppOverviewTab
        v-if="activeTab === 'overview'"
        :workspace="appWorkspace"
        :app="detail.app"
        :pools="pools"
        @updated="loadDetail()"
      />
      <AppReleasesTab
        v-else-if="activeTab === 'releases'"
        :workspace="appWorkspace"
        :app="detail.app"
        :releases="detail.releases"
        @updated="loadDetail()"
      />
      <AppStaticTab
        v-else-if="activeTab === 'static'"
        :workspace="appWorkspace"
        :app="detail.app"
        @updated="loadDetail()"
      />
      <AppFilesTab
        v-else-if="activeTab === 'files'"
        :workspace="appWorkspace"
        :app-slug="detail.app.slug"
      />
      <AppEnvTab
        v-else-if="activeTab === 'env'"
        :workspace="appWorkspace"
        :app-slug="detail.app.slug"
        :env-keys="detail.env_keys"
        @updated="loadDetail()"
      />
      <AppDomainsTab
        v-else-if="activeTab === 'domains'"
        :workspace="appWorkspace"
        :app="detail.app"
      />
      <AppCronsTab
        v-else-if="activeTab === 'crons'"
        :workspace="appWorkspace"
        :app="detail.app"
      />
      <AppLogsTab
        v-else-if="activeTab === 'logs'"
        :workspace="appWorkspace"
        :app-slug="detail.app.slug"
        :otlp-external-url-tpl="otlpExternalUrlTpl"
      />
      <AppKVTab
        v-else-if="activeTab === 'kv'"
        :workspace="appWorkspace"
        :app-slug="detail.app.slug"
      />
      <AppSQLTab
        v-else-if="activeTab === 'sql'"
        :workspace="appWorkspace"
        :app="detail.app"
        @updated="loadDetail()"
      />
    </template>

    <AppMigrateModal
      v-if="detail"
      :open="migrateOpen"
      :workspace="appWorkspace"
      :app="detail.app"
      :pools="pools"
      :active-migration="activeMigration"
      :recent-migrations="recentMigrations"
      @close="migrateOpen = false"
      @started="handleMigrationStarted"
    />

    <ConfirmModal
      :open="deleteOpen"
      title="确认销毁应用"
      :message="`确认要永久删除应用 ${appSlug} 吗？`"
      confirm-text="确认删除"
      :loading="deleting"
      @close="deleteOpen = false"
      @confirm="handleDelete"
    >
      <p class="mt-2.5 text-xs leading-relaxed" style="color: var(--text-muted)">
        销毁后将自动彻底清理该应用的容器、代码包、KV、独立 PostgreSQL 数据库、云存储、静态托管、环境变量、自定义域名、定时任务与残留锁/缓存，操作不可恢复。
      </p>
    </ConfirmModal>
  </div>
</template>
