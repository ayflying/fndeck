<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue';
import { RefreshCw, Trash2, UserPlus, Users } from 'lucide-vue-next';
import type { AppItem, AppMemberItem, UserCandidateItem } from '@/types/api';
import { listAppMembersApi, removeAppMemberApi, upsertAppMemberApi } from '@/api/apps';
import { useToast } from '@/composables/useToast';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';
import UserSearchPicker from '@/components/ui/UserSearchPicker.vue';

const props = defineProps<{
  workspace: string;
  app: AppItem;
}>();

const toast = useToast();

const directMembers = ref<AppMemberItem[]>([]);
const workspaceMembers = ref<AppMemberItem[]>([]);
const canManage = ref(false);
const loading = ref(false);

const addOpen = ref(false);
const saving = ref(false);
const selectedUser = ref<UserCandidateItem | null>(null);
const addForm = reactive({ role: 'developer' as 'developer' | 'viewer' });

const existingRoleMap = computed<Record<number, string>>(() => {
  const map: Record<number, string> = {};
  for (const m of workspaceMembers.value) {
    map[m.user_id] = m.role;
  }
  for (const m of directMembers.value) {
    map[m.user_id] = m.role;
  }
  return map;
});

async function loadMembers() {
  if (!props.workspace || !props.app.slug) return;
  loading.value = true;
  try {
    const res = await listAppMembersApi(props.workspace, props.app.slug);
    directMembers.value = res.items || [];
    workspaceMembers.value = res.workspace_members || [];
    canManage.value = Boolean(res.can_manage);
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载应用协作者失败');
  } finally {
    loading.value = false;
  }
}

function openAddModal() {
  selectedUser.value = null;
  addForm.role = 'developer';
  addOpen.value = true;
}

async function handleAddMember() {
  if (!selectedUser.value) {
    toast.error('请先搜索并从列表中选择一位用户');
    return;
  }
  saving.value = true;
  try {
    await upsertAppMemberApi(props.workspace, props.app.slug, {
      user_id: selectedUser.value.user_id,
      role: addForm.role,
    });
    toast.success(`已将 ${selectedUser.value.display_name || selectedUser.value.username} 添加为应用协作者`);
    addOpen.value = false;
    selectedUser.value = null;
    await loadMembers();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '添加应用协作者失败');
  } finally {
    saving.value = false;
  }
}

async function handleRoleChange(member: AppMemberItem, nextRole: string) {
  try {
    await upsertAppMemberApi(props.workspace, props.app.slug, {
      user_id: member.user_id,
      role: nextRole,
    });
    toast.success(`已更新 ${member.display_name || member.username} 的协作角色`);
    await loadMembers();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '更新协作者角色失败');
  }
}

async function handleRemove(member: AppMemberItem) {
  try {
    await removeAppMemberApi(props.workspace, props.app.slug, member.user_id);
    toast.success(`已移除应用协作者 ${member.display_name || member.username}`);
    await loadMembers();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '移除应用协作者失败');
  }
}

watch(
  () => [props.workspace, props.app.slug],
  () => void loadMembers(),
);
onMounted(() => void loadMembers());
</script>

<template>
  <div class="flex flex-col gap-4">
    <!-- 应用直接协作者列表 -->
    <div class="deck-panel overflow-hidden">
      <div
        class="px-4 py-3 border-b flex flex-wrap items-center justify-between gap-2"
        style="border-color: var(--border-line)"
      >
        <div>
          <h3 class="text-sm font-semibold flex items-center gap-1.5">
            <Users class="w-4 h-4" />
            应用直接协作者
          </h3>
          <p class="text-xs mt-0.5" style="color: var(--text-muted)">
            仅授予当前应用（{{ app.slug }}）的协作权限，无需将协作者加入整个工作空间，也不会暴露同空间其他应用。
          </p>
        </div>
        <div class="flex items-center gap-2">
          <button type="button" class="deck-btn deck-btn-sm" :disabled="loading" @click="loadMembers">
            <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
            刷新
          </button>
          <button
            v-if="canManage"
            type="button"
            class="deck-btn deck-btn-sm deck-btn-primary"
            @click="openAddModal"
          >
            <UserPlus class="w-3.5 h-3.5" />
            添加协作者
          </button>
        </div>
      </div>

      <EmptyState
        v-if="directMembers.length === 0"
        title="暂未添加应用级直接协作者"
        description="点击右上角「添加协作者」，输入昵称或用户名搜索后即可单独邀请协同发版与查看日志"
      />
      <div v-else class="deck-table-wrap">
        <table class="deck-table">
          <thead>
            <tr>
              <th>昵称 / 用户名</th>
              <th>邮箱</th>
              <th>应用协作角色</th>
              <th v-if="canManage">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="m in directMembers" :key="m.user_id">
              <td>
                <div class="font-medium">{{ m.display_name || m.username }}</div>
                <div class="text-[11px] font-mono-num" style="color: var(--text-muted)">@{{ m.username }}</div>
              </td>
              <td class="font-mono-num text-xs" style="color: var(--text-muted)">{{ m.email }}</td>
              <td>
                <select
                  v-if="canManage"
                  :value="m.role"
                  class="deck-select !w-40 !py-1 text-xs"
                  @change="handleRoleChange(m, ($event.target as HTMLSelectElement).value)"
                >
                  <option value="developer">开发者 (developer)</option>
                  <option value="viewer">只读成员 (viewer)</option>
                </select>
                <StatusBadge v-else :value="m.role" />
              </td>
              <td v-if="canManage">
                <button
                  type="button"
                  class="deck-btn deck-btn-sm deck-btn-danger"
                  @click="handleRemove(m)"
                >
                  <Trash2 class="w-3 h-3" />
                  移除
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- 所属工作空间继承成员（只读参照） -->
    <div class="deck-panel overflow-hidden">
      <div class="px-4 py-3 border-b" style="border-color: var(--border-line)">
        <h3 class="text-sm font-semibold">所属工作空间继承成员（{{ workspace }}）</h3>
        <p class="text-xs mt-0.5" style="color: var(--text-muted)">
          以下成员已通过工作空间拥有本应用访问权限；如需调整空间级成员请前往「用户设置 → 空间与令牌」。
        </p>
      </div>
      <EmptyState v-if="workspaceMembers.length === 0" title="暂无空间继承成员" />
      <div v-else class="deck-table-wrap">
        <table class="deck-table">
          <thead>
            <tr>
              <th>昵称 / 用户名</th>
              <th>邮箱</th>
              <th>空间角色</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="m in workspaceMembers" :key="m.user_id">
              <td>
                <div class="font-medium">{{ m.display_name || m.username }}</div>
                <div class="text-[11px] font-mono-num" style="color: var(--text-muted)">@{{ m.username }}</div>
              </td>
              <td class="font-mono-num text-xs" style="color: var(--text-muted)">{{ m.email }}</td>
              <td><StatusBadge :value="m.role" /></td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- 添加应用协作者弹框（先按昵称/用户名搜索，再从候选列表选择） -->
    <BaseModal
      :open="addOpen"
      title="添加应用协作者"
      :subtitle="`为应用 ${workspace}/${app.slug} 单独授予协作权限`"
      width="md"
      @close="addOpen = false"
    >
      <div class="flex flex-col gap-4">
        <FormField label="搜索并选择用户" required hint="支持按昵称、用户名或邮箱模糊搜索后从列表选择">
          <UserSearchPicker v-model="selectedUser" :existing-roles="existingRoleMap" />
        </FormField>
        <FormField label="应用协作角色" required hint="开发者可发版、改环境变量、查日志/KV/SQL；只读成员仅可查看状态与日志">
          <select v-model="addForm.role" class="deck-select">
            <option value="developer">开发者 (developer)</option>
            <option value="viewer">只读成员 (viewer)</option>
          </select>
        </FormField>
      </div>
      <template #footer>
        <button type="button" class="deck-btn" @click="addOpen = false">取消</button>
        <button
          type="button"
          class="deck-btn deck-btn-primary"
          :disabled="saving || !selectedUser"
          @click="handleAddMember"
        >
          {{ saving ? '保存中...' : '确认添加' }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>
