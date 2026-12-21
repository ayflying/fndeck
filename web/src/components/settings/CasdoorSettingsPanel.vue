<script setup lang="ts">
import { computed, reactive, watch } from 'vue';
import { Copy } from 'lucide-vue-next';
import type { CasdoorConfig } from '@/types/api';
import { useToast } from '@/composables/useToast';
import FormField from '@/components/ui/FormField.vue';

const props = defineProps<{
  config: CasdoorConfig;
  hasSecret: boolean;
  saving: boolean;
  testing: boolean;
}>();

const emit = defineEmits<{
  save: [payload: CasdoorConfig];
  test: [payload: Partial<CasdoorConfig>];
}>();

const toast = useToast();

const form = reactive<CasdoorConfig>({
  enabled: false,
  endpoint: '',
  client_id: '',
  client_secret: '',
  organization_name: '',
  application_name: '',
  certificate: '',
  redirect_uri: '',
  auto_create_user: true,
  disable_local_user_login: false,
});

watch(
  () => props.config,
  (next) => {
    if (!next) return;
    Object.assign(form, next);
  },
  { immediate: true, deep: true },
);

// 关闭 Casdoor 开关时同步取消“关闭普通用户本地登录”，避免界面状态与服务端保护策略不一致
watch(
  () => form.enabled,
  (enabled) => {
    if (!enabled) {
      form.disable_local_user_login = false;
    }
  },
);

const defaultCallbackUrl = computed(() => {
  if (typeof window === 'undefined') return '';
  return `${window.location.origin}/`;
});

const effectiveCallbackUrl = computed(() => {
  return form.redirect_uri.trim() || defaultCallbackUrl.value;
});

async function copyCallbackUrl() {
  if (!effectiveCallbackUrl.value) return;
  try {
    await navigator.clipboard.writeText(effectiveCallbackUrl.value);
    toast.success('回调地址已复制到剪贴板');
  } catch {
    toast.error('复制失败，请手动选中复制');
  }
}

function handleSave() {
  emit('save', { ...form });
}

function handleTest() {
  emit('test', { ...form });
}
</script>

<template>
  <div class="deck-panel p-5 flex flex-col gap-4">
    <div
      class="flex items-center justify-between gap-3 border-b pb-3"
      style="border-color: var(--border-line)"
    >
      <div>
        <h2 class="text-sm font-semibold">Casdoor 单点登录（OAuth2 / OIDC）</h2>
        <p class="text-xs mt-0.5" style="color: var(--text-muted)">
          可选开启 Casdoor 统一认证；默认保留平台账号密码登录，开启 Casdoor 后可按需关闭普通用户的账密登录
        </p>
      </div>
      <label class="inline-flex items-center gap-2 text-xs font-medium cursor-pointer shrink-0">
        <input v-model="form.enabled" type="checkbox" />
        <span>启用 Casdoor 登录</span>
      </label>
    </div>

    <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
      <FormField
        label="Casdoor 服务地址（Endpoint）"
        required
        hint="填写 Casdoor 对外访问地址，不含尾部斜杠"
      >
        <input
          v-model="form.endpoint"
          class="deck-input font-mono-num"
          placeholder="https://auth.example.com"
        />
      </FormField>
      <FormField
        label="自定义回调地址（Redirect URI，可选）"
        hint="留空时自动使用当前控制台根地址，请确保 Casdoor 应用的 Redirect URLs 包含该地址"
      >
        <div class="flex gap-2">
          <input
            v-model="form.redirect_uri"
            class="deck-input font-mono-num flex-1"
            :placeholder="defaultCallbackUrl || 'https://deck.example.com/'"
          />
          <button
            type="button"
            class="deck-btn shrink-0"
            title="复制当前生效回调地址"
            @click="copyCallbackUrl"
          >
            <Copy class="w-3.5 h-3.5" />
            复制
          </button>
        </div>
      </FormField>
    </div>

    <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
      <FormField label="Client ID" required>
        <input
          v-model="form.client_id"
          class="deck-input font-mono-num"
          placeholder="Casdoor 应用 Client ID"
        />
      </FormField>
      <FormField
        label="Client Secret"
        required
        :hint="props.hasSecret ? '数据库已加密保存密钥，留空表示保持不变' : '请输入 Casdoor 应用 Client Secret'"
      >
        <input
          v-model="form.client_secret"
          type="password"
          class="deck-input font-mono-num"
          :placeholder="props.hasSecret ? '已配置（留空不修改）' : 'Client Secret'"
        />
      </FormField>
    </div>

    <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
      <FormField
        label="组织名称（Organization，可选）"
        hint="填写后将校验登录用户的所属组织是否匹配（如 built-in）"
      >
        <input
          v-model="form.organization_name"
          class="deck-input font-mono-num"
          placeholder="built-in"
        />
      </FormField>
      <FormField label="应用名称（Application，可选）" hint="用于运维识别与审计记录">
        <input
          v-model="form.application_name"
          class="deck-input font-mono-num"
          placeholder="app-fndeck"
        />
      </FormField>
    </div>

    <FormField
      label="JWT 公钥证书（PEM 格式，可选）"
      hint="填写 Casdoor 应用对应的 X.509 证书后优先在服务端本地验签 JWT；留空则通过标准 OIDC /api/userinfo 获取身份"
    >
      <textarea
        v-model="form.certificate"
        rows="4"
        class="deck-input font-mono-num text-xs"
        placeholder="-----BEGIN CERTIFICATE-----&#10;...&#10;-----END CERTIFICATE-----"
      />
    </FormField>

    <div
      class="p-3.5 rounded-md border flex flex-col gap-3"
      style="border-color: var(--border-line); background: var(--bg-subtle)"
    >
      <div class="text-xs font-medium" style="color: var(--text-primary)">登录与账号策略</div>

      <label class="flex items-start gap-2 text-xs cursor-pointer">
        <input v-model="form.auto_create_user" type="checkbox" class="mt-0.5" />
        <span>
          首次通过 Casdoor 登录时自动创建本地用户及个人默认工作空间（若 Casdoor 邮箱与已有本地账号邮箱相同，无论是否开启此项都会自动绑定到原账号，保留原有角色与数据）
        </span>
      </label>

      <label
        class="flex items-start gap-2 text-xs"
        :class="form.enabled ? 'cursor-pointer' : 'opacity-60 cursor-not-allowed'"
      >
        <input
          v-model="form.disable_local_user_login"
          type="checkbox"
          class="mt-0.5"
          :disabled="!form.enabled"
        />
        <span class="flex flex-col gap-0.5">
          <span>关闭普通用户账号密码登录（仅开启 Casdoor 后可用）</span>
          <span style="color: var(--text-muted)">
            开启后普通用户仅能通过 Casdoor 登录，且关闭普通用户本地注册；超级管理员仍保留本地账号密码应急登录通道，避免配置异常导致平台锁死。
          </span>
        </span>
      </label>
    </div>

    <div
      class="flex items-center justify-between pt-3 border-t"
      style="border-color: var(--border-line)"
    >
      <button type="button" class="deck-btn" :disabled="props.testing" @click="handleTest">
        {{ props.testing ? '探测中...' : '测试 Casdoor 连通性' }}
      </button>
      <button
        type="button"
        class="deck-btn deck-btn-primary"
        :disabled="props.saving"
        @click="handleSave"
      >
        {{ props.saving ? '保存中...' : '保存并热生效' }}
      </button>
    </div>
  </div>
</template>
