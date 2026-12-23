<script setup lang="ts">
import { reactive, watch } from 'vue';
import type { AppItem } from '@/types/api';
import {
  RESOURCE_LIMIT_PRESETS,
  emptyResourceLimitValues,
  type ResourceLimitPreset,
  type ResourceLimitValues,
} from '@/types/billing';
import type { SaveBillingLimitPayload } from '@/api/billing';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';

const props = withDefaults(
  defineProps<{
    open: boolean;
    saving?: boolean;
    title?: string;
    subtitle?: string;
    showScopeSelector?: boolean;
    apps?: AppItem[];
    initialAppId?: number;
    initialEnabled?: boolean;
    initialValues?: Partial<ResourceLimitValues> | null;
  }>(),
  {
    saving: false,
    title: '配置资源上限（0 表示不限）',
    subtitle: '云函数、云存储与前端托管按自然月重置，云数据库读写操作 RU/WU 每日零点重置',
    showScopeSelector: false,
    apps: () => [],
    initialAppId: 0,
    initialEnabled: true,
    initialValues: null,
  },
);

const emit = defineEmits<{
  (e: 'close'): void;
  (e: 'submit', payload: SaveBillingLimitPayload): void;
}>();

const form = reactive<ResourceLimitValues & { app_id: number; enabled: boolean }>({
  app_id: 0,
  enabled: true,
  ...emptyResourceLimitValues(),
});

function hydrateFromProps() {
  const base = emptyResourceLimitValues();
  const src = props.initialValues || {};
  Object.assign(form, base, {
    app_id: props.initialAppId || 0,
    enabled: props.initialEnabled ?? true,
    max_daily_gbs: Number(src.max_daily_gbs) || 0,
    max_daily_invocations: Number(src.max_daily_invocations) || 0,
    max_daily_egress_mb: Number(src.max_daily_egress_mb) || 0,
    max_storage_mb: Number(src.max_storage_mb) || 0,
    max_monthly_gbs: Number(src.max_monthly_gbs) || 0,
    max_monthly_invocations: Number(src.max_monthly_invocations) || 0,
    max_monthly_fn_egress_mb: Number(src.max_monthly_fn_egress_mb) || 0,
    max_db_storage_mb: Number(src.max_db_storage_mb) || 0,
    max_daily_ru: Number(src.max_daily_ru) || 0,
    max_daily_wu: Number(src.max_daily_wu) || 0,
    max_db_collections: Number(src.max_db_collections) || 0,
    max_db_indexes: Number(src.max_db_indexes) || 0,
    max_cloud_storage_mb: Number(src.max_cloud_storage_mb) || 0,
    max_monthly_storage_download_ops: Number(src.max_monthly_storage_download_ops) || 0,
    max_monthly_storage_upload_ops: Number(src.max_monthly_storage_upload_ops) || 0,
    max_monthly_storage_egress_mb: Number(src.max_monthly_storage_egress_mb) || 0,
    max_static_storage_mb: Number(src.max_static_storage_mb) || 0,
    max_monthly_static_egress_mb: Number(src.max_monthly_static_egress_mb) || 0,
  });
}

watch(
  () => [props.open, props.initialAppId, props.initialValues, props.initialEnabled],
  ([open]) => {
    if (open) {
      hydrateFromProps();
    }
  },
  { immediate: true },
);

function applyPreset(preset: ResourceLimitPreset) {
  Object.assign(form, preset.limits);
  form.enabled = true;
}

function clearAllLimits() {
  Object.assign(form, emptyResourceLimitValues());
}

function handleSubmit() {
  emit('submit', {
    app_id: Number(form.app_id) || 0,
    // 使用新版十四项细粒度限额时，顺手清空旧版混合日限字段，防止旧字段误截流
    max_daily_gbs: 0,
    max_daily_invocations: 0,
    max_daily_egress_mb: 0,
    max_storage_mb: 0,
    max_monthly_gbs: Number(form.max_monthly_gbs) || 0,
    max_monthly_invocations: Number(form.max_monthly_invocations) || 0,
    max_monthly_fn_egress_mb: Number(form.max_monthly_fn_egress_mb) || 0,
    max_db_storage_mb: Number(form.max_db_storage_mb) || 0,
    max_daily_ru: Number(form.max_daily_ru) || 0,
    max_daily_wu: Number(form.max_daily_wu) || 0,
    max_db_collections: Number(form.max_db_collections) || 0,
    max_db_indexes: Number(form.max_db_indexes) || 0,
    max_cloud_storage_mb: Number(form.max_cloud_storage_mb) || 0,
    max_monthly_storage_download_ops: Number(form.max_monthly_storage_download_ops) || 0,
    max_monthly_storage_upload_ops: Number(form.max_monthly_storage_upload_ops) || 0,
    max_monthly_storage_egress_mb: Number(form.max_monthly_storage_egress_mb) || 0,
    max_static_storage_mb: Number(form.max_static_storage_mb) || 0,
    max_monthly_static_egress_mb: Number(form.max_monthly_static_egress_mb) || 0,
    enabled: form.enabled,
  });
}
</script>

<template>
  <BaseModal :open="open" :title="title" :subtitle="subtitle" width="lg" @close="emit('close')">
    <div class="space-y-4">
      <!-- 作用对象（仅个人计费中心显示） -->
      <FormField v-if="showScopeSelector" label="作用对象">
        <select v-model.number="form.app_id" class="deck-select">
          <option :value="0">个人账号全局上限</option>
          <option v-for="app in apps" :key="app.id" :value="app.id">
            应用：{{ app.slug }} (#{{ app.id }})
          </option>
        </select>
      </FormField>

      <!-- 一键套用参考档位 -->
      <div
        class="rounded-lg border p-3 space-y-2"
        style="border-color: var(--border-line); background: var(--bg-subtle)"
      >
        <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
          <span class="font-medium" style="color: var(--text-primary)">一键填入参考档位（仅填表，保存前可自由调整）</span>
          <button type="button" class="text-xs underline" style="color: var(--text-muted)" @click="clearAllLimits">
            全部清空（不限）
          </button>
        </div>
        <div class="flex flex-wrap gap-1.5">
          <button
            v-for="preset in RESOURCE_LIMIT_PRESETS"
            :key="preset.key"
            type="button"
            class="deck-btn deck-btn-sm"
            @click="applyPreset(preset)"
          >
            {{ preset.label }}
          </button>
        </div>
      </div>

      <!-- 1. 云函数（按自然月） -->
      <div class="rounded-lg border p-3.5 space-y-3" style="border-color: var(--border-line)">
        <div class="flex items-center justify-between">
          <h4 class="text-xs font-semibold" style="color: var(--text-primary)">1. 云函数</h4>
          <span class="text-[11px]" style="color: var(--text-muted)">按自然月累计，每月 1 日零点重置</span>
        </div>
        <div class="grid grid-cols-1 sm:grid-cols-3 gap-3">
          <FormField label="资源使用量（GBs/月）" hint="0 表示不限">
            <input v-model.number="form.max_monthly_gbs" type="number" min="0" step="100" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="调用次数（次/月）" hint="基础版 150000（15万）">
            <input v-model.number="form.max_monthly_invocations" type="number" min="0" step="1000" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="出网流量（MB/月）" hint="1 GB = 1024 MB">
            <input v-model.number="form.max_monthly_fn_egress_mb" type="number" min="0" step="128" class="deck-input font-mono-num" />
          </FormField>
        </div>
      </div>

      <!-- 2. 云数据库 -->
      <div class="rounded-lg border p-3.5 space-y-3" style="border-color: var(--border-line)">
        <div class="flex items-center justify-between">
          <h4 class="text-xs font-semibold" style="color: var(--text-primary)">2. 云数据库（KV / 集合 / 独立 PG）</h4>
          <span class="text-[11px]" style="color: var(--text-muted)">RU/WU 每日零点重置，容量与数量为当前上限</span>
        </div>
        <div class="grid grid-cols-1 sm:grid-cols-3 gap-3">
          <FormField label="容量（MB）" hint="基础版 2048（2 GB）">
            <input v-model.number="form.max_db_storage_mb" type="number" min="0" step="256" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="读操作使用量（RU/天）" hint="基础版 50000（5万）">
            <input v-model.number="form.max_daily_ru" type="number" min="0" step="1000" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="写操作使用量（WU/天）" hint="基础版 30000（3万）">
            <input v-model.number="form.max_daily_wu" type="number" min="0" step="1000" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="集合数量（个）" hint="集合数 + PG 数据表数">
            <input v-model.number="form.max_db_collections" type="number" min="0" step="10" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="索引数量（个）" hint="PG Schema 索引数">
            <input v-model.number="form.max_db_indexes" type="number" min="0" step="10" class="deck-input font-mono-num" />
          </FormField>
        </div>
      </div>

      <!-- 3. 内置云存储 -->
      <div class="rounded-lg border p-3.5 space-y-3" style="border-color: var(--border-line)">
        <div class="flex items-center justify-between">
          <h4 class="text-xs font-semibold" style="color: var(--text-primary)">3. 内置云存储</h4>
          <span class="text-[11px]" style="color: var(--text-muted)">请求次数与出网流量按自然月累计</span>
        </div>
        <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3">
          <FormField label="容量（MB）" hint="基础版 8192（8 GB）">
            <input v-model.number="form.max_cloud_storage_mb" type="number" min="0" step="256" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="下载操作次数（次/月）" hint="基础版 100000（10万）">
            <input v-model.number="form.max_monthly_storage_download_ops" type="number" min="0" step="1000" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="上传操作次数（次/月）" hint="基础版 50000（5万）">
            <input v-model.number="form.max_monthly_storage_upload_ops" type="number" min="0" step="1000" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="出网流量（MB/月）" hint="基础版 2048（2 GB）">
            <input v-model.number="form.max_monthly_storage_egress_mb" type="number" min="0" step="128" class="deck-input font-mono-num" />
          </FormField>
        </div>
      </div>

      <!-- 4. 前端网页托管 -->
      <div class="rounded-lg border p-3.5 space-y-3" style="border-color: var(--border-line)">
        <div class="flex items-center justify-between">
          <h4 class="text-xs font-semibold" style="color: var(--text-primary)">4. 前端网页托管</h4>
          <span class="text-[11px]" style="color: var(--text-muted)">托管流量按自然月累计</span>
        </div>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <FormField label="容量（MB）" hint="基础版 8192（8 GB）">
            <input v-model.number="form.max_static_storage_mb" type="number" min="0" step="256" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="托管出网流量（MB/月）" hint="基础版 2048（2 GB）">
            <input v-model.number="form.max_monthly_static_egress_mb" type="number" min="0" step="128" class="deck-input font-mono-num" />
          </FormField>
        </div>
      </div>

      <label class="flex items-center gap-2 text-sm cursor-pointer pt-1">
        <input v-model="form.enabled" type="checkbox" />
        <span>启用此防刷上限拦截（触及任意维度阈值自动返回 HTTP 429）</span>
      </label>
    </div>

    <template #footer>
      <button type="button" class="deck-btn" @click="emit('close')">取消</button>
      <button type="button" class="deck-btn deck-btn-primary" :disabled="saving" @click="handleSubmit">
        {{ saving ? '保存中...' : '保存并生效' }}
      </button>
    </template>
  </BaseModal>
</template>
