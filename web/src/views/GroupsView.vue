<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue';
import { Plus, RefreshCw, Trash2 } from 'lucide-vue-next';
import type { AdminGroupItem, AdminUserItem, NodePoolItem } from '@/types/api';
import {
  createAdminGroupApi,
  deleteAdminGroupApi,
  listAdminGroupsApi,
  listAdminUsersApi,
  updateAdminGroupApi,
} from '@/api/admin';
import { listNodesApi } from '@/api/nodes';
import { useToast } from '@/composables/useToast';
import PageHeader from '@/components/ui/PageHeader.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import ConfirmModal from '@/components/ui/ConfirmModal.vue';
import FormField from '@/components/ui/FormField.vue';

const toast = useToast();

const groups = ref<AdminGroupItem[]>([]);
const allUsers = ref<AdminUserItem[]>([]);
const allPools = ref<NodePoolItem[]>([]);
const loading = ref(false);

const modalOpen = ref(false);
const editingGroup = ref<AdminGroupItem | null>(null);
const saving = ref(false);

const form = reactive({
  slug: '',
  name: '',
  description: '',
  max_apps: 10,
  max_replicas: 5,
  max_cpu_cores: 1,
  max_memory_mb: 512,
  allow_custom_image: false,
  allow_postgres: true,
  allowed_pool_ids: [] as number[],
  member_user_ids: [] as number[],
});

const deleteTarget = ref<AdminGroupItem | null>(null);
const deleting = ref(false);

async function loadData() {
  loading.value = true;
  try {
    const [gRes, uRes, nRes] = await Promise.all([
      listAdminGroupsApi(),
      listAdminUsersApi(),
      listNodesApi(),
    ]);
    groups.value = gRes.items || [];
    allUsers.value = uRes.items || [];
    allPools.value = nRes.pools || [];
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载用户组数据失败');
  } finally {
    loading.value = false;
  }
}

function poolNameById(id: number) {
  return allPools.value.find((p) => p.id === id)?.name || `池#${id}`;
}

function openCreate() {
  editingGroup.value = null;
  form.slug = '';
  form.name = '';
  form.description = '';
  form.max_apps = 10;
  form.max_replicas = 5;
  form.max_cpu_cores = 1;
  form.max_memory_mb = 512;
  form.allow_custom_image = false;
  form.allow_postgres = true;
  form.allowed_pool_ids = [];
  form.member_user_ids = [];
  modalOpen.value = true;
}

function openEdit(g: AdminGroupItem) {
  editingGroup.value = g;
  form.slug = g.slug;
  form.name = g.name;
  form.description = g.description;
  form.max_apps = g.quota.max_apps;
  form.max_replicas = g.quota.max_replicas;
  form.max_cpu_cores = g.quota.max_cpu_cores;
  form.max_memory_mb = g.quota.max_memory_mb;
  form.allow_custom_image = g.quota.allow_custom_image;
  form.allow_postgres = g.quota.allow_postgres;
  form.allowed_pool_ids = [...(g.allowed_pool_ids || [])];
  form.member_user_ids = (g.members || []).map((m) => m.id);
  modalOpen.value = true;
}

function toggleNum(arr: number[], id: number): number[] {
  return arr.includes(id) ? arr.filter((x) => x !== id) : [...arr, id];
}

async function handleSave() {
  saving.value = true;
  const quota = {
    max_apps: Number(form.max_apps),
    max_replicas: Number(form.max_replicas),
    max_cpu_cores: Number(form.max_cpu_cores),
    max_memory_mb: Number(form.max_memory_mb),
    allow_custom_image: form.allow_custom_image,
    allow_postgres: form.allow_postgres,
  };
  try {
    if (!editingGroup.value) {
      await createAdminGroupApi({
        slug: form.slug.trim(),
        name: form.name.trim(),
        description: form.description.trim(),
        quota,
        allowed_pool_ids: form.allowed_pool_ids,
        member_user_ids: form.member_user_ids,
      });
      toast.success(`用户组 ${form.name.trim()} 已创建`);
    } else {
      await updateAdminGroupApi(editingGroup.value.id, {
        name: form.name.trim(),
        description: form.description.trim(),
        quota,
        allowed_pool_ids: form.allowed_pool_ids,
        member_user_ids: form.member_user_ids,
      });
      toast.success(`用户组 ${form.name.trim()} 已更新`);
    }
    modalOpen.value = false;
    await loadData();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存用户组失败');
  } finally {
    saving.value = false;
  }
}

async function confirmDelete() {
  if (!deleteTarget.value) return;
  deleting.value = true;
  try {
    await deleteAdminGroupApi(deleteTarget.value.id);
    toast.success(`已删除用户组 ${deleteTarget.value.name}`);
    deleteTarget.value = null;
    await loadData();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '删除用户组失败');
  } finally {
    deleting.value = false;
  }
}

onMounted(() => void loadData());
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <PageHeader
      title="用户组管理"
      subtitle="按组统一管理资源配额模板、可调度节点池授权与组成员关系"
    >
      <template #actions>
        <button type="button" class="deck-btn" :disabled="loading" @click="loadData">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
        <button type="button" class="deck-btn deck-btn-primary" @click="openCreate">
          <Plus class="w-3.5 h-3.5" />
          新建用户组
        </button>
      </template>
    </PageHeader>

    <div class="deck-panel overflow-hidden">
      <EmptyState
        v-if="!loading && groups.length === 0"
        title="暂未创建任何用户组"
        description="点击「新建用户组」创建配额与节点池授权模板（例如默认开发组、高级弹性组）"
      />
      <div v-else class="deck-table-wrap">
        <table class="deck-table">
          <thead>
            <tr>
              <th>用户组</th>
              <th>配额模板</th>
              <th>高级权限</th>
              <th>授权节点池</th>
              <th>组成员 ({{ allUsers.length }} 总账号)</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="g in groups" :key="g.id">
              <td>
                <div class="font-semibold">{{ g.name }}</div>
                <div class="text-xs font-mono-num" style="color: var(--text-muted)">
                  {{ g.slug }} {{ g.description ? `· ${g.description}` : '' }}
                </div>
              </td>
              <td class="font-mono-num text-xs">
                免费应用≤{{ g.quota.max_apps }}（收费不限） · 副本≤{{ g.quota.max_replicas }} · {{ g.quota.max_cpu_cores }}C/{{ g.quota.max_memory_mb }}MB
              </td>
              <td>
                <div class="flex flex-wrap gap-1">
                  <StatusBadge
                    :value="g.quota.allow_postgres ? 'enabled' : 'disabled'"
                    :label="g.quota.allow_postgres ? '允许 PG' : '禁 PG'"
                  />
                  <StatusBadge
                    :value="g.quota.allow_custom_image ? 'enabled' : 'disabled'"
                    :label="g.quota.allow_custom_image ? '允许镜像' : '仅代码'"
                  />
                </div>
              </td>
              <td>
                <div class="flex flex-wrap gap-1">
                  <span
                    v-for="pid in g.allowed_pool_ids"
                    :key="pid"
                    class="px-2 py-0.5 rounded text-xs"
                    style="background: var(--accent-soft); color: var(--accent)"
                  >
                    {{ poolNameById(pid) }}
                  </span>
                  <span v-if="!g.allowed_pool_ids?.length" class="text-xs" style="color: var(--text-muted)">
                    沿用池默认可见性
                  </span>
                </div>
              </td>
              <td>
                <div class="flex flex-wrap gap-1">
                  <span
                    v-for="m in g.members"
                    :key="m.id"
                    class="px-2 py-0.5 rounded text-xs font-mono-num"
                    style="background: var(--bg-subtle)"
                  >
                    {{ m.username }}
                  </span>
                  <span v-if="!g.members?.length" class="text-xs" style="color: var(--text-muted)">0 人</span>
                </div>
              </td>
              <td>
                <div class="flex items-center gap-2">
                  <button type="button" class="deck-btn deck-btn-sm" @click="openEdit(g)">编辑</button>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                    @click="deleteTarget = g"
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

    <!-- 新建/编辑用户组弹框 -->
    <BaseModal
      :open="modalOpen"
      :title="editingGroup ? `编辑用户组：${editingGroup.name}` : '新建用户组'"
      width="lg"
      @close="modalOpen = false"
    >
      <div class="flex flex-col gap-4">
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
          <FormField label="组标识 (slug)" required>
            <input v-model="form.slug" class="deck-input font-mono-num" :disabled="!!editingGroup" placeholder="pro-devs" />
          </FormField>
          <FormField label="组显示名称" required>
            <input v-model="form.name" class="deck-input" placeholder="高级开发组" />
          </FormField>
        </div>

        <FormField label="用途说明">
          <input v-model="form.description" class="deck-input" placeholder="如：开放 K3s 弹性池与独立 PG Schema" />
        </FormField>

        <div class="grid grid-cols-2 sm:grid-cols-4 gap-3.5">
          <FormField label="最大免费应用数" hint="仅限制免费套餐，收费套餐不限">
            <input v-model.number="form.max_apps" type="number" min="1" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="单应用最大副本">
            <input v-model.number="form.max_replicas" type="number" min="1" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="CPU 核上限">
            <input v-model.number="form.max_cpu_cores" type="number" step="0.5" min="0.5" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="内存上限 (MB)">
            <input v-model.number="form.max_memory_mb" type="number" min="64" class="deck-input font-mono-num" />
          </FormField>
        </div>

        <div class="flex flex-wrap gap-5 text-xs">
          <label class="flex items-center gap-2 cursor-pointer">
            <input v-model="form.allow_postgres" type="checkbox" />
            <span>允许开通独立 PostgreSQL Schema</span>
          </label>
          <label class="flex items-center gap-2 cursor-pointer">
            <input v-model="form.allow_custom_image" type="checkbox" />
            <span>允许部署自定义 OCI 容器镜像</span>
          </label>
        </div>

        <FormField label="授权可调度节点池">
          <div class="flex flex-wrap gap-2 mt-1">
            <button
              v-for="p in allPools"
              :key="p.id"
              type="button"
              class="px-2.5 py-1 rounded border text-xs cursor-pointer"
              :style="
                form.allowed_pool_ids.includes(p.id)
                  ? { background: 'var(--accent-soft)', borderColor: 'var(--accent)', color: 'var(--accent)' }
                  : { borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }
              "
              @click="form.allowed_pool_ids = toggleNum(form.allowed_pool_ids, p.id)"
            >
              {{ p.name }} ({{ p.driver_type }})
            </button>
          </div>
        </FormField>

        <FormField label="组成员选择">
          <div class="flex flex-wrap gap-2 mt-1">
            <button
              v-for="u in allUsers"
              :key="u.id"
              type="button"
              class="px-2.5 py-1 rounded border text-xs font-mono-num cursor-pointer"
              :style="
                form.member_user_ids.includes(u.id)
                  ? { background: 'var(--accent-soft)', borderColor: 'var(--accent)', color: 'var(--accent)' }
                  : { borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }
              "
              @click="form.member_user_ids = toggleNum(form.member_user_ids, u.id)"
            >
              {{ u.username }} ({{ u.display_name }})
            </button>
          </div>
        </FormField>
      </div>

      <template #footer>
        <button type="button" class="deck-btn" @click="modalOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="saving" @click="handleSave">
          {{ saving ? '保存中...' : '保存用户组' }}
        </button>
      </template>
    </BaseModal>

    <ConfirmModal
      :open="!!deleteTarget"
      title="确认删除用户组"
      :message="`确定要删除用户组 ${deleteTarget?.name || ''} 吗？`"
      confirm-text="确认删除"
      :loading="deleting"
      @close="deleteTarget = null"
      @confirm="confirmDelete"
    />
  </div>
</template>
