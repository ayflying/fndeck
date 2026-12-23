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
import AccessView from '@/views/AccessView.vue';
import UsersView from '@/views/UsersView.vue';
import GroupsView from '@/views/GroupsView.vue';
import SettingsView from '@/views/SettingsView.vue';
import AuditLogsView from '@/views/AuditLogsView.vue';
import BillingView from '@/views/BillingView.vue';
import AdminBillingView from '@/views/AdminBillingView.vue';
import AlertsView from '@/views/AlertsView.vue';
import AppReleaseEditorView from '@/views/AppReleaseEditorView.vue';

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
        { path: 'apps/:slug', name: 'app-detail', component: AppDetailView },
        { path: 'apps/:slug/releases/editor', name: 'app-release-editor', component: AppReleaseEditorView },
        { path: 'nodes/compute/:id(\\d+)', name: 'compute-node-detail', component: ComputeNodeDetailView },
        { path: 'nodes/:engine(pg|redis)/:id(\\d+)', name: 'data-node-detail', component: DataNodeDetailView },
        { path: 'nodes/:tab(compute|pg|redis)?', name: 'nodes', component: NodesView },
        { path: 'access', name: 'access', component: AccessView },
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
  const { user, initialized, isSuperAdmin, initSession } = useSession();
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
  return true;
});

export default router;
