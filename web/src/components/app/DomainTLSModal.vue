<script setup lang="ts">
import { reactive, ref, watch } from 'vue';
import { ShieldCheck, Trash2, Upload } from 'lucide-vue-next';
import type { AppDomainItem } from '@/types/api';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';

const props = defineProps<{
  open: boolean;
  mode: 'create' | 'edit';
  domain?: AppDomainItem | null;
  saving?: boolean;
}>();

const emit = defineEmits<{
  close: [];
  submit: [
    payload: {
      domain: string;
      note: string;
      enable_https: boolean;
      tls_cert_pem: string;
      tls_key_pem: string;
      clear_tls_cert: boolean;
    },
  ];
}>();

const form = reactive({
  domain: '',
  note: '',
  enable_https: true,
  tls_cert_pem: '',
  tls_key_pem: '',
  clear_tls_cert: false,
});

const certInputRef = ref<HTMLInputElement | null>(null);
const keyInputRef = ref<HTMLInputElement | null>(null);

watch(
  () => [props.open, props.mode, props.domain] as const,
  ([open]) => {
    if (!open) return;
    if (props.mode === 'edit' && props.domain) {
      form.domain = props.domain.domain;
      form.note = props.domain.note || '';
      form.enable_https = props.domain.enable_https;
      form.tls_cert_pem = '';
      form.tls_key_pem = '';
      form.clear_tls_cert = false;
    } else {
      form.domain = '';
      form.note = '';
      form.enable_https = true;
      form.tls_cert_pem = '';
      form.tls_key_pem = '';
      form.clear_tls_cert = false;
    }
  },
  { immediate: true },
);

function handleFileSelect(target: 'cert' | 'key', event: Event) {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0];
  if (!file) return;
  const reader = new FileReader();
  reader.onload = () => {
    const text = typeof reader.result === 'string' ? reader.result.trim() : '';
    if (target === 'cert') {
      form.tls_cert_pem = text;
    } else {
      form.tls_key_pem = text;
    }
    if (text) {
      form.clear_tls_cert = false;
    }
  };
  reader.readAsText(file);
  input.value = '';
}

function handleSubmit() {
  emit('submit', {
    domain: form.domain.trim(),
    note: form.note.trim(),
    enable_https: form.enable_https,
    tls_cert_pem: form.tls_cert_pem.trim(),
    tls_key_pem: form.tls_key_pem.trim(),
    clear_tls_cert: form.clear_tls_cert,
  });
}
</script>

<template>
  <BaseModal
    :open="open"
    :title="mode === 'create' ? '绑定自定义独立域名' : `配置域名与证书：${domain?.domain || ''}`"
    subtitle="保存后网关立即按 Host 路由至当前应用；上传的私钥采用 AES-256-GCM 加密存库且永不明文回显"
    width="lg"
    @close="emit('close')"
  >
    <div class="flex flex-col gap-3.5">
      <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
        <FormField
          v-if="mode === 'create'"
          label="完整域名"
          required
          hint="无需带 http:// 或端口，例如 api.mygame.com"
        >
          <input v-model="form.domain" class="deck-input font-mono-num" placeholder="api.example.com" />
        </FormField>
        <FormField label="备注说明" :class="mode === 'edit' ? 'sm:col-span-2' : ''">
          <input v-model="form.note" class="deck-input" placeholder="如：生产正式 API 域名" />
        </FormField>
      </div>

      <label
        class="flex items-start gap-2.5 p-3 rounded-md border text-xs cursor-pointer"
        style="border-color: var(--border-line); background: var(--bg-subtle)"
      >
        <input v-model="form.enable_https" type="checkbox" class="mt-0.5" />
        <span class="flex flex-col gap-0.5">
          <span class="font-medium" style="color: var(--text-primary)">启用 HTTPS 访问（使用 https:// 协议）</span>
          <span style="color: var(--text-muted)">
            若前置反向代理已托管证书，可仅勾选此项不上传证书；若 Hub 开启了原生 HTTPS（FNDECK_HTTPS_ADDR）或需在平台托管证书，请在下方上传 PEM 证书与私钥。
          </span>
        </span>
      </label>

      <!-- 已有证书状态摘要 -->
      <div
        v-if="mode === 'edit' && domain?.has_tls_cert && !form.clear_tls_cert"
        class="p-3 rounded-md border flex flex-wrap items-center justify-between gap-2 text-xs"
        style="border-color: var(--ok); background: var(--bg-subtle)"
      >
        <div class="flex items-center gap-2 min-w-0">
          <ShieldCheck class="w-4 h-4 shrink-0" style="color: var(--ok)" />
          <div class="min-w-0">
            <div class="font-medium truncate">
              已加密保存证书：{{ domain.tls_cert_subject || domain.domain }}
            </div>
            <div class="font-mono-num" style="color: var(--text-muted)">
              有效期至：{{ domain.tls_cert_not_after ? domain.tls_cert_not_after.slice(0, 10) : '-' }}
              <span v-if="domain.tls_cert_dns_names?.length">
                · 覆盖：{{ domain.tls_cert_dns_names.join(', ') }}
              </span>
            </div>
          </div>
        </div>
        <button
          type="button"
          class="deck-btn deck-btn-sm deck-btn-danger"
          @click="form.clear_tls_cert = true"
        >
          <Trash2 class="w-3.5 h-3.5" />
          清除证书
        </button>
      </div>

      <div
        v-else-if="form.clear_tls_cert"
        class="p-2.5 rounded-md border text-xs flex items-center justify-between"
        style="border-color: var(--warn); color: var(--warn)"
      >
        <span>将在保存后移除当前自定义证书（私钥密文一并销毁）。</span>
        <button type="button" class="deck-btn deck-btn-sm" @click="form.clear_tls_cert = false">撤销</button>
      </div>

      <div v-if="form.enable_https" class="flex flex-col gap-3">
        <FormField
          label="TLS 证书公钥（Cert / Fullchain PEM，可选）"
          :hint="mode === 'edit' && domain?.has_tls_cert ? '留空表示保持现有证书不变；填入新内容将校验并覆盖' : '支持完整证书链（-----BEGIN CERTIFICATE-----）'"
        >
          <div class="flex flex-col gap-1.5">
            <div class="flex justify-end">
              <input
                ref="certInputRef"
                type="file"
                accept=".pem,.crt,.cer,.txt"
                class="hidden"
                @change="handleFileSelect('cert', $event)"
              />
              <button type="button" class="deck-btn deck-btn-sm" @click="certInputRef?.click()">
                <Upload class="w-3.5 h-3.5" />
                从文件导入证书
              </button>
            </div>
            <textarea
              v-model="form.tls_cert_pem"
              rows="4"
              class="deck-input font-mono-num text-xs"
              placeholder="-----BEGIN CERTIFICATE-----&#10;...&#10;-----END CERTIFICATE-----"
            />
          </div>
        </FormField>

        <FormField
          label="TLS 证书私钥（Private Key PEM，可选）"
          hint="保存时由平台校验密钥匹配、有效期与域名覆盖范围，并加密入库"
        >
          <div class="flex flex-col gap-1.5">
            <div class="flex justify-end">
              <input
                ref="keyInputRef"
                type="file"
                accept=".key,.pem,.txt"
                class="hidden"
                @change="handleFileSelect('key', $event)"
              />
              <button type="button" class="deck-btn deck-btn-sm" @click="keyInputRef?.click()">
                <Upload class="w-3.5 h-3.5" />
                从文件导入私钥
              </button>
            </div>
            <textarea
              v-model="form.tls_key_pem"
              rows="4"
              class="deck-input font-mono-num text-xs"
              placeholder="-----BEGIN PRIVATE KEY-----&#10;...&#10;-----END PRIVATE KEY-----"
            />
          </div>
        </FormField>
      </div>
    </div>

    <template #footer>
      <button type="button" class="deck-btn" @click="emit('close')">取消</button>
      <button type="button" class="deck-btn deck-btn-primary" :disabled="saving" @click="handleSubmit">
        {{ saving ? '保存中...' : mode === 'create' ? '确认绑定' : '保存配置' }}
      </button>
    </template>
  </BaseModal>
</template>
