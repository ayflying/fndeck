import { createRouter, createWebHashHistory } from 'vue-router';
import { useSession } from '@/composables/useSession';
import AppShell from '@/components/layout/AppShell.vue';
import LoginView from '@/views/LoginView.vue';
import DashboardView from '@/views/DashboardView.vue';
import AppsView from '@/views/AppsView.vue';
import AppCreateView from '@/views/AppCreateView.vue';
import AppDetailView from '@/views/AppDetailView.vue';
import NodesView from '@/views/NodesView.vue';
import DataNodeDetailView from '@/views/DataNodeDetailView.vue';
import ComputeNodeDetailView from '@/views/ComputeNodeDetailView.vue';
import EdgeGatewayDetailView from '@/views/EdgeGatewayDetailView.vue';
import HubNodeDetailView from '@/views/HubNodeDetailView.vue';
import ProfileView from '@/views/ProfileView.vue';
import UsersView from '@/views/UsersView.vue';
import GroupsView from '@/views/GroupsView.vue';
import SettingsView from '@/views/SettingsView.vue';
import AuditLogsView from '@/views/AuditLogsView.vue';
import BillingView from '@/views/BillingView.vue';
import AdminBillingView from '@/views/AdminBillingView.vue';
import AlertsView from '@/views/AlertsView.vue';
import AppReleaseEditorView from '@/views/AppReleaseEditorView.vue';
import HomeView from '@/views/HomeView.vue';
import DocsView from '@/views/DocsView.vue';

export const APP_DETAIL_TABS = [
  'overview',
  'releases',
  'static',
  'files',
  'env',
  'domains',
  'crons',
  'logs',
  'kv',
  'sql',
  'members',
] as const;

export type AppDetailTabKey = (typeof APP_DETAIL_TABS)[number];

export function isAppDetailTab(raw: unknown): raw is AppDetailTabKey {
  return typeof raw === 'string' && (APP_DETAIL_TABS as readonly string[]).includes(raw);
}

// 统一按应用唯一 ID 与可选菜单 Tab 构造应用详情路径（如 /apps/12/static），刷新时可直接保留当前菜单页
export function appDetailPath(appId: number | string, tab?: AppDetailTabKey): string {
  const id = encodeURIComponent(String(appId).trim());
  if (tab && tab !== 'overview') {
    return `/apps/${id}/${tab}`;
  }
  return `/apps/${id}`;
}

// 统一按应用唯一 ID 构造代码发版工作区路径
export function appEditorPath(appId: number | string): string {
  return `/apps/${encodeURIComponent(String(appId).trim())}/releases/editor`;
}

// 兼容历史仅持有 workspace 与 slug 的跳转链接（如网关流量排行），进入后会自动解析并规范化为 /apps/:id
export function appLegacyDetailPath(workspace: string, slug: string): string {
  const ws = workspace.trim();
  const app = slug.trim();
  if (!ws) return `/apps/${encodeURIComponent(app)}`;
  return `/apps/${encodeURIComponent(ws)}/${encodeURIComponent(app)}`;
}

// 统一构造 Hub 控制面节点详情路径（使用 query 传递含协议/端口的实例 ID，避免反向代理折行或编码歧义）
export function hubNodeDetailPath(hubId: string): string {
  return `/nodes/hub/detail?id=${encodeURIComponent(hubId.trim())}`;
}

const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    { path: '/', name: 'home', component: HomeView, meta: { public: true } },
    { path: '/docs/:section?', name: 'docs', component: DocsView, meta: { public: true } },
    {
      path: '/login',
      name: 'login',
      component: LoginView,
      meta: { public: true },
    },
    {
      path: '/',
      component: AppShell,
      children: [
        { path: 'dashboard', name: 'dashboard', component: DashboardView },
        { path: 'apps', name: 'apps', component: AppsView },
        { path: 'apps/create', name: 'app-create', component: AppCreateView },
        { path: 'apps/:id(\\d+)/releases/editor', name: 'app-release-editor', component: AppReleaseEditorView },
        {
          path: 'apps/:id(\\d+)/:tab(overview|releases|static|files|env|domains|crons|logs|kv|sql|members)?',
          name: 'app-detail',
          component: AppDetailView,
        },
        // 兼容旧版 /apps/:workspace/:slug 与 /apps/:slug 书签链接，进入后自动解析并规范化至 /apps/:id
        { path: 'apps/:workspace/:slug/releases/editor', name: 'app-release-editor-legacy', component: AppReleaseEditorView },
        { path: 'apps/:workspace/:slug', name: 'app-detail-legacy', component: AppDetailView },
        { path: 'apps/:slug/releases/editor', name: 'app-release-editor-legacy-short', component: AppReleaseEditorView },
        { path: 'apps/:slug', name: 'app-detail-legacy-short', component: AppDetailView },
        {
          path: 'nodes/hub/detail',
          name: 'hub-node-detail',
          component: HubNodeDetailView,
          meta: { superAdmin: true },
        },
        {
          path: 'nodes/gateway/:id(\\d+)',
          name: 'edge-gateway-detail',
          component: EdgeGatewayDetailView,
          meta: { superAdmin: true },
        },
        {
          path: 'nodes/compute/:id(\\d+)',
          name: 'compute-node-detail',
          component: ComputeNodeDetailView,
          meta: { superAdmin: true },
        },
        {
          path: 'nodes/:engine(pg|redis)/:id(\\d+)',
          name: 'data-node-detail',
          component: DataNodeDetailView,
          meta: { superAdmin: true },
        },
        {
          path: 'nodes/:tab(hub|compute|gateway|pg|redis)?',
          name: 'nodes',
          component: NodesView,
          meta: { superAdmin: true },
        },
        { path: 'profile', name: 'profile', component: ProfileView },
        // 兼容旧版 /access 链接，统一收敛至用户设置「空间与令牌」导航
        { path: 'access', name: 'access', redirect: { name: 'profile', query: { tab: 'access' } } },
        { path: 'billing', name: 'billing', component: BillingView },
        { path: 'alerts', name: 'alerts', component: AlertsView },
        {
          path: 'admin/billing',
          name: 'admin-billing',
          component: AdminBillingView,
          meta: { superAdmin: true },
        },
        {
          path: 'admin/users',
          name: 'admin-users',
          component: UsersView,
          meta: { superAdmin: true },
        },
        {
          path: 'admin/groups',
          name: 'admin-groups',
          component: GroupsView,
          meta: { superAdmin: true },
        },
        {
          path: 'admin/settings',
          name: 'admin-settings',
          component: SettingsView,
          meta: { superAdmin: true },
        },
        {
          path: 'admin/audit-logs',
          name: 'admin-audit-logs',
          component: AuditLogsView,
          meta: { superAdmin: true },
        },
      ],
    },
    { path: '/:pathMatch(.*)*', redirect: '/' },
  ],
});

router.beforeEach(async (to) => {
  const { user, initialized, isSuperAdmin, currentWorkspace, initSession } = useSession();
  if (!initialized.value) {
    await initSession();
  }
  // Casdoor OAuth2 回调落地在站点根路径（?code=...&state=...）时，优先交由登录页完成换取令牌
  const searchParams = new URLSearchParams(window.location.search);
  const hasOAuthCallback = searchParams.has('code') && searchParams.has('state');
  if (hasOAuthCallback && to.path !== '/login') {
    return '/login';
  }
  if (to.meta.public) {
    if (user.value && to.path === '/login' && !hasOAuthCallback) {
      return '/dashboard';
    }
    return true;
  }
  if (!user.value) {
    return '/login';
  }
  if (to.meta.superAdmin && !isSuperAdmin.value) {
    return '/dashboard';
  }
  // 兼容极早期不带工作空间参数的短链接，先补齐当前空间交由组件解析应用 ID 后再规范化到 /apps/:id
  if (to.name === 'app-detail-legacy-short') {
    const ws = String(to.query.workspace || currentWorkspace.value || '').trim();
    const slug = String(to.params.slug || '').trim();
    if (ws && slug) {
      const nextQuery = { ...to.query };
      delete nextQuery.workspace;
      return { name: 'app-detail-legacy', params: { workspace: ws, slug }, query: nextQuery, replace: true };
    }
  }
  if (to.name === 'app-release-editor-legacy-short') {
    const ws = String(to.query.workspace || currentWorkspace.value || '').trim();
    const slug = String(to.params.slug || '').trim();
    if (ws && slug) {
      const nextQuery = { ...to.query };
      delete nextQuery.workspace;
      return { name: 'app-release-editor-legacy', params: { workspace: ws, slug }, query: nextQuery, replace: true };
    }
  }
  return true;
});

export default router;
