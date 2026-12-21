<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue';
import { Plus, RefreshCw, Search, Trash2 } from 'lucide-vue-next';
import type { AdminGroupItem, AdminUserItem } from '@/types/api';
import {
  createAdminUserApi,
  deleteAdminUserApi,
  listAdminGroupsApi,
  listAdminUsersApi,
  updateAdminUserApi,
} from '@/api/admin';
import { useToast } from '@/composables/useToast';
import PageHeader from '@/components/ui/PageHeader.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import ConfirmModal from '@/components/ui/ConfirmModal.vue';
import FormField from '@/components/ui/FormField.vue';

const toast = useToast();

const users = ref<AdminUserItem[]>([]);
const failedAvatars = ref<Record<number, boolean>>({});
const groups = ref<AdminGroupItem[]>([]);
const loading = ref(false);
const keyword = ref('');
const statusFilter = ref('');
const groupFilter = ref<number>(0);

// 新建/编辑用户弹框
const modalOpen = ref(false);
const editingUser = ref<AdminUserItem | null>(null);
const saving = ref(false);
const form = reactive({
  username: '',
  email: '',
  display_name: '',
  password: '',
  system_role: 'user',
  status: 1,
  group_ids: [] as number[],
});

const deleteTarget = ref<AdminUserItem | null>(null);
const deleting = ref(false);

async function loadData() {
  loading.value = true;
  try {
    const [uRes, gRes] = await Promise.all([
      listAdminUsersApi({
        keyword: keyword.value.trim(),
        status: statusFilter.value,
        group_id: groupFilter.value,
      }),
      listAdminGroupsApi(),
    ]);
    users.value = uRes.items || [];
    groups.value = gRes.items || [];
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载用户列表失败');
  } finally {
    loading.value = false;
  }
}

function openCreate() {
  editingUser.value = null;
  form.username = '';
  form.email = '';
  form.display_name = '';
  form.password = '';
  form.system_role = 'user';
  form.status = 1;
  form.group_ids = [];
  modalOpen.value = true;
}

function openEdit(u: AdminUserItem) {
  editingUser.value = u;
  form.username = u.username;
  form.email = u.email;
  form.display_name = u.display_name;
  form.password = '';
  form.system_role = u.system_role;
  form.status = u.status;
  form.group_ids = (u.groups || []).map((g) => g.id);
  modalOpen.value = true;
}

function toggleGroup(id: number) {
  if (form.group_ids.includes(id)) {
    form.group_ids = form.group_ids.filter((g) => g !== id);
  } else {
    form.group_ids = [...form.group_ids, id];
  }
}

async function handleSave() {
  saving.value = true;
  try {
    if (!editingUser.value) {
      await createAdminUserApi({
        username: form.username.trim(),
        email: form.email.trim(),
        display_name: form.display_name.trim(),
        password: form.password,
        system_role: form.system_role,
        group_ids: form.group_ids,
      });
      toast.success(`用户 ${form.username.trim()} 创建成功`);
    } else {
      await updateAdminUserApi(editingUser.value.id, {
        email: form.email.trim(),
        display_name: form.display_name.trim(),
        system_role: form.system_role,
        status: Number(form.status),
        password: form.password.trim() ? form.password : undefined,
        group_ids: form.group_ids,
      });
      toast.success(`用户 ${editingUser.value.username} 信息已更新`);
    }
    modalOpen.value = false;
    await loadData();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存用户失败');
  } finally {
    saving.value = false;
  }
}

async function toggleUserStatus(u: AdminUserItem) {
  try {
    const next = u.status === 1 ? 0 : 1;
    await updateAdminUserApi(u.id, { status: next });
    toast.success(next === 1 ? `已启用 ${u.username}` : `已禁用 ${u.username}`);
    await loadData();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '切换状态失败');
  }
}

async function confirmDelete() {
  if (!deleteTarget.value) return;
  deleting.value = true;
  try {
    await deleteAdminUserApi(deleteTarget.value.id);
    toast.success(`已删除用户 ${deleteTarget.value.username}`);
    deleteTarget.value = null;
    await loadData();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '删除用户失败');
  } finally {
    deleting.value = false;
  }
}

onMounted(() => void loadData());
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <PageHeader title="用户管理" :subtitle="`平台共 ${users.length} 名账号 · 支持角色分配、状态启停、密码重置与用户组绑定`">
      <template #actions>
        <button type="button" class="deck-btn" :disabled="loading" @click="loadData">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
        <button type="button" class="deck-btn deck-btn-primary" @click="openCreate">
          <Plus class="w-3.5 h-3.5" />
          新建用户
        </button>
      </template>
    </PageHeader>

    <div class="deck-panel p-3 flex flex-wrap items-center gap-3">
      <div class="relative flex-1 min-w-[220px]">
        <Search class="w-3.5 h-3.5 absolute left-3 top-1/2 -translate-y-1/2" style="color: var(--text-muted)" />
        <input
          v-model="keyword"
          class="deck-input !pl-8"
          placeholder="搜索用户名、昵称或邮箱..."
          @keyup.enter="loadData"
        />
      </div>
      <select v-model="statusFilter" class="deck-select !w-36" @change="loadData">
        <option value="">全部状态</option>
        <option value="1">正常启用</option>
        <option value="0">已禁用</option>
      </select>
      <select v-model.number="groupFilter" class="deck-select !w-44" @change="loadData">
        <option :value="0">全部用户组</option>
        <option v-for="g in groups" :key="g.id" :value="g.id">{{ g.name }}</option>
      </select>
      <button type="button" class="deck-btn" @click="loadData">查询</button>
    </div>

    <div class="deck-panel overflow-hidden">
      <EmptyState v-if="!loading && users.length === 0" title="没有符合条件的用户" />
      <div v-else class="deck-table-wrap">
        <table class="deck-table">
          <thead>
            <tr>
              <th>用户名 / 昵称</th>
              <th>邮箱</th>
              <th>系统角色</th>
              <th>所属用户组</th>
              <th>状态</th>
              <th>最近登录</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="u in users" :key="u.id">
              <td>
                <div class="flex items-center gap-2.5">
                  <img
                    v-if="u.avatar_url && !failedAvatars[u.id]"
                    :src="u.avatar_url"
                    :alt="u.display_name || u.username"
                    referrerpolicy="no-referrer"
                    class="size-8 rounded-full object-cover shrink-0"
                    style="background: var(--bg-subtle)"
                    @error="failedAvatars[u.id] = true"
                  />
                  <span
                    v-else
                    aria-hidden="true"
                    class="size-8 rounded-full grid place-items-center text-xs font-semibold shrink-0"
                    style="background: var(--bg-subtle); color: var(--text-secondary)"
                  >
                    {{ (u.display_name || u.username || '').slice(0, 1).toUpperCase() }}
                  </span>
                  <div class="min-w-0">
                    <div class="font-mono-num font-semibold">{{ u.username }}</div>
                    <div class="text-xs" style="color: var(--text-muted)">{{ u.display_name }}</div>
                  </div>
                </div>
              </td>
              <td class="font-mono-num text-xs">{{ u.email }}</td>
              <td><StatusBadge :value="u.system_role" /></td>
              <td>
                <div class="flex flex-wrap gap-1">
                  <span
                    v-for="g in u.groups"
                    :key="g.id"
                    class="px-2 py-0.5 rounded text-xs"
                    style="background: var(--bg-subtle); color: var(--text-secondary)"
                  >
                    {{ g.name }}
                  </span>
                  <span v-if="!u.groups?.length" class="text-xs" style="color: var(--text-muted)">未分组</span>
                </div>
              </td>
              <td>
                <StatusBadge :value="String(u.status)" :label="u.status === 1 ? '正常' : '已禁用'" />
              </td>
              <td class="font-mono-num text-xs" style="color: var(--text-muted)">
                {{ u.last_login_at ? u.last_login_at.slice(0, 19).replace('T', ' ') : '从未登录' }}
              </td>
              <td>
                <div class="flex items-center gap-2">
                  <button type="button" class="deck-btn deck-btn-sm" @click="openEdit(u)">编辑</button>
                  <button type="button" class="deck-btn deck-btn-sm" @click="toggleUserStatus(u)">
                    {{ u.status === 1 ? '禁用' : '启用' }}
                  </button>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                    @click="deleteTarget = u"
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

    <!-- 新建/编辑用户弹框 -->
    <BaseModal
      :open="modalOpen"
      :title="editingUser ? `编辑用户：${editingUser.username}` : '新建平台用户'"
      width="md"
      @close="modalOpen = false"
    >
      <div class="flex flex-col gap-3.5">
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
          <FormField label="用户名" required>
            <input v-model="form.username" class="deck-input font-mono-num" :disabled="!!editingUser" placeholder="dev01" />
          </FormField>
          <FormField label="显示昵称">
            <input v-model="form.display_name" class="deck-input" placeholder="张三" />
          </FormField>
        </div>

        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
          <FormField label="邮箱地址" required>
            <input v-model="form.email" type="email" class="deck-input" placeholder="dev01@example.com" />
          </FormField>
          <FormField :label="editingUser ? '重置密码（留空则不修改）' : '初始密码（至少8位）'" :required="!editingUser">
            <input v-model="form.password" type="password" class="deck-input" placeholder="请输入密码" />
          </FormField>
        </div>

        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
          <FormField label="系统角色">
            <select v-model="form.system_role" class="deck-select">
              <option value="user">普通用户 (user)</option>
              <option value="super_admin">超级管理员 (super_admin)</option>
            </select>
          </FormField>
          <FormField v-if="editingUser" label="账号状态">
            <select v-model.number="form.status" class="deck-select">
              <option :value="1">正常启用</option>
              <option :value="0">禁用登录</option>
            </select>
          </FormField>
        </div>

        <FormField label="所属用户组（可多选）">
          <div class="flex flex-wrap gap-2 mt-1">
            <button
              v-for="g in groups"
              :key="g.id"
              type="button"
              class="px-2.5 py-1 rounded border text-xs cursor-pointer"
              :style="
                form.group_ids.includes(g.id)
                  ? { background: 'var(--accent-soft)', borderColor: 'var(--accent)', color: 'var(--accent)' }
                  : { borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }
              "
              @click="toggleGroup(g.id)"
            >
              {{ g.name }}
            </button>
            <span v-if="groups.length === 0" class="text-xs" style="color: var(--text-muted)">
              暂无用户组，请先在「用户组管理」创建
            </span>
          </div>
        </FormField>
      </div>

      <template #footer>
        <button type="button" class="deck-btn" @click="modalOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="saving" @click="handleSave">
          {{ saving ? '保存中...' : '保存' }}
        </button>
      </template>
    </BaseModal>

    <ConfirmModal
      :open="!!deleteTarget"
      title="确认删除用户"
      :message="`确定要删除账号 ${deleteTarget?.username || ''} 吗？`"
      confirm-text="确认删除"
      :loading="deleting"
      @close="deleteTarget = null"
      @confirm="confirmDelete"
    />
  </div>
</template>
