<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue';
import { useRouter } from 'vue-router';
import { appDetailPath } from '@/router';
import { Crown, Plus, RefreshCw, Search, Trash2 } from 'lucide-vue-next';
import type { AppItem, NodePoolItem } from '@/types/api';
import { deleteAppApi, listAppsApi } from '@/api/apps';
import { listNodesApi } from '@/api/nodes';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';
import PageHeader from '@/components/ui/PageHeader.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import CopyBlock from '@/components/ui/CopyBlock.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import ConfirmModal from '@/components/ui/ConfirmModal.vue';
import AppCreateModal from '@/components/app/AppCreateModal.vue';
import AppPlanModal from '@/components/app/AppPlanModal.vue';

const router = useRouter();
const { currentWorkspace } = useSession();
const toast = useToast();

const apps = ref<AppItem[]>([]);
const pools = ref<NodePoolItem[]>([]);
const loading = ref(false);
const keyword = ref('');
const statusFilter = ref('');
const poolFilter = ref('');

// 创建应用弹窗（须先选择应用套餐）
const createOpen = ref(false);

// 应用套餐升降级与超额开关弹窗
const planTarget = ref<AppItem | null>(null);

// 删除确认弹框
const deleteTarget = ref<AppItem | null>(null);
const deleting = ref(false);

const filteredApps = computed(() => {
  const kw = keyword.value.trim().toLowerCase();
  return apps.value.filter((a) => {
    if (kw && !a.slug.toLowerCase().includes(kw) && !a.url.toLowerCase().includes(kw)) return false;
    if (statusFilter.value && a.status !== statusFilter.value) return false;
    if (poolFilter.value && a.pool_slug !== poolFilter.value) return false;
    return true;
  });
});

async function loadData() {
  if (!currentWorkspace.value) return;
  loading.value = true;
  try {
    const [appRes, nodeRes] = await Promise.all([
      listAppsApi(currentWorkspace.value),
      listNodesApi(currentWorkspace.value),
    ]);
    apps.value = appRes.items || [];
    pools.value = nodeRes.pools || [];
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载应用列表失败');
  } finally {
    loading.value = false;
  }
}

async function handleAppCreated(app: AppItem, hasToken: boolean) {
  await loadData();
  if (!hasToken) {
    createOpen.value = false;
    void router.push(appDetailPath(app.workspace_slug || currentWorkspace.value, app.slug));
  }
}

async function confirmDelete() {
  if (!deleteTarget.value || !currentWorkspace.value) return;
  deleting.value = true;
  try {
    await deleteAppApi(currentWorkspace.value, deleteTarget.value.slug);
    toast.success(`已删除应用 ${deleteTarget.value.slug}`);
    deleteTarget.value = null;
    await loadData();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '删除应用失败');
  } finally {
    deleting.value = false;
  }
}

watch(currentWorkspace, () => {
  void loadData();
});

onMounted(() => {
  void loadData();
});
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <PageHeader
      title="应用管理"
      :subtitle="`空间 ${currentWorkspace} · 共 ${apps.length} 个云函数与容器应用`"
    >
      <template #actions>
        <button type="button" class="deck-btn" :disabled="loading" @click="loadData">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
        <button type="button" class="deck-btn deck-btn-primary" @click="createOpen = true">
          <Plus class="w-3.5 h-3.5" />
          创建应用
        </button>
      </template>
    </PageHeader>

    <!-- 筛选栏 -->
    <div class="deck-panel p-3 flex flex-wrap items-center gap-3">
      <div class="relative flex-1 min-w-[220px]">
        <Search class="w-3.5 h-3.5 absolute left-3 top-1/2 -translate-y-1/2" style="color: var(--text-muted)" />
        <input v-model="keyword" class="deck-input !pl-8" placeholder="搜索应用名称或泛域名..." />
      </div>
      <select v-model="poolFilter" class="deck-select !w-44">
        <option value="">全部节点池</option>
        <option v-for="p in pools" :key="p.id" :value="p.slug">{{ p.name }} ({{ p.slug }})</option>
      </select>
      <select v-model="statusFilter" class="deck-select !w-36">
        <option value="">全部状态</option>
        <option value="running">运行中</option>
        <option value="sleeping">休眠中</option>
        <option value="created">已创建</option>
        <option value="error">异常</option>
      </select>
    </div>

    <!-- 全屏宽应用列表 -->
    <div class="deck-panel overflow-hidden">
      <EmptyState
        v-if="!loading && filteredApps.length === 0"
        title="暂无符合条件的应用"
        description="点击右上角「创建应用」选择套餐并上线一个新云函数或容器服务"
      >
        <button type="button" class="deck-btn deck-btn-primary" @click="createOpen = true">
          <Plus class="w-3.5 h-3.5" />
          立即创建应用
        </button>
      </EmptyState>

      <div v-else class="deck-table-wrap">
        <table class="deck-table">
          <thead>
            <tr>
              <th>应用名称</th>
              <th>当前套餐</th>
              <th>访问地址</th>
              <th>运行轨道</th>
              <th>节点池 / 驱动</th>
              <th>副本 / 上限</th>
              <th>云数据库 PG</th>
              <th>状态</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="item in filteredApps" :key="item.id">
              <td>
                <RouterLink
                  :to="appDetailPath(item.workspace_slug || currentWorkspace, item.slug)"
                  class="font-mono-num font-semibold hover:underline"
                  style="color: var(--text-primary)"
                >
                  {{ item.slug }}
                </RouterLink>
              </td>
              <td>
                <div class="flex items-center gap-2 text-xs">
                  <div class="flex flex-col gap-0.5">
                    <span class="font-medium inline-flex items-center gap-1" style="color: var(--text-primary)">
                      <Crown class="w-3.5 h-3.5 text-amber-500 shrink-0" />
                      {{ item.active_plan?.plan_name || '免费版' }}
                    </span>
                    <span class="text-[11px]" style="color: var(--text-muted)">
                      {{ item.active_plan?.overage_payg ? '超额转按量' : '超额拦截' }}
                    </span>
                  </div>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm !px-2 !py-0.5 text-[11px]"
                    title="修改应用套餐配置（升级 / 降级 / 超额转按量）"
                    @click="planTarget = item"
                  >
                    变更
                  </button>
                </div>
              </td>
              <td>
                <CopyBlock :content="item.url" inline />
              </td>
              <td class="font-mono-num text-xs">
                {{ item.mode === 'code' ? `code / ${item.runtime}` : 'image' }}
              </td>
              <td>
                <div class="flex items-center gap-1.5">
                  <span class="font-mono-num text-xs">{{ item.pool_slug }}</span>
                  <StatusBadge :value="item.driver_type" />
                </div>
              </td>
              <td class="font-mono-num">
                {{ item.replicas }} / {{ item.scale_config?.max_scale ?? 1 }}
              </td>
              <td>
                <StatusBadge
                  :value="item.enable_postgres ? 'enabled' : 'disabled'"
                  :label="item.enable_postgres ? item.pg_schema_name || '已开通' : '未开通'"
                />
              </td>
              <td>
                <StatusBadge :value="item.status" />
              </td>
              <td>
                <div class="flex items-center gap-2">
                  <RouterLink
                    :to="appDetailPath(item.workspace_slug || currentWorkspace, item.slug)"
                    class="deck-btn deck-btn-sm"
                  >
                    管理
                  </RouterLink>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                    title="删除应用"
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

    <!-- 网站端创建应用弹窗（必选套餐 + 超额转按量开关） -->
    <AppCreateModal
      :open="createOpen"
      :workspace="currentWorkspace"
      :pools="pools"
      @close="createOpen = false"
      @created="handleAppCreated"
      @enter="(slug) => router.push(appDetailPath(currentWorkspace, slug))"
    />

    <!-- 应用套餐配置弹窗（升级 / 降级 / 超额转按量开关） -->
    <AppPlanModal
      :open="!!planTarget"
      :app-id="planTarget?.id || 0"
      :app-slug="planTarget?.slug || ''"
      @close="planTarget = null"
      @changed="loadData"
    />

    <!-- 删除确认弹框 -->
    <ConfirmModal
      :open="!!deleteTarget"
      title="确认删除应用"
      :message="`确定要销毁应用 ${deleteTarget?.slug || ''} 吗？`"
      confirm-text="确认销毁"
      :loading="deleting"
      @close="deleteTarget = null"
      @confirm="confirmDelete"
    >
      <p class="mt-2.5 text-xs leading-relaxed" style="color: var(--text-muted)">
        销毁后将自动彻底清理该应用的容器、代码包、KV、独立 PostgreSQL 数据库、云存储、静态托管、环境变量、自定义域名、定时任务与残留锁/缓存，操作不可恢复。
      </p>
    </ConfirmModal>
  </div>
</template>
