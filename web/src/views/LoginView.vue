<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { KeyRound } from 'lucide-vue-next';
import { fetchAuthConfigApi, getCasdoorAuthorizeApi } from '@/api/auth';
import type { AuthPublicConfig } from '@/types/api';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';
import FormField from '@/components/ui/FormField.vue';
import ToastHost from '@/components/ui/ToastHost.vue';

const route = useRoute();
const router = useRouter();
const { login, register, loginWithCasdoor, health } = useSession();
const toast = useToast();

const mode = ref<'login' | 'register'>('login');
const loading = ref(false);
const casdoorLoading = ref(false);
const showAdminLocalForm = ref(false);
const errorMsg = ref('');

const authConfig = ref<AuthPublicConfig>({
  site_title: 'fndeck',
  allow_register: true,
  casdoor_enabled: false,
  disable_local_user_login: false,
});

const account = ref('');
const password = ref('');
const username = ref('');
const email = ref('');
const displayName = ref('');

const showRegisterTab = computed(
  () => authConfig.value.allow_register && !authConfig.value.disable_local_user_login,
);

const showLocalForm = computed(
  () => !authConfig.value.disable_local_user_login || showAdminLocalForm.value,
);

function currentCallbackUri(): string {
  return `${window.location.origin}/`;
}

function clearOAuthSearchParams() {
  if (!window.location.search) return;
  const cleanUrl = `${window.location.pathname}${window.location.hash || '#/login'}`;
  window.history.replaceState({}, document.title, cleanUrl);
}

async function handleCasdoorCallbackIfPresent(): Promise<boolean> {
  const searchParams = new URLSearchParams(window.location.search);
  const oauthError =
    searchParams.get('error_description') ||
    searchParams.get('error') ||
    (typeof route.query.error_description === 'string' ? route.query.error_description : '') ||
    (typeof route.query.error === 'string' ? route.query.error : '');
  if (oauthError) {
    clearOAuthSearchParams();
    errorMsg.value = `Casdoor 登录取消或失败：${oauthError}`;
    return true;
  }

  const code =
    searchParams.get('code') || (typeof route.query.code === 'string' ? route.query.code : '');
  const state =
    searchParams.get('state') || (typeof route.query.state === 'string' ? route.query.state : '');
  if (!code || !state) {
    return false;
  }

  casdoorLoading.value = true;
  errorMsg.value = '';
  try {
    await loginWithCasdoor(code, state, currentCallbackUri());
    clearOAuthSearchParams();
    toast.success('Casdoor 登录成功');
    await router.replace('/dashboard');
  } catch (err) {
    clearOAuthSearchParams();
    errorMsg.value = err instanceof Error ? err.message : 'Casdoor 登录失败';
  } finally {
    casdoorLoading.value = false;
  }
  return true;
}

async function loadAuthConfig() {
  try {
    authConfig.value = await fetchAuthConfigApi();
    if (!showRegisterTab.value && mode.value === 'register') {
      mode.value = 'login';
    }
  } catch {
    // 忽略配置读取失败，降级保持默认本地登录表单可用
  }
}

async function handleCasdoorLogin() {
  errorMsg.value = '';
  casdoorLoading.value = true;
  try {
    const res = await getCasdoorAuthorizeApi(currentCallbackUri());
    window.location.href = res.authorize_url;
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '获取 Casdoor 授权地址失败';
    casdoorLoading.value = false;
  }
}

async function handleSubmit() {
  errorMsg.value = '';
  loading.value = true;
  try {
    if (mode.value === 'login') {
      await login(account.value.trim(), password.value);
      toast.success('登录成功');
    } else {
      await register({
        username: username.value.trim(),
        email: email.value.trim(),
        password: password.value,
        display_name: displayName.value.trim() || undefined,
      });
      toast.success('注册并登录成功');
    }
    await router.replace('/dashboard');
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '操作失败';
  } finally {
    loading.value = false;
  }
}

onMounted(async () => {
  await loadAuthConfig();
  await handleCasdoorCallbackIfPresent();
});
</script>

<template>
  <div class="w-full min-h-screen flex flex-col lg:flex-row">
    <!-- 左侧深海品牌视觉区 -->
    <section
      class="lg:w-[44%] w-full p-10 lg:p-16 flex flex-col justify-between text-slate-100"
      style="background: linear-gradient(155deg, #080d1a 0%, #0f172a 55%, #0c2340 100%)"
    >
      <div class="flex items-center gap-3">
        <svg viewBox="0 0 64 64" class="w-9 h-9" fill="none">
          <rect width="64" height="64" rx="14" fill="#0F172A" stroke="#38BDF8" stroke-opacity="0.45" stroke-width="2" />
          <path d="M32 37L49 45L32 53L15 45Z" fill="#4F46E5" fill-opacity="0.8" />
          <path d="M32 29L50 37L32 45L14 37Z" fill="#06B6D4" fill-opacity="0.9" />
          <path d="M32 21L49 29L32 37L15 29Z" fill="#38BDF8" fill-opacity="0.28" stroke="#67E8F9" stroke-width="1.5" />
          <path d="M34 11L25 24H31L29 34L39 20H32.5L34 11Z" fill="#FFFFFF" />
        </svg>
        <span class="text-xl font-semibold tracking-tight">{{ authConfig.site_title || 'fndeck' }}</span>
      </div>

      <div class="my-12">
        <h1 class="text-3xl font-semibold tracking-tight leading-snug text-white">
          异构云函数与弹性容器控制甲板
        </h1>
        <p class="mt-4 text-sm text-slate-300 leading-relaxed max-w-md">
          统一纳管 K3s Knative 与纯 Docker 算力池（双引擎均支持 0→N 自动扩缩与跨机多实例），内置 Redis KV、PostgreSQL 独立关系库、四层 TCP/UDP、OTLP 可观测与标准 MCP AI 接入。
        </p>
      </div>

      <div class="text-xs font-mono-num text-slate-400 flex flex-wrap gap-3">
        <span v-if="health">版本 v{{ health.version }}</span>
        <span v-if="health">模式 {{ health.hub_mode }}</span>
        <span v-if="health">KV {{ health.kv_backend }}</span>
      </div>
    </section>

    <!-- 右侧登录/注册表单区 -->
    <section
      class="flex-1 flex items-center justify-center p-8 lg:p-16"
      style="background: var(--bg-canvas)"
    >
      <div class="w-full max-w-[400px] deck-panel p-7 flex flex-col gap-5">
        <!-- 已开启 Casdoor 且关闭普通用户本地登录时的主入口 -->
        <template v-if="authConfig.casdoor_enabled && authConfig.disable_local_user_login">
          <div class="border-b pb-3" style="border-color: var(--border-line)">
            <h2 class="text-base font-semibold">统一身份登录</h2>
            <p class="text-xs mt-1" style="color: var(--text-muted)">
              当前平台已关闭普通用户账号密码登录，请使用 Casdoor 单点登录进入控制台
            </p>
          </div>

          <button
            type="button"
            class="deck-btn deck-btn-primary w-full py-2.5 justify-center"
            :disabled="casdoorLoading"
            @click="handleCasdoorLogin"
          >
            <KeyRound class="w-4 h-4" />
            {{ casdoorLoading ? '正在连接 Casdoor...' : '使用 Casdoor 登录' }}
          </button>

          <p
            v-if="errorMsg && !showAdminLocalForm"
            class="text-xs px-3 py-2 rounded border"
            style="background: var(--danger-soft); border-color: var(--danger); color: var(--danger)"
          >
            {{ errorMsg }}
          </p>

          <div class="pt-1 border-t" style="border-color: var(--border-line)">
            <button
              type="button"
              class="text-xs cursor-pointer underline-offset-2 hover:underline"
              style="color: var(--text-muted)"
              @click="showAdminLocalForm = !showAdminLocalForm; errorMsg = ''"
            >
              {{ showAdminLocalForm ? '收起管理员账密登录' : '超级管理员应急账密登录' }}
            </button>
          </div>
        </template>

        <!-- 默认模式（或管理员应急展开后）的本地账密表单 -->
        <template v-if="showLocalForm">
          <div
            v-if="!authConfig.disable_local_user_login"
            class="flex items-center gap-4 border-b pb-3"
            style="border-color: var(--border-line)"
          >
            <button
              type="button"
              class="text-sm font-semibold pb-1 cursor-pointer border-b-2 transition-colors"
              :style="
                mode === 'login'
                  ? { borderColor: 'var(--accent)', color: 'var(--text-primary)' }
                  : { borderColor: 'transparent', color: 'var(--text-muted)' }
              "
              @click="mode = 'login'; errorMsg = ''"
            >
              账号登录
            </button>
            <button
              v-if="showRegisterTab"
              type="button"
              class="text-sm font-semibold pb-1 cursor-pointer border-b-2 transition-colors"
              :style="
                mode === 'register'
                  ? { borderColor: 'var(--accent)', color: 'var(--text-primary)' }
                  : { borderColor: 'transparent', color: 'var(--text-muted)' }
              "
              @click="mode = 'register'; errorMsg = ''"
            >
              注册新账号
            </button>
          </div>

          <form class="flex flex-col gap-4" @submit.prevent="handleSubmit">
            <template v-if="mode === 'login'">
              <FormField label="用户名或邮箱" required>
                <input v-model="account" class="deck-input" required autocomplete="username" placeholder="admin" />
              </FormField>
              <FormField label="密码" required>
                <input v-model="password" type="password" class="deck-input" required autocomplete="current-password" />
              </FormField>
            </template>

            <template v-else>
              <FormField label="用户名" required hint="3~32 位字母、数字、下划线或连字符">
                <input v-model="username" class="deck-input" required placeholder="alice" />
              </FormField>
              <FormField label="邮箱地址" required>
                <input v-model="email" type="email" class="deck-input" required placeholder="alice@example.com" />
              </FormField>
              <FormField label="显示昵称">
                <input v-model="displayName" class="deck-input" placeholder="可选" />
              </FormField>
              <FormField label="登录密码" required hint="至少 8 位字符">
                <input v-model="password" type="password" class="deck-input" required minlength="8" />
              </FormField>
            </template>

            <p
              v-if="errorMsg"
              class="text-xs px-3 py-2 rounded border"
              style="background: var(--danger-soft); border-color: var(--danger); color: var(--danger)"
            >
              {{ errorMsg }}
            </p>

            <button
              type="submit"
              class="deck-btn w-full py-2 justify-center"
              :class="authConfig.disable_local_user_login ? '' : 'deck-btn-primary'"
              :disabled="loading || casdoorLoading"
            >
              {{ loading ? '处理中...' : mode === 'login' ? '进入控制甲板' : '完成注册' }}
            </button>
          </form>

          <!-- 可选开启 Casdoor 且保留默认账密登录时，展示 Casdoor 快捷入口 -->
          <template v-if="authConfig.casdoor_enabled && !authConfig.disable_local_user_login">
            <div class="flex items-center gap-3 text-xs" style="color: var(--text-muted)">
              <span class="flex-1 h-px" style="background: var(--border-line)" />
              <span>或使用第三方单点登录</span>
              <span class="flex-1 h-px" style="background: var(--border-line)" />
            </div>
            <button
              type="button"
              class="deck-btn w-full py-2 justify-center"
              :disabled="casdoorLoading || loading"
              @click="handleCasdoorLogin"
            >
              <KeyRound class="w-4 h-4" />
              {{ casdoorLoading ? '正在连接 Casdoor...' : '使用 Casdoor 登录' }}
            </button>
          </template>
        </template>
      </div>
    </section>

    <ToastHost />
  </div>
</template>
