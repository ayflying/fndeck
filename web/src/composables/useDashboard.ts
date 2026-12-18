import { onUnmounted, ref } from 'vue';
import {
  apiAppDetail,
  apiAppLogs,
  apiListApps,
  apiListNodes,
  apiListWorkspaces,
  apiLogin,
  apiMe,
  getStoredToken,
  setStoredToken,
  type AppDetailRes,
  type AppItem,
  type NodeItem,
  type NodePoolItem,
  type UserProfile,
  type WorkspaceItem,
} from '../api/client';

/**
 * 封装只读状态台所需的认证、节点/应用轮询和日志观测状态。
 */
export function useDashboard() {
  const user = ref<UserProfile | null>(null);
  const workspaces = ref<WorkspaceItem[]>([]);
  const currentWorkspace = ref('');
  const pools = ref<NodePoolItem[]>([]);
  const nodes = ref<NodeItem[]>([]);
  const apps = ref<AppItem[]>([]);
  const selectedApp = ref<AppDetailRes | null>(null);
  const logType = ref<'runtime' | 'build'>('runtime');
  const logLines = ref<string[]>([]);
  const loading = ref(false);
  const errorMsg = ref('');
  const autoRefresh = ref(true);

  let timer: number | undefined;

  async function refreshAll() {
    if (!currentWorkspace.value) return;
    loading.value = true;
    errorMsg.value = '';
    try {
      const [nodeRes, appRes] = await Promise.all([
        apiListNodes(currentWorkspace.value),
        apiListApps(currentWorkspace.value),
      ]);
      pools.value = nodeRes.pools;
      nodes.value = nodeRes.nodes;
      apps.value = appRes.items;
      if (selectedApp.value) {
        await inspectApp(selectedApp.value.app.slug);
      }
    } catch (err) {
      errorMsg.value = err instanceof Error ? err.message : String(err);
    } finally {
      loading.value = false;
    }
  }

  async function initSession() {
    if (!getStoredToken()) return;
    try {
      const me = await apiMe();
      user.value = me.user;
      const wsRes = await apiListWorkspaces();
      workspaces.value = wsRes.items;
      if (wsRes.items.length > 0 && !currentWorkspace.value) {
        currentWorkspace.value = wsRes.items[0].slug;
      }
      await refreshAll();
      startPolling();
    } catch {
      logout();
    }
  }

  async function login(account: string, password: string) {
    errorMsg.value = '';
    loading.value = true;
    try {
      const res = await apiLogin(account, password);
      setStoredToken(res.access_token);
      await initSession();
    } catch (err) {
      errorMsg.value = err instanceof Error ? err.message : String(err);
    } finally {
      loading.value = false;
    }
  }

  function logout() {
    stopPolling();
    setStoredToken('');
    user.value = null;
    workspaces.value = [];
    currentWorkspace.value = '';
    pools.value = [];
    nodes.value = [];
    apps.value = [];
    selectedApp.value = null;
    logLines.value = [];
  }

  async function selectWorkspace(slug: string) {
    currentWorkspace.value = slug;
    selectedApp.value = null;
    logLines.value = [];
    await refreshAll();
  }

  async function inspectApp(appSlug: string) {
    if (!currentWorkspace.value) return;
    try {
      const [detail, logs] = await Promise.all([
        apiAppDetail(currentWorkspace.value, appSlug),
        apiAppLogs(currentWorkspace.value, appSlug, logType.value),
      ]);
      selectedApp.value = detail;
      logLines.value = logs.lines;
    } catch (err) {
      errorMsg.value = err instanceof Error ? err.message : String(err);
    }
  }

  async function switchLogType(nextType: 'runtime' | 'build') {
    logType.value = nextType;
    if (selectedApp.value) {
      await inspectApp(selectedApp.value.app.slug);
    }
  }

  function startPolling() {
    stopPolling();
    timer = window.setInterval(() => {
      if (autoRefresh.value && user.value) {
        void refreshAll();
      }
    }, 8000);
  }

  function stopPolling() {
    if (timer !== undefined) {
      clearInterval(timer);
      timer = undefined;
    }
  }

  onUnmounted(stopPolling);

  return {
    user,
    workspaces,
    currentWorkspace,
    pools,
    nodes,
    apps,
    selectedApp,
    logType,
    logLines,
    loading,
    errorMsg,
    autoRefresh,
    initSession,
    login,
    logout,
    refreshAll,
    selectWorkspace,
    inspectApp,
    switchLogType,
  };
}
