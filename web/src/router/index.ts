import { createRouter, createWebHashHistory } from 'vue-router';
import { useSession } from '@/composables/useSession';
import AppShell from '@/components/layout/AppShell.vue';
import LoginView from '@/views/LoginView.vue';
import DashboardView from '@/views/DashboardView.vue';
import AppsView from '@/views/AppsView.vue';
import AppDetailView from '@/views/AppDetailView.vue';
import NodesView from '@/views/NodesView.vue';
import DataNodeDetailView from '@/views/DataNodeDetailView.vue';
import ComputeNodeDetailView from '@/views/ComputeNodeDetailView.vue';
import ProfileView from '@/views/ProfileView.vue';
import UsersView from '@/views/UsersView.vue';
import GroupsView from '@/views/GroupsView.vue';
import SettingsView from '@/views/SettingsView.vue';
import AuditLogsView from '@/views/AuditLogsView.vue';
import BillingView from '@/views/BillingView.vue';
import AdminBillingView from '@/views/AdminBillingView.vue';
import AlertsView from '@/views/AlertsView.vue';
import AppReleaseEditorView from '@/views/AppReleaseEditorView.vue';

// 统一构造带工作空间（用户名）与应用标识的详情页路径，避免不同用户同名应用 URL 冲突
export function appDetailPath(workspace: string, slug: string): string {
  const ws = workspace.trim();
  const app = slug.trim();
  if (!ws) return `/apps/${encodeURIComponent(app)}`;
  return `/apps/${encodeURIComponent(ws)}/${encodeURIComponent(app)}`;
}

const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    {
      path: '/login',
      name: 'login',
      component: LoginView,
      meta: { public: true },
    },
    {
      path: '/',
      component: AppShell,
      redirect: '/dashboard',
      children: [
        { path: 'dashboard', name: 'dashboard', component: DashboardView },
        { path: 'apps', name: 'apps', component: AppsView },
        { path: 'apps/:workspace/:slug/releases/editor', name: 'app-release-editor', component: AppReleaseEditorView },
        { path: 'apps/:workspace/:slug', name: 'app-detail', component: AppDetailView },
        // 兼容旧版不带工作空间/用户名参数的书签链接，进入时自动补全当前空间并规范化地址栏
        { path: 'apps/:slug/releases/editor', name: 'app-release-editor-legacy', component: AppReleaseEditorView },
        { path: 'apps/:slug', name: 'app-detail-legacy', component: AppDetailView },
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
          path: 'nodes/:tab(compute|pg|redis)?',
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
    { path: '/:pathMatch(.*)*', redirect: '/dashboard' },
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
  // 旧版不带工作空间（用户名）参数的应用 URL 自动重定向至标准 /apps/:workspace/:slug
  if (to.name === 'app-detail-legacy') {
    const ws = String(to.query.workspace || currentWorkspace.value || '').trim();
    const slug = String(to.params.slug || '').trim();
    if (ws && slug) {
      const nextQuery = { ...to.query };
      delete nextQuery.workspace;
      return { name: 'app-detail', params: { workspace: ws, slug }, query: nextQuery, replace: true };
    }
  }
  if (to.name === 'app-release-editor-legacy') {
    const ws = String(to.query.workspace || currentWorkspace.value || '').trim();
    const slug = String(to.params.slug || '').trim();
    if (ws && slug) {
      const nextQuery = { ...to.query };
      delete nextQuery.workspace;
      return { name: 'app-release-editor', params: { workspace: ws, slug }, query: nextQuery, replace: true };
    }
  }
  return true;
});

export default router;
