import { computed, ref } from 'vue';
import type { HealthInfo, UserInfo, WorkspaceItem } from '@/types/api';
import { listWorkspacesApi } from '@/api/access';
import {
  casdoorCallbackApi,
  fetchHealth,
  fetchMeApi,
  loginApi,
  registerApi,
} from '@/api/auth';
import { getAuthToken, setAuthToken } from '@/api/http';

const WS_STORAGE_KEY = 'fndeck_active_ws';
const THEME_STORAGE_KEY = 'fndeck_theme';

const user = ref<UserInfo | null>(null);
const workspaces = ref<WorkspaceItem[]>([]);
const currentWorkspace = ref<string>(localStorage.getItem(WS_STORAGE_KEY) || '');
const health = ref<HealthInfo | null>(null);
const initialized = ref(false);
const darkMode = ref<boolean>(localStorage.getItem(THEME_STORAGE_KEY) === 'dark');

function applyThemeClass(isDark: boolean) {
  document.documentElement.classList.toggle('dark', isDark);
}
applyThemeClass(darkMode.value);

export function useSession() {
  const isSuperAdmin = computed(() => user.value?.system_role === 'super_admin');

  function toggleTheme() {
    darkMode.value = !darkMode.value;
    localStorage.setItem(THEME_STORAGE_KEY, darkMode.value ? 'dark' : 'light');
    applyThemeClass(darkMode.value);
  }

  function setCurrentWorkspace(slug: string) {
    currentWorkspace.value = slug;
    localStorage.setItem(WS_STORAGE_KEY, slug);
  }

  async function refreshHealth() {
    try {
      health.value = await fetchHealth();
    } catch {
      // 忽略探活短暂异常
    }
  }

  function syncWorkspaceSelection(list: WorkspaceItem[]) {
    workspaces.value = list;
    if (list.length === 0) {
      setCurrentWorkspace('');
      return;
    }
    const exists = list.some((w) => w.slug === currentWorkspace.value);
    if (!exists) {
      setCurrentWorkspace(list[0].slug);
    }
  }

  async function refreshWorkspaces() {
    try {
      const res = await listWorkspacesApi();
      syncWorkspaceSelection(res.items || []);
    } catch {
      syncWorkspaceSelection([]);
    }
  }

  async function initSession() {
    await refreshHealth();
    if (!getAuthToken()) {
      initialized.value = true;
      return;
    }
    try {
      const me = await fetchMeApi();
      user.value = me.user;
      if (Array.isArray(me.workspaces) && me.workspaces.length > 0) {
        syncWorkspaceSelection(me.workspaces);
      } else {
        await refreshWorkspaces();
      }
    } catch {
      user.value = null;
      workspaces.value = [];
      setAuthToken('');
    } finally {
      initialized.value = true;
    }
  }

  async function applyAuthResult(res: {
    access_token: string;
    user: UserInfo;
    workspaces?: WorkspaceItem[];
  }) {
    setAuthToken(res.access_token);
    user.value = res.user;
    if (Array.isArray(res.workspaces) && res.workspaces.length > 0) {
      syncWorkspaceSelection(res.workspaces);
    } else {
      await refreshWorkspaces();
    }
    await refreshHealth();
  }

  async function login(account: string, password: string) {
    const res = await loginApi(account, password);
    await applyAuthResult(res);
  }

  async function register(payload: {
    username: string;
    email: string;
    password: string;
    display_name?: string;
  }) {
    const res = await registerApi(payload);
    await applyAuthResult(res);
  }

  async function loginWithCasdoor(code: string, state: string, redirectUri?: string) {
    const res = await casdoorCallbackApi({
      code,
      state,
      redirect_uri: redirectUri,
    });
    await applyAuthResult(res);
  }

  function updateUser(nextUser: UserInfo, nextToken?: string) {
    user.value = { ...nextUser };
    if (nextToken) {
      setAuthToken(nextToken);
    }
  }

  function logout() {
    setAuthToken('');
    user.value = null;
    workspaces.value = [];
  }

  return {
    user,
    workspaces,
    currentWorkspace,
    health,
    initialized,
    darkMode,
    isSuperAdmin,
    toggleTheme,
    setCurrentWorkspace,
    refreshHealth,
    refreshWorkspaces,
    initSession,
    login,
    register,
    loginWithCasdoor,
    updateUser,
    logout,
    syncWorkspaceSelection,
  };
}
