<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { RefreshCw, Trash2 } from 'lucide-vue-next';
import type { AppDetailRes, NodePoolItem } from '@/types/api';
import { deleteAppApi, getAppDetailApi } from '@/api/apps';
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

const route = useRoute();
const router = useRouter();
const { currentWorkspace } = useSession();
const toast = useToast();

const appSlug = computed(() => String(route.params.slug || ''));
const activeTab = ref<'overview' | 'releases' | 'static' | 'files' | 'env' | 'domains' | 'crons' | 'logs' | 'kv' | 'sql'>('overview');
const detail = ref<AppDetailRes | null>(null);
const pools = ref<NodePoolItem[]>([]);
const otlpExternalUrlTpl = ref('');
const loading = ref(false);

const deleteOpen = ref(false);
const keepData = ref(false);
const deleting = ref(false);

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

async function loadDetail() {
  if (!currentWorkspace.value || !appSlug.value) return;
  loading.value = true;
  try {
    const [det, nodeRes, dash] = await Promise.all([
      getAppDetailApi(currentWorkspace.value, appSlug.value),
      listNodesApi(currentWorkspace.value),
      fetchDashboardApi(currentWorkspace.value, 15).catch(() => null),
    ]);
    detail.value = det;
    pools.value = nodeRes.pools || [];
    otlpExternalUrlTpl.value = dash?.otlp_external_url_tpl || '';
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载应用详情失败');
  } finally {
    loading.value = false;
  }
}

async function handleDelete() {
  if (!currentWorkspace.value || !appSlug.value) return;
  deleting.value = true;
  try {
    await deleteAppApi(currentWorkspace.value, appSlug.value, keepData.value);
    toast.success(`应用 ${appSlug.value} 已销毁`);
    deleteOpen.value = false;
    void router.push('/apps');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '删除应用失败');
  } finally {
    deleting.value = false;
  }
}

watch([currentWorkspace, appSlug], () => void loadDetail());
onMounted(() => void loadDetail());
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <PageHeader
      :title="detail?.app.slug || appSlug"
      :subtitle="detail ? `${detail.app.url} · 节点池 ${detail.app.pool_slug}` : '加载应用工作区...'"
      back-to="/apps"
    >
      <template #badges>
        <StatusBadge v-if="detail" :value="detail.app.status" />
        <StatusBadge v-if="detail" :value="detail.app.driver_type" />
      </template>
      <template #actions>
        <button type="button" class="deck-btn" :disabled="loading" @click="loadDetail">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
        <button type="button" class="deck-btn deck-btn-danger" @click="deleteOpen = true; keepData = false">
          <Trash2 class="w-3.5 h-3.5" />
          删除应用
        </button>
      </template>
    </PageHeader>

    <!-- 整页顶部 6 标签导航 -->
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
        :workspace="currentWorkspace"
        :app="detail.app"
        :pools="pools"
        @updated="loadDetail"
      />
      <AppReleasesTab
        v-else-if="activeTab === 'releases'"
        :workspace="currentWorkspace"
        :app="detail.app"
        :releases="detail.releases"
        @updated="loadDetail"
      />
      <AppStaticTab
        v-else-if="activeTab === 'static'"
        :workspace="currentWorkspace"
        :app="detail.app"
        @updated="loadDetail"
      />
      <AppFilesTab
        v-else-if="activeTab === 'files'"
        :workspace="currentWorkspace"
        :app-slug="detail.app.slug"
      />
      <AppEnvTab
        v-else-if="activeTab === 'env'"
        :workspace="currentWorkspace"
        :app-slug="detail.app.slug"
        :env-keys="detail.env_keys"
        @updated="loadDetail"
      />
      <AppDomainsTab
        v-else-if="activeTab === 'domains'"
        :workspace="currentWorkspace"
        :app="detail.app"
      />
      <AppCronsTab
        v-else-if="activeTab === 'crons'"
        :workspace="currentWorkspace"
        :app="detail.app"
      />
      <AppLogsTab
        v-else-if="activeTab === 'logs'"
        :workspace="currentWorkspace"
        :app-slug="detail.app.slug"
        :otlp-external-url-tpl="otlpExternalUrlTpl"
      />
      <AppKVTab
        v-else-if="activeTab === 'kv'"
        :workspace="currentWorkspace"
        :app-slug="detail.app.slug"
      />
      <AppSQLTab
        v-else-if="activeTab === 'sql'"
        :workspace="currentWorkspace"
        :app="detail.app"
        @updated="loadDetail"
      />
    </template>

    <ConfirmModal
      :open="deleteOpen"
      title="确认销毁应用"
      :message="`确认要永久删除应用 ${appSlug} 吗？`"
      confirm-text="确认删除"
      :loading="deleting"
      @close="deleteOpen = false"
      @confirm="handleDelete"
    >
      <label class="mt-3 flex items-center gap-2 text-xs cursor-pointer">
        <input v-model="keepData" type="checkbox" />
        <span>保留 KV 与 PostgreSQL Schema 数据</span>
      </label>
    </ConfirmModal>
  </div>
</template>
