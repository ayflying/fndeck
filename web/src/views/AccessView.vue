<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue';
import { Globe, KeyRound, Plus, RefreshCw, SlidersHorizontal, Trash2, UserPlus } from 'lucide-vue-next';
import type { TokenItem, UserCandidateItem, WorkspaceMemberItem } from '@/types/api';
import {
  createTokenApi,
  createWorkspaceApi,
  listTokensApi,
  listWorkspaceMembersApi,
  listWorkspacesApi,
  removeWorkspaceMemberApi,
  revokeTokenApi,
  updateTokenWorkspaceApi,
  upsertWorkspaceMemberApi,
} from '@/api/access';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';
import PageHeader from '@/components/ui/PageHeader.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';
import CopyBlock from '@/components/ui/CopyBlock.vue';
import UserSearchPicker from '@/components/ui/UserSearchPicker.vue';

const props = withDefaults(
  defineProps<{
    embedded?: boolean;
  }>(),
  { embedded: false },
);

const { currentWorkspace, workspaces, isSuperAdmin, syncWorkspaceSelection, setCurrentWorkspace } = useSession();
const toast = useToast();

const currentWorkspaceObj = computed(() =>
  workspaces.value.find((w) => w.slug === currentWorkspace.value) || null,
);
const canManageCurrentWsMembers = computed(
  () => isSuperAdmin.value || currentWorkspaceObj.value?.role === 'workspace_owner',
);

const members = ref<WorkspaceMemberItem[]>([]);
const tokens = ref<TokenItem[]>([]);
const loading = ref(false);

// 新建空间弹框
const wsOpen = ref(false);
const wsSaving = ref(false);
const wsForm = reactive({ slug: '', name: '' });

// 邀请成员弹框（先搜索昵称/用户名/邮箱，再从候选列表选择）
const memberOpen = ref(false);
const memberSaving = ref(false);
const selectedMemberUser = ref<UserCandidateItem | null>(null);
const memberForm = reactive({ role: 'developer' });

const existingMemberRoleMap = computed<Record<number, string>>(() => {
  const map: Record<number, string> = {};
  for (const m of members.value) {
    map[m.user_id] = m.role;
  }
  return map;
});

// 创建 PAT 弹框（默认「全部有权访问的工作空间」，新建工作空间后 MCP 自动可用）
const patOpen = ref(false);
const patSaving = ref(false);
const createdPlainPAT = ref('');
const patForm = reactive({
  name: '',
  workspace_slug: '',
  expires_days: 90,
  scopes: ['*'] as string[],
});

// 修改已有 PAT 作用空间范围弹框
const patScopeOpen = ref(false);
const patScopeSaving = ref(false);
const patScopeTarget = ref<TokenItem | null>(null);
const patScopeWorkspace = ref('');

const allScopeOptions = [
  { value: '*', label: '全部权限 (*)' },
  { value: 'apps:read', label: '读取应用' },
  { value: 'apps:write', label: '创建/发版应用' },
  { value: 'logs:read', label: '查看日志' },
  { value: 'env:write', label: '修改环境变量' },
  { value: 'kv:read', label: '读取 KV' },
  { value: 'kv:write', label: '写入 KV' },
  { value: 'sql:write', label: '执行 SQL' },
  { value: 'nodes:read', label: '查看节点池' },
];

const mcpConfigSnippet = computed(() => {
  if (!createdPlainPAT.value) return '';
  return JSON.stringify(
    {
      mcpServers: {
        fndeck: {
          url: `${location.origin}/mcp`,
          headers: {
            Authorization: `Bearer ${createdPlainPAT.value}`,
          },
        },
      },
    },
    null,
    2,
  );
});

async function loadData() {
  loading.value = true;
  try {
    const canListWsMembers =
      Boolean(currentWorkspace.value) && currentWorkspaceObj.value?.role !== 'app_collaborator';
    const [tokRes, memRes] = await Promise.all([
      listTokensApi(),
      canListWsMembers
        ? listWorkspaceMembersApi(currentWorkspace.value)
        : Promise.resolve({ items: [] }),
    ]);
    tokens.value = tokRes.items || [];
    members.value = memRes.items || [];
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载空间与令牌数据失败');
  } finally {
    loading.value = false;
  }
}

async function handleCreateWorkspace() {
  wsSaving.value = true;
  try {
    const res = await createWorkspaceApi(wsForm.slug.trim(), wsForm.name.trim());
    const list = await listWorkspacesApi();
    syncWorkspaceSelection(list.items || []);
    setCurrentWorkspace(res.workspace.slug);
    toast.success(`工作空间 ${res.workspace.slug} 创建成功`);
    wsOpen.value = false;
    wsForm.slug = '';
    wsForm.name = '';
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '创建工作空间失败');
  } finally {
    wsSaving.value = false;
  }
}

function openMemberModal() {
  selectedMemberUser.value = null;
  memberForm.role = 'developer';
  memberOpen.value = true;
}

async function handleInviteMember() {
  if (!currentWorkspace.value) return;
  if (!selectedMemberUser.value) {
    toast.error('请先输入昵称或用户名搜索，并从搜索列表中选择目标用户');
    return;
  }
  memberSaving.value = true;
  try {
    await upsertWorkspaceMemberApi(currentWorkspace.value, {
      user_id: selectedMemberUser.value.user_id,
      role: memberForm.role,
    });
    toast.success('空间成员权限已更新');
    memberOpen.value = false;
    selectedMemberUser.value = null;
    await loadData();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '添加成员失败');
  } finally {
    memberSaving.value = false;
  }
}

async function handleRemoveMember(m: WorkspaceMemberItem) {
  if (!currentWorkspace.value) return;
  try {
    await removeWorkspaceMemberApi(currentWorkspace.value, m.user_id);
    toast.success(`已将 ${m.display_name || m.username} 移出空间 ${currentWorkspace.value}`);
    await loadData();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '移除成员失败');
  }
}

function openPatModal() {
  createdPlainPAT.value = '';
  patForm.name = '';
  patForm.workspace_slug = '';
  patForm.expires_days = 90;
  patForm.scopes = ['*'];
  patOpen.value = true;
}

function openPatScopeModal(tok: TokenItem) {
  patScopeTarget.value = tok;
  patScopeWorkspace.value = tok.workspace_slug || '';
  patScopeOpen.value = true;
}

async function handleSavePatScope() {
  if (!patScopeTarget.value) return;
  patScopeSaving.value = true;
  try {
    await updateTokenWorkspaceApi(patScopeTarget.value.id, patScopeWorkspace.value);
    toast.success(
      patScopeWorkspace.value
        ? `令牌已限定为空间 ${patScopeWorkspace.value}`
        : '令牌已切换为「全部有权访问的空间」，新建空间与协作应用立即可通过 MCP 操作',
    );
    patScopeOpen.value = false;
    await loadData();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '修改令牌作用空间失败');
  } finally {
    patScopeSaving.value = false;
  }
}

function toggleScope(val: string) {
  if (val === '*') {
    patForm.scopes = ['*'];
    return;
  }
  const filtered = patForm.scopes.filter((s) => s !== '*');
  if (filtered.includes(val)) {
    patForm.scopes = filtered.filter((s) => s !== val);
  } else {
    patForm.scopes = [...filtered, val];
  }
}

async function handleCreatePAT() {
  if (patForm.scopes.length === 0) {
    toast.error('请至少选择一个授权范围');
    return;
  }
  patSaving.value = true;
  try {
    const res = await createTokenApi({
      name: patForm.name.trim(),
      workspace_slug: patForm.workspace_slug || undefined,
      scopes: patForm.scopes,
      expires_days: Number(patForm.expires_days) || 0,
    });
    createdPlainPAT.value = res.plain_token;
    toast.success('个人访问令牌已创建');
    await loadData();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '创建 PAT 失败');
  } finally {
    patSaving.value = false;
  }
}

async function handleRevoke(id: number) {
  try {
    await revokeTokenApi(id);
    toast.success('已吊销该访问令牌');
    await loadData();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '吊销失败');
  }
}

watch(currentWorkspace, () => void loadData());
onMounted(() => void loadData());
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <PageHeader
      v-if="!props.embedded"
      title="空间与访问令牌"
      :subtitle="`当前空间 ${currentWorkspace} · 团队协作角色与面向 AI / CLI 的 PAT 令牌`"
    >
      <template #actions>
        <button type="button" class="deck-btn" :disabled="loading" @click="loadData">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
        <button type="button" class="deck-btn" @click="wsOpen = true">
          <Plus class="w-3.5 h-3.5" />
          新建空间
        </button>
        <button type="button" class="deck-btn deck-btn-primary" @click="openPatModal">
          <KeyRound class="w-3.5 h-3.5" />
          创建 PAT / MCP 令牌
        </button>
      </template>
    </PageHeader>
    <div v-else class="deck-panel px-4 py-3 flex flex-wrap items-center justify-between gap-3">
      <div class="text-xs" style="color: var(--text-muted)">
        当前空间 <strong class="font-mono-num" style="color: var(--text-primary)">{{ currentWorkspace || '-' }}</strong> · 管理团队协作角色与面向 AI / CLI 的 PAT 令牌
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <button type="button" class="deck-btn deck-btn-sm" :disabled="loading" @click="loadData">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
        <button type="button" class="deck-btn deck-btn-sm" @click="wsOpen = true">
          <Plus class="w-3.5 h-3.5" />
          新建空间
        </button>
        <button type="button" class="deck-btn deck-btn-sm deck-btn-primary" @click="openPatModal">
          <KeyRound class="w-3.5 h-3.5" />
          创建 PAT / MCP 令牌
        </button>
      </div>
    </div>

    <!-- 空间成员表 -->
    <div class="deck-panel overflow-hidden">
      <div
        class="px-4 py-3 border-b flex items-center justify-between"
        style="border-color: var(--border-line)"
      >
        <h2 class="text-sm font-semibold">空间成员（{{ currentWorkspace }}）</h2>
        <button
          v-if="canManageCurrentWsMembers"
          type="button"
          class="deck-btn deck-btn-sm"
          @click="openMemberModal"
        >
          <UserPlus class="w-3.5 h-3.5" />
          添加 / 修改成员
        </button>
      </div>
      <EmptyState
        v-if="members.length === 0"
        :title="currentWorkspaceObj?.role === 'app_collaborator' ? '当前仅以单应用协作者身份访问该空间' : '暂无空间成员记录'"
      />
      <div v-else class="deck-table-wrap">
        <table class="deck-table">
          <thead>
            <tr>
              <th>用户名</th>
              <th>昵称</th>
              <th>邮箱</th>
              <th>空间角色</th>
              <th v-if="canManageCurrentWsMembers">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="m in members" :key="m.user_id">
              <td class="font-mono-num font-medium">{{ m.username }}</td>
              <td>{{ m.display_name }}</td>
              <td class="font-mono-num text-xs" style="color: var(--text-muted)">{{ m.email }}</td>
              <td><StatusBadge :value="m.role" /></td>
              <td v-if="canManageCurrentWsMembers">
                <button
                  v-if="m.user_id !== currentWorkspaceObj?.owner_user_id"
                  type="button"
                  class="deck-btn deck-btn-sm deck-btn-danger"
                  @click="handleRemoveMember(m)"
                >
                  <Trash2 class="w-3 h-3" />
                  移除
                </button>
                <span v-else class="text-xs" style="color: var(--text-muted)">原始所有者</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- PAT 个人访问令牌表 -->
    <div class="deck-panel overflow-hidden">
      <div class="px-4 py-3 border-b" style="border-color: var(--border-line)">
        <h2 class="text-sm font-semibold">个人访问令牌（PAT · 供 MCP / CLI 使用）</h2>
      </div>
      <EmptyState
        v-if="tokens.length === 0"
        title="暂未创建任何 PAT 令牌"
        description="创建后可直接生成标准 MCP JSON 配置粘贴至 AI 客户端"
      />
      <div v-else class="deck-table-wrap">
        <table class="deck-table">
          <thead>
            <tr>
              <th>备注名</th>
              <th>令牌前缀</th>
              <th>作用空间</th>
              <th>授权范围</th>
              <th>过期时间</th>
              <th>状态</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="t in tokens" :key="t.id">
              <td class="font-medium">{{ t.name }}</td>
              <td class="font-mono-num text-xs">{{ t.token_prefix }}...</td>
              <td>
                <span
                  v-if="!t.workspace_id"
                  class="inline-flex items-center gap-1 px-2 py-0.5 rounded text-[11px] font-medium"
                  style="background: var(--ok-soft, rgba(16, 185, 129, 0.12)); color: var(--ok)"
                >
                  <Globe class="w-3 h-3" />
                  全部空间
                </span>
                <span
                  v-else
                  class="inline-flex items-center px-2 py-0.5 rounded text-[11px] font-mono-num"
                  style="background: var(--warn-soft, rgba(245, 158, 11, 0.14)); color: var(--warn)"
                  :title="`该令牌被限定仅作用于 ${t.workspace_slug || t.workspace_id}，如需操作新建空间请点击右侧「作用空间」切换为全部空间`"
                >
                  仅限 {{ t.workspace_slug || `#${t.workspace_id}` }}
                </span>
              </td>
              <td>
                <div class="flex flex-wrap gap-1">
                  <span
                    v-for="sc in t.scopes"
                    :key="sc"
                    class="px-1.5 py-0.5 rounded text-[11px] font-mono-num"
                    style="background: var(--bg-subtle); color: var(--text-secondary)"
                  >
                    {{ sc }}
                  </span>
                </div>
              </td>
              <td class="font-mono-num text-xs" style="color: var(--text-muted)">
                {{ t.expires_at ? t.expires_at.slice(0, 10) : '永不过期' }}
              </td>
              <td>
                <StatusBadge :value="t.revoked ? 'revoked' : 'active'" :label="t.revoked ? '已吊销' : '有效'" />
              </td>
              <td>
                <div v-if="!t.revoked" class="flex items-center gap-1.5">
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm"
                    title="调整该令牌可访问的工作空间范围（改后立即生效，无需重新配置 MCP）"
                    @click="openPatScopeModal(t)"
                  >
                    <SlidersHorizontal class="w-3 h-3" />
                    作用空间
                  </button>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm deck-btn-danger"
                    @click="handleRevoke(t.id)"
                  >
                    <Trash2 class="w-3 h-3" />
                    吊销
                  </button>
                </div>
                <span v-else class="text-xs" style="color: var(--text-muted)">-</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- 新建空间弹框 -->
    <BaseModal :open="wsOpen" title="新建工作空间" width="sm" @close="wsOpen = false">
      <div class="flex flex-col gap-3.5">
        <FormField label="空间标识 (slug)" required hint="将用于应用泛域名第二段">
          <input v-model="wsForm.slug" class="deck-input font-mono-num" placeholder="team-ai" />
        </FormField>
        <FormField label="空间名称" required>
          <input v-model="wsForm.name" class="deck-input" placeholder="AI 实验项目组" />
        </FormField>
      </div>
      <template #footer>
        <button type="button" class="deck-btn" @click="wsOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="wsSaving" @click="handleCreateWorkspace">
          {{ wsSaving ? '创建中...' : '创建空间' }}
        </button>
      </template>
    </BaseModal>

    <!-- 邀请成员弹框（先按昵称/用户名/邮箱搜索，再从搜索列表选择） -->
    <BaseModal
      :open="memberOpen"
      title="添加或更新空间成员"
      :subtitle="`为空间 ${currentWorkspace} 搜索并添加协作者`"
      width="md"
      @close="memberOpen = false"
    >
      <div class="flex flex-col gap-4">
        <FormField label="搜索并选择用户" required hint="支持输入昵称、用户名或邮箱搜索，再从结果列表点击选中">
          <UserSearchPicker v-model="selectedMemberUser" :existing-roles="existingMemberRoleMap" />
        </FormField>
        <FormField label="空间角色" required>
          <select v-model="memberForm.role" class="deck-select">
            <option value="developer">开发者 (developer)</option>
            <option value="viewer">只读成员 (viewer)</option>
            <option value="workspace_owner">空间所有者 (workspace_owner)</option>
          </select>
        </FormField>
      </div>
      <template #footer>
        <button type="button" class="deck-btn" @click="memberOpen = false">取消</button>
        <button
          type="button"
          class="deck-btn deck-btn-primary"
          :disabled="memberSaving || !selectedMemberUser"
          @click="handleInviteMember"
        >
          {{ memberSaving ? '保存中...' : '确认添加' }}
        </button>
      </template>
    </BaseModal>

    <!-- 调整已有 PAT 作用空间范围弹框 -->
    <BaseModal
      :open="patScopeOpen"
      title="修改令牌作用空间"
      :subtitle="patScopeTarget ? `令牌 ${patScopeTarget.name} (${patScopeTarget.token_prefix}...) · 修改后立即生效，无需重新配置 MCP` : ''"
      width="sm"
      @close="patScopeOpen = false"
    >
      <div class="flex flex-col gap-3.5">
        <FormField label="作用工作空间范围" hint="选择「全部空间」后，新建的工作空间及单应用协作项目均可通过 MCP 直接操作">
          <select v-model="patScopeWorkspace" class="deck-select">
            <option value="">全部有权访问的工作空间（推荐）</option>
            <option v-for="w in workspaces" :key="w.id" :value="w.slug">
              仅限：{{ w.name }} ({{ w.slug }})
            </option>
          </select>
        </FormField>
      </div>
      <template #footer>
        <button type="button" class="deck-btn" @click="patScopeOpen = false">取消</button>
        <button
          type="button"
          class="deck-btn deck-btn-primary"
          :disabled="patScopeSaving"
          @click="handleSavePatScope"
        >
          {{ patScopeSaving ? '保存中...' : '保存生效' }}
        </button>
      </template>
    </BaseModal>

    <!-- 创建 PAT & MCP 配置弹框 -->
    <BaseModal
      :open="patOpen"
      title="创建个人访问令牌（PAT）"
      subtitle="创建后自动生成 MCP JSON 配置，直接粘贴到 AI 客户端即可联调"
      width="lg"
      @close="patOpen = false"
    >
      <div v-if="createdPlainPAT" class="flex flex-col gap-3.5">
        <p class="text-xs" style="color: var(--ok)">
          令牌创建成功（明文仅展示本次，请妥善保存）：
        </p>
        <CopyBlock label="PAT 令牌明文" :content="createdPlainPAT" />
        <CopyBlock label="标准 MCP 客户端配置（Cursor / Claude / Antigravity 直接粘贴）" :content="mcpConfigSnippet" />
      </div>

      <div v-else class="flex flex-col gap-3.5">
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
          <FormField label="令牌备注名称" required>
            <input v-model="patForm.name" class="deck-input" placeholder="cursor-mcp" />
          </FormField>
          <FormField label="有效天数 (0 表示永不过期)">
            <input v-model.number="patForm.expires_days" type="number" min="0" max="3650" class="deck-input font-mono-num" />
          </FormField>
        </div>

        <FormField label="作用工作空间范围" hint="默认允许访问你名下全部空间（含后续新建空间与单应用协作）；若仅用于单个项目可限定单空间">
          <select v-model="patForm.workspace_slug" class="deck-select">
            <option value="">全部有权访问的工作空间（推荐）</option>
            <option v-for="w in workspaces" :key="w.id" :value="w.slug">
              仅限：{{ w.name }} ({{ w.slug }})
            </option>
          </select>
        </FormField>

        <FormField label="授权范围 (Scopes)" required>
          <div class="flex flex-wrap gap-2 mt-1">
            <button
              v-for="opt in allScopeOptions"
              :key="opt.value"
              type="button"
              class="px-2.5 py-1 rounded border text-xs cursor-pointer transition-colors"
              :style="
                patForm.scopes.includes(opt.value)
                  ? { background: 'var(--accent-soft)', borderColor: 'var(--accent)', color: 'var(--accent)' }
                  : { borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }
              "
              @click="toggleScope(opt.value)"
            >
              {{ opt.label }}
            </button>
            <button
              v-if="isSuperAdmin"
              type="button"
              class="px-2.5 py-1 rounded border text-xs cursor-pointer"
              :style="
                patForm.scopes.includes('admin:write')
                  ? { background: 'var(--accent-soft)', borderColor: 'var(--accent)', color: 'var(--accent)' }
                  : { borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }
              "
              @click="toggleScope('admin:write')"
            >
              平台管理 (admin:write)
            </button>
          </div>
        </FormField>
      </div>

      <template #footer>
        <button type="button" class="deck-btn" @click="patOpen = false">关闭</button>
        <button
          v-if="!createdPlainPAT"
          type="button"
          class="deck-btn deck-btn-primary"
          :disabled="patSaving"
          @click="handleCreatePAT"
        >
          {{ patSaving ? '生成中...' : '生成令牌与 MCP 配置' }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>
