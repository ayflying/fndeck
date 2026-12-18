<script setup lang="ts">
import { computed } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import {
  Activity,
  Box,
  FileClock,
  KeyRound,
  LogOut,
  Moon,
  Server,
  Settings,
  Shield,
  Sun,
  Users,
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
  { name: 'dashboard', path: '/dashboard', label: '仪表盘', icon: Activity },
  { name: 'apps', path: '/apps', label: '应用管理', icon: Box },
  { name: 'nodes', path: '/nodes', label: '节点与池', icon: Server },
  { name: 'access', path: '/access', label: '空间与令牌', icon: KeyRound },
];

const adminNav = [
  { name: 'admin-users', path: '/admin/users', label: '用户管理', icon: Users },
  { name: 'admin-groups', path: '/admin/groups', label: '用户组管理', icon: Shield },
  { name: 'admin-audit-logs', path: '/admin/audit-logs', label: '审计日志', icon: FileClock },
  { name: 'admin-settings', path: '/admin/settings', label: '系统管理', icon: Settings },
];

const activeTopPath = computed(() => {
  if (route.path.startsWith('/apps')) return '/apps';
  return route.path;
});

function handleWorkspaceChange(ev: Event) {
  const val = (ev.target as HTMLSelectElement).value;
  setCurrentWorkspace(val);
}

function handleLogout() {
  logout();
  void router.push('/login');
}
</script>

<template>
  <div class="w-full min-h-screen flex" style="background: var(--bg-canvas)">
    <!-- 左侧固定深海控制锚点（220px） -->
    <aside
      class="w-[220px] shrink-0 flex flex-col justify-between sticky top-0 h-screen select-none border-r border-slate-800/80"
      style="background: var(--bg-sidebar); color: #e2e8f0"
    >
      <div class="flex flex-col min-h-0 overflow-y-auto">
        <!-- 品牌标识（复刻 assets/logo.svg 三层甲板与闪电） -->
        <RouterLink
          to="/dashboard"
          class="flex items-center gap-2.5 px-4 h-14 border-b border-slate-800/80 shrink-0"
        >
          <svg viewBox="0 0 64 64" class="w-7 h-7 shrink-0" fill="none">
            <rect width="64" height="64" rx="14" fill="#0F172A" stroke="#38BDF8" stroke-opacity="0.4" stroke-width="2" />
            <path d="M32 37L49 45L32 53L15 45Z" fill="#4F46E5" fill-opacity="0.75" />
            <path d="M32 29L50 37L32 45L14 37Z" fill="#06B6D4" fill-opacity="0.85" />
            <path d="M32 21L49 29L32 37L15 29Z" fill="#38BDF8" fill-opacity="0.25" stroke="#67E8F9" stroke-width="1.5" />
            <path d="M34 11L25 24H31L29 34L39 20H32.5L34 11Z" fill="#FFFFFF" />
          </svg>
          <div class="leading-tight">
            <div class="font-semibold text-[15px] tracking-tight text-white">fndeck</div>
            <div class="text-[10px] text-slate-400">异构云函数控制甲板</div>
          </div>
        </RouterLink>

        <!-- 主业务导航 -->
        <nav class="p-2.5 flex flex-col gap-0.5">
          <RouterLink
            v-for="item in mainNav"
            :key="item.path"
            :to="item.path"
            class="flex items-center gap-2.5 px-3 py-2 rounded-md text-[13px] font-medium transition-colors"
            :style="
              activeTopPath === item.path
                ? { background: 'var(--bg-sidebar-active)', color: '#38bdf8' }
                : { color: '#cbd5e1' }
            "
          >
            <component :is="item.icon" class="w-4 h-4 shrink-0" />
            <span>{{ item.label }}</span>
          </RouterLink>
        </nav>

        <!-- 平台管理分组（仅 super_admin 可见） -->
        <div v-if="isSuperAdmin" class="px-2.5 pt-2 pb-4 border-t border-slate-800/80 mt-1">
          <div class="px-3 py-1.5 text-[11px] font-medium text-slate-500">平台管理</div>
          <div class="flex flex-col gap-0.5">
            <RouterLink
              v-for="item in adminNav"
              :key="item.path"
              :to="item.path"
              class="flex items-center gap-2.5 px-3 py-2 rounded-md text-[13px] font-medium transition-colors"
              :style="
                activeTopPath === item.path
                  ? { background: 'var(--bg-sidebar-active)', color: '#38bdf8' }
                  : { color: '#cbd5e1' }
              "
            >
              <component :is="item.icon" class="w-4 h-4 shrink-0" />
              <span>{{ item.label }}</span>
            </RouterLink>
          </div>
        </div>
      </div>

      <!-- 底部当前用户信息与退出 -->
      <div class="p-3 border-t border-slate-800/80 flex items-center justify-between gap-2 shrink-0">
        <div class="min-w-0">
          <div class="text-xs font-medium text-slate-100 truncate">
            {{ user?.display_name || user?.username }}
          </div>
          <div class="text-[11px] text-slate-400 truncate">
            {{ isSuperAdmin ? '超级管理员' : '普通用户' }}
          </div>
        </div>
        <button
          type="button"
          class="p-1.5 rounded hover:bg-slate-800 text-slate-400 hover:text-slate-100 cursor-pointer"
          title="退出登录"
          @click="handleLogout"
        >
          <LogOut class="w-4 h-4" />
        </button>
      </div>
    </aside>

    <!-- 右侧全屏流式主工作区（零 max-width 限制） -->
    <div class="flex-1 min-w-0 flex flex-col">
      <!-- 顶部工作空间选择与系统遥测状态带 -->
      <header
        class="h-14 shrink-0 px-5 flex items-center justify-between gap-4 border-b sticky top-0 z-20"
        style="background: var(--bg-surface); border-color: var(--border-line)"
      >
        <div class="flex items-center gap-3 min-w-0">
          <span class="text-xs shrink-0" style="color: var(--text-muted)">当前空间</span>
          <select
            class="deck-select !w-auto min-w-[180px] !py-1.5"
            :value="currentWorkspace"
            @change="handleWorkspaceChange"
          >
            <option v-for="ws in workspaces" :key="ws.id" :value="ws.slug">
              {{ ws.name }} ({{ ws.slug }})
            </option>
          </select>
        </div>

        <div class="flex items-center gap-2.5 flex-wrap justify-end">
          <div
            v-if="health"
            class="hidden md:flex items-center gap-2 px-2.5 py-1 rounded border text-[11px] font-mono-num"
            style="background: var(--bg-subtle); border-color: var(--border-line); color: var(--text-secondary)"
          >
            <span class="inline-flex items-center gap-1" style="color: var(--ok)">
              <span class="w-1.5 h-1.5 rounded-full" style="background: var(--ok)" />
              v{{ health.version }}
            </span>
            <span class="opacity-40">|</span>
            <span>{{ health.hub_mode }}</span>
            <span class="opacity-40">|</span>
            <span>KV:{{ health.kv_backend }}</span>
            <span class="opacity-40">|</span>
            <span>S3:{{ health.artifact_backend }}</span>
            <span class="opacity-40">|</span>
            <span>OTLP:{{ health.otlp_enabled ? '开' : '关' }}</span>
          </div>

          <a
            href="/swagger"
            target="_blank"
            rel="noreferrer"
            class="deck-btn deck-btn-sm"
          >
            API 文档
          </a>

          <button
            type="button"
            class="deck-btn deck-btn-sm !px-2"
            :title="darkMode ? '切换亮色工程画布' : '切换暗夜甲板'"
            @click="toggleTheme"
          >
            <Sun v-if="darkMode" class="w-3.5 h-3.5" />
            <Moon v-else class="w-3.5 h-3.5" />
          </button>
        </div>
      </header>

      <!-- 全屏内容区：直接占满剩余全部宽与高 -->
      <main class="w-full flex-1 p-5">
        <RouterView />
      </main>
    </div>

    <ToastHost />
  </div>
</template>
