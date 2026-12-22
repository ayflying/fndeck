<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue';
import { useRouter } from 'vue-router';
import { Plus, RefreshCw, Search, Trash2 } from 'lucide-vue-next';
import type { AppItem, NodePoolItem } from '@/types/api';
import { createAppApi, deleteAppApi, listAppsApi } from '@/api/apps';
import { listNodesApi } from '@/api/nodes';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';
import PageHeader from '@/components/ui/PageHeader.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import CopyBlock from '@/components/ui/CopyBlock.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import ConfirmModal from '@/components/ui/ConfirmModal.vue';
import FormField from '@/components/ui/FormField.vue';

const router = useRouter();
const { currentWorkspace } = useSession();
const toast = useToast();

const apps = ref<AppItem[]>([]);
const pools = ref<NodePoolItem[]>([]);
const loading = ref(false);
const keyword = ref('');
const statusFilter = ref('');
const poolFilter = ref('');

// 创建应用小弹框
const createOpen = ref(false);
const creating = ref(false);
const createdAccessToken = ref('');
const createForm = reactive({
  slug: '',
  pool_slug: '',
  mode: 'code',
  runtime: 'node',
  auth_mode: 'public',
  enable_postgres: false,
  min_scale: 0,
  max_scale: 5,
});

// 删除确认弹框
const deleteTarget = ref<AppItem | null>(null);
const keepDataOnDelete = ref(false);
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
    if (!createForm.pool_slug && pools.value.length > 0) {
      createForm.pool_slug = pools.value[0].slug;
    }
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载应用列表失败');
  } finally {
    loading.value = false;
  }
}

function openCreateModal() {
  createForm.slug = '';
  createForm.mode = 'code';
  createForm.runtime = 'node';
  createForm.auth_mode = 'public';
  createForm.enable_postgres = false;
  createForm.min_scale = 0;
  createForm.max_scale = 5;
  createdAccessToken.value = '';
  createOpen.value = true;
}

const SLUG_RE = /^[a-z0-9][a-z0-9-]*[a-z0-9]$/;

const slugError = computed(() => {
  const s = createForm.slug.trim();
  if (!s) return '';
  if (s.length < 2 || s.length > 32) return '应用短名需为 2~32 位字符';
  if (!SLUG_RE.test(s)) return '仅支持小写字母、数字和短横线，且不能以短横线开头或结尾';
  return '';
});

function handleSlugInput(e: Event) {
  const target = e.target as HTMLInputElement;
  createForm.slug = target.value.toLowerCase();
}

async function handleCreate() {
  if (!currentWorkspace.value) return;
  const normalizedSlug = createForm.slug.trim().toLowerCase();
  createForm.slug = normalizedSlug;
  if (!SLUG_RE.test(normalizedSlug) || normalizedSlug.length < 2 || normalizedSlug.length > 32) {
    toast.error('应用短名（slug）仅支持 2~32 位小写字母、数字和短横线，且不能以短横线开头或结尾');
    return;
  }
  creating.value = true;
  try {
    const res = await createAppApi(currentWorkspace.value, {
      slug: normalizedSlug,
      pool_slug: createForm.pool_slug,
      mode: createForm.mode,
      runtime: createForm.mode === 'code' ? createForm.runtime : '',
      auth_mode: createForm.auth_mode,
      enable_postgres: createForm.enable_postgres,
      scale_config: {
        min_scale: Number(createForm.min_scale),
        max_scale: Number(createForm.max_scale),
      },
    });
    toast.success(`应用 ${res.app.slug} 创建成功`);
    await loadData();
    if (res.access_token) {
      createdAccessToken.value = res.access_token;
    } else {
      createOpen.value = false;
      void router.push(`/apps/${res.app.slug}`);
    }
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '创建应用失败');
  } finally {
    creating.value = false;
  }
}

async function confirmDelete() {
  if (!deleteTarget.value || !currentWorkspace.value) return;
  deleting.value = true;
  try {
    await deleteAppApi(currentWorkspace.value, deleteTarget.value.slug, keepDataOnDelete.value);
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
        <button type="button" class="deck-btn deck-btn-primary" @click="openCreateModal">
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
        description="点击右上角「创建应用」几秒钟上线一个新云函数或容器服务"
      >
        <button type="button" class="deck-btn deck-btn-primary" @click="openCreateModal">
          <Plus class="w-3.5 h-3.5" />
          立即创建应用
        </button>
      </EmptyState>

      <div v-else class="deck-table-wrap">
        <table class="deck-table">
          <thead>
            <tr>
              <th>应用名称</th>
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
                  :to="`/apps/${item.slug}`"
                  class="font-mono-num font-semibold hover:underline"
                  style="color: var(--text-primary)"
                >
                  {{ item.slug }}
                </RouterLink>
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
                  <RouterLink :to="`/apps/${item.slug}`" class="deck-btn deck-btn-sm">
                    管理
                  </RouterLink>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                    title="删除应用"
                    @click="deleteTarget = item; keepDataOnDelete = false"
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

    <!-- 创建应用小弹框 -->
    <BaseModal
      :open="createOpen"
      title="创建迷你应用"
      subtitle="创建后自动分配独立泛域名与内置 KV 数据令牌"
      width="md"
      @close="createOpen = false"
    >
      <div v-if="createdAccessToken" class="flex flex-col gap-3">
        <p class="text-sm" style="color: var(--ok)">
          应用已创建成功！请立即保存一次性访问令牌（关闭后不再明文展示）：
        </p>
        <CopyBlock label="应用访问令牌 (X-Fndeck-Token / Bearer)" :content="createdAccessToken" />
      </div>

      <form v-else class="flex flex-col gap-3.5" @submit.prevent="handleCreate">
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
          <FormField
            label="应用短名 (slug)"
            required
            :hint="slugError ? '' : '仅支持小写字母、数字、短横线（2~32 位，输入大写将自动转小写）'"
            :error="slugError"
          >
            <input
              :value="createForm.slug"
              class="deck-input font-mono-num"
              required
              placeholder="score-board"
              @input="handleSlugInput"
            />
          </FormField>
          <FormField label="目标节点池" required>
            <select v-model="createForm.pool_slug" class="deck-select" required>
              <option v-for="p in pools" :key="p.id" :value="p.slug">
                {{ p.name }} ({{ p.driver_type }})
              </option>
            </select>
          </FormField>
        </div>

        <div class="grid grid-cols-1 sm:grid-cols-3 gap-3.5">
          <FormField label="运行轨道" required>
            <select v-model="createForm.mode" class="deck-select">
              <option value="code">代码热加载 (code)</option>
              <option value="image">自定义镜像 (image)</option>
            </select>
          </FormField>
          <FormField v-if="createForm.mode === 'code'" label="代码运行时" required>
            <select v-model="createForm.runtime" class="deck-select">
              <option value="node">Node.js</option>
              <option value="bun">Bun (JS/TS)</option>
              <option value="python">Python</option>
            </select>
          </FormField>
          <FormField label="公网访问控制">
            <select v-model="createForm.auth_mode" class="deck-select">
              <option value="public">公开访问 (public)</option>
              <option value="token">令牌访问 (token)</option>
            </select>
          </FormField>
        </div>

        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
          <FormField label="最小实例数 (0 为缩容到零)">
            <input v-model.number="createForm.min_scale" type="number" min="0" max="5" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="最大实例数 (Docker 固定 1)">
            <input v-model.number="createForm.max_scale" type="number" min="1" max="20" class="deck-input font-mono-num" />
          </FormField>
        </div>

        <label class="flex items-center gap-2 text-xs cursor-pointer pt-1">
          <input v-model="createForm.enable_postgres" type="checkbox" />
          <span>同时开通独立 PostgreSQL Schema（支持免驱动 /data/v1/sql 与 DATABASE_URL）</span>
        </label>
      </form>

      <template #footer>
        <template v-if="createdAccessToken">
          <button
            type="button"
            class="deck-btn deck-btn-primary"
            @click="createOpen = false; router.push(`/apps/${createForm.slug.trim()}`)"
          >
            进入应用工作区
          </button>
        </template>
        <template v-else>
          <button type="button" class="deck-btn" @click="createOpen = false">取消</button>
          <button type="button" class="deck-btn deck-btn-primary" :disabled="creating" @click="handleCreate">
            {{ creating ? '创建中...' : '创建应用' }}
          </button>
        </template>
      </template>
    </BaseModal>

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
      <label class="mt-3 flex items-center gap-2 text-xs cursor-pointer">
        <input v-model="keepDataOnDelete" type="checkbox" />
        <span>保留该应用的 KV 与 PostgreSQL Schema 数据（不勾选将一并彻底清理）</span>
      </label>
    </ConfirmModal>
  </div>
</template>
