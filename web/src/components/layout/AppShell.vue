<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import {
  Activity,
  Bell,
  BookOpen,
  Box,
  Coins,
  FileClock,
  LogOut,
  Menu,
  Moon,
  Server,
  Settings,
  Shield,
  Sun,
  Users,
  Wallet,
  X,
} from 'lucide-vue-next';
import { useSession } from '@/composables/useSession';
import ToastHost from '@/components/ui/ToastHost.vue';

const route = useRoute();
const router = useRouter();
const {
  user,
  workspaces,
  currentWorkspace,
  health,
  darkMode,
  isSuperAdmin,
  toggleTheme,
  setCurrentWorkspace,
  logout,
} = useSession();

const mainNav = [
  { name: 'dashboard', path: '/dashboard', label: '控制台', icon: Activity },
  { name: 'apps', path: '/apps', label: '应用管理', icon: Box },
  { name: 'billing', path: '/billing', label: '账单明细', icon: Wallet },
  { name: 'alerts', path: '/alerts', label: '告警通知', icon: Bell },
];

const adminNav = [
  { name: 'nodes', path: '/nodes', label: '节点与池', icon: Server },
  { name: 'admin-billing', path: '/admin/billing', label: '计费管理', icon: Coins },
  { name: 'admin-users', path: '/admin/users', label: '用户管理', icon: Users },
  { name: 'admin-groups', path: '/admin/groups', label: '用户组管理', icon: Shield },
  { name: 'admin-audit-logs', path: '/admin/audit-logs', label: '审计日志', icon: FileClock },
  { name: 'admin-settings', path: '/admin/settings', label: '系统管理', icon: Settings },
];

const menuOpen = ref(false);
const avatarLoadFailed = ref(false);
watch(() => user.value?.avatar_url, () => {
  avatarLoadFailed.value = false;
});
// 路由变化时（含浏览器前进/后退）自动收起移动端菜单
watch(() => route.fullPath, () => {
  menuOpen.value = false;
});
const groups = computed(() => [
  { title: '工作空间', items: mainNav },
  ...(isSuperAdmin.value ? [{ title: '平台管理', items: adminNav }] : []),
]);

const activeTopPath = computed(() => {
  if (route.path.startsWith('/apps')) return '/apps';
  if (route.path.startsWith('/nodes')) return '/nodes';
  return route.path;
});

function handleWorkspaceChange(ev: Event) {
  const val = (ev.target as HTMLSelectElement).value;
  setCurrentWorkspace(val);
  // 若当前正停留在某个工作空间的应用详情或代码编辑页，切换空间后回到应用列表避免跨空间同名错位
  if (
    route.name === 'app-detail' ||
    route.name === 'app-detail-legacy' ||
    route.name === 'app-detail-legacy-short' ||
    route.name === 'app-release-editor' ||
    route.name === 'app-release-editor-legacy' ||
    route.name === 'app-release-editor-legacy-short'
  ) {
    void router.push('/apps');
  }
}

function handleLogout() {
  logout();
  void router.push('/login');
}
</script>

<template>
  <div class="w-full min-h-screen flex flex-col xl:flex-row" @keydown.esc="menuOpen = false">
    <aside
      class="shell-sidebar xl:fixed xl:inset-y-0 xl:left-0 xl:z-30 xl:w-56 shrink-0 flex flex-col justify-between xl:h-dvh select-none"
      style="background: var(--bg-sidebar); color: #e2e8f0"
    >
      <div class="flex flex-col min-h-0 overflow-y-auto">
        <div class="flex items-center justify-between px-4 lg:px-5 h-14 lg:h-16 border-b border-white/10 shrink-0">
          <RouterLink
            to="/"
            class="flex items-center gap-2.5"
            @click="menuOpen = false"
          >
            <svg viewBox="0 0 64 64" class="size-9 shrink-0" fill="none" aria-hidden="true">
              <rect width="64" height="64" rx="14" fill="#0F172A" stroke="#38BDF8" stroke-opacity="0.4" stroke-width="2" />
              <path d="M32 37L49 45L32 53L15 45Z" fill="#4F46E5" fill-opacity="0.75" />
              <path d="M32 29L50 37L32 45L14 37Z" fill="#06B6D4" fill-opacity="0.85" />
              <path d="M32 21L49 29L32 37L15 29Z" fill="#38BDF8" fill-opacity="0.25" stroke="#67E8F9" stroke-width="1.5" />
              <path d="M34 11L25 24H31L29 34L39 20H32.5L34 11Z" fill="#FFFFFF" />
            </svg>
            <div class="leading-tight">
              <div class="font-bold text-lg tracking-tight text-white">fndeck</div>
              <div class="text-[11px] text-slate-400">云函数控制台</div>
            </div>
          </RouterLink>

          <button type="button" class="xl:hidden cursor-pointer p-2" :aria-expanded="menuOpen"
            aria-controls="shell-nav" :aria-label="menuOpen ? '收起菜单' : '展开菜单'" @click="menuOpen = !menuOpen">
            <X v-if="menuOpen" /><Menu v-else />
          </button>
        </div>

        <div id="shell-nav" class="xl:block px-3 pb-4" :class="{ hidden: !menuOpen }">
          <nav v-for="group in groups" :key="group.title" :aria-label="group.title"
            class="grid grid-cols-2 xl:grid-cols-1 gap-1 pt-4 xl:pt-6">
            <div class="col-span-full px-3 mb-1 text-[12px] font-medium text-slate-400">{{ group.title }}</div>
            <RouterLink
              v-for="item in group.items"
              :key="item.path"
              :to="item.path"
              class="shell-link flex items-center gap-3 px-3 py-2.5 rounded-lg text-sm font-medium transition-colors"
              :class="{ selected: activeTopPath === item.path }"
              @click="menuOpen = false"
            >
              <component :is="item.icon" class="size-[18px] shrink-0" />
              <span>{{ item.label }}</span>
            </RouterLink>
          </nav>
        </div>
      </div>

      <!-- 底部当前用户信息（点击进入用户设置：个人资料 / 空间与令牌）与退出 -->
      <div class="shell-user p-3 border-t border-white/10 xl:flex items-center gap-2 shrink-0" :class="menuOpen ? 'flex' : 'hidden'">
        <RouterLink
          to="/profile"
          class="flex items-center gap-3 min-w-0 flex-1 rounded-lg px-2 py-1.5 transition-colors hover:bg-slate-800/80"
          :class="{ 'bg-slate-800/90': route.path.startsWith('/profile') }"
          title="点击进入用户设置（修改资料、头像、空间与令牌）"
          @click="menuOpen = false"
        >
          <img
            v-if="user?.avatar_url && !avatarLoadFailed"
            :src="user.avatar_url"
            :alt="user?.display_name || user?.username || '用户头像'"
            referrerpolicy="no-referrer"
            class="size-9 rounded-full object-cover shrink-0 bg-slate-800"
            @error="avatarLoadFailed = true"
          />
          <span
            v-else
            aria-hidden="true"
            class="size-9 grid place-items-center rounded-full bg-blue-400/20 text-blue-100 font-semibold shrink-0"
          >{{ (user?.display_name || user?.username || '').slice(0, 1) }}</span>
          <div class="min-w-0 flex-1">
            <div class="text-sm font-medium text-slate-100 truncate">
              {{ user?.display_name || user?.username }}
            </div>
            <div class="text-[12px] text-slate-400 truncate">
              {{ isSuperAdmin ? '超级管理员' : '普通用户' }} · 用户设置
            </div>
          </div>
        </RouterLink>
        <button
          type="button"
          class="p-1.5 rounded hover:bg-slate-800 text-slate-400 hover:text-slate-100 cursor-pointer shrink-0"
          title="退出登录"
          @click="handleLogout"
        >
          <LogOut class="w-4 h-4" />
        </button>
      </div>
    </aside>

    <!-- 右侧全屏流式主工作区（零 max-width 限制） -->
    <div class="flex-1 min-w-0 flex flex-col xl:pl-56">
      <!-- 顶部工作空间选择与系统遥测状态带 -->
      <header
        class="shell-header min-h-14 lg:min-h-16 shrink-0 px-3 sm:px-6 lg:px-7 py-2 sm:py-0 flex items-center justify-between gap-2 border-b sticky top-0 z-20"
        style="background: var(--bg-surface); border-color: var(--border-line)"
      >
        <label class="flex items-center gap-2 sm:gap-3 min-w-0 flex-1 sm:flex-none">
          <span class="hidden sm:inline text-xs shrink-0" style="color: var(--text-muted)">当前空间</span>
          <select
            class="deck-select w-full max-w-xs sm:!w-auto !py-1.5 font-medium truncate"
            aria-label="当前空间"
            :value="currentWorkspace"
            @change="handleWorkspaceChange"
          >
            <option v-for="ws in workspaces" :key="ws.id" :value="ws.slug">
              {{ ws.name }} ({{ ws.slug }}){{ ws.role === 'app_collaborator' ? ' · 应用协作' : '' }}
            </option>
          </select>
        </label>

        <div class="shell-header-actions flex items-center gap-2 shrink-0 ml-auto">
          <div
            v-if="health"
            class="hidden md:flex items-center gap-2 mr-2 text-xs"
            :title="`运行模式：${health.hub_mode} · 缓存：${health.kv_backend} · 存储：${health.artifact_backend} · OTLP：${health.otlp_enabled ? '开启' : '关闭'}`"
          >
            <span class="inline-flex items-center gap-2" :style="{ color: health.status === 'ok' ? 'var(--ok)' : 'var(--warn)' }">
              <span class="size-2 rounded-full bg-current" />
              {{ health.status === 'ok' ? '控制台在线' : '控制台状态异常' }}
            </span>
            <span style="color: var(--text-muted)">v{{ health.version }}</span>
          </div>

          <a
            v-if="isSuperAdmin"
            href="/swagger"
            target="_blank"
            rel="noreferrer"
            class="deck-btn deck-btn-sm"
            aria-label="API 文档"
          >
            <BookOpen class="size-4" /><span class="hidden sm:inline">API 文档</span>
          </a>

          <button
            type="button"
            class="deck-btn deck-btn-sm !px-2"
            :title="darkMode ? '切换至浅色模式' : '切换至深色模式'"
            @click="toggleTheme"
          >
            <Sun v-if="darkMode" class="w-3.5 h-3.5" />
            <Moon v-else class="w-3.5 h-3.5" />
          </button>
        </div>
      </header>

      <!-- 全屏内容区：直接占满剩余全部宽与高 -->
      <main class="w-full flex-1 p-3 sm:p-6 lg:px-7">
        <RouterView />
      </main>
    </div>

    <ToastHost />
  </div>
</template>

<style scoped>
.shell-link { color: #cbd5e1; }
.shell-link:hover { color: white; background: var(--bg-sidebar-hover); }
.shell-link.selected {
  background: var(--bg-sidebar-active);
  color: white;
  box-shadow: inset 3px 0 #73b5ff;
}
.shell-link.selected :deep(svg) { color: #94c9ff; }
aside :focus-visible { outline-color: #94c9ff; }
.shell-sidebar { min-height: 0; }
.shell-user { margin-top: auto; }
@media (min-width: 1280px) {
  .shell-sidebar { min-height: 100dvh; }
}
</style>
