<script setup lang="ts">
import { ref } from 'vue';
import { useRouter } from 'vue-router';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';
import FormField from '@/components/ui/FormField.vue';
import ToastHost from '@/components/ui/ToastHost.vue';

const router = useRouter();
const { login, register, health } = useSession();
const toast = useToast();

const mode = ref<'login' | 'register'>('login');
const loading = ref(false);
const errorMsg = ref('');

const account = ref('');
const password = ref('');
const username = ref('');
const email = ref('');
const displayName = ref('');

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
        <span class="text-xl font-semibold tracking-tight">fndeck</span>
      </div>

      <div class="my-12">
        <h1 class="text-3xl font-semibold tracking-tight leading-snug text-white">
          异构云函数与弹性容器控制甲板
        </h1>
        <p class="mt-4 text-sm text-slate-300 leading-relaxed max-w-md">
          统一纳管 K3s Knative（0→N 弹性扩容）与纯 Docker 设备（0↔1 按需休眠），内置 Redis KV、PostgreSQL 独立关系库、OTLP 可观测与标准 MCP AI 接入。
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
      <div class="w-full max-w-[400px] deck-panel p-7">
        <div class="flex items-center gap-4 border-b pb-3 mb-5" style="border-color: var(--border-line)">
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

          <button type="submit" class="deck-btn deck-btn-primary w-full py-2" :disabled="loading">
            {{ loading ? '处理中...' : mode === 'login' ? '进入控制甲板' : '完成注册' }}
          </button>
        </form>
      </div>
    </section>

    <ToastHost />
  </div>
</template>
