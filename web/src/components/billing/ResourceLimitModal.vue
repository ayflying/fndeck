<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue';
import type { AppItem } from '@/types/api';
import {
  emptyResourceLimitValues,
  type HighestPlanCeiling,
  type PlanQuota,
  type ResourceLimitValues,
} from '@/types/billing';
import { listBillingLimitsApi, type SaveBillingLimitPayload } from '@/api/billing';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';

const DEFAULT_HIGHEST_QUOTA: PlanQuota = {
  quota_monthly_gbs: 4000000,
  quota_monthly_invocations: 60000000,
  quota_monthly_fn_egress_mb: 512000,
  quota_db_storage_mb: 10240,
  quota_daily_ru: 5000000,
  quota_daily_wu: 3000000,
  quota_db_collections: 100,
  quota_db_indexes: 400,
  quota_cloud_storage_mb: 512000,
  quota_monthly_storage_download_ops: 37500000,
  quota_monthly_storage_upload_ops: 15000000,
  quota_monthly_storage_egress_mb: 512000,
  quota_static_storage_mb: 512000,
  quota_monthly_static_egress_mb: 512000,
};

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
    highestPlan?: HighestPlanCeiling | null;
  }>(),
  {
    saving: false,
    title: '配置防刷资源上限',
    subtitle: '默认防刷上限与平台最高套餐一致；填 0 表示沿用最高套餐上限，可填更小值提前触发 429 拦截',
    showScopeSelector: false,
    apps: () => [],
    initialAppId: 0,
    initialEnabled: true,
    initialValues: null,
    highestPlan: null,
  },
);

const emit = defineEmits<{
  (e: 'close'): void;
  (e: 'submit', payload: SaveBillingLimitPayload): void;
}>();

const loadedCeiling = ref<HighestPlanCeiling | null>(null);
const effectiveCeiling = computed<HighestPlanCeiling>(() => {
  if (props.highestPlan) return props.highestPlan;
  if (loadedCeiling.value) return loadedCeiling.value;
  return {
    plan_id: 0,
    plan_code: 'flagship',
    plan_name: '旗舰版',
    quota: DEFAULT_HIGHEST_QUOTA,
  };
});

const ceilQuota = computed(() => effectiveCeiling.value.quota);
const ceilName = computed(() => effectiveCeiling.value.plan_name || '最高套餐');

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

async function ensureCeilingLoaded() {
  if (props.highestPlan || loadedCeiling.value) return;
  try {
    const res = await listBillingLimitsApi();
    if (res.highest_plan) {
      loadedCeiling.value = res.highest_plan;
    }
  } catch {
    // 静默使用内置旗舰版兜底展示
  }
}

watch(
  () => [props.open, props.initialAppId, props.initialValues, props.initialEnabled],
  ([open]) => {
    if (open) {
      hydrateFromProps();
      void ensureCeilingLoaded();
    }
  },
  { immediate: true },
);

function resetToHighestPlanDefault() {
  // 全部置 0 即表示各维度均沿用平台最高套餐默认防刷上限
  Object.assign(form, emptyResourceLimitValues());
}

function fmtCount(n: number): string {
  if (!n || n <= 0) return '0';
  if (n >= 10000) return `${(n / 10000).toFixed(2).replace(/\.?0+$/, '')}万`;
  return n.toLocaleString('zh-CN');
}

function fmtMB(mb: number): string {
  if (!mb || mb <= 0) return '0 MB';
  if (mb >= 1024) return `${(mb / 1024).toFixed(2).replace(/\.?0+$/, '')} GB`;
  return `${mb} MB`;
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

      <!-- 防刷护栏提示与一键恢复默认 -->
      <div
        class="rounded-lg border px-3 py-2 flex flex-wrap items-center justify-between gap-2 text-xs"
        style="border-color: var(--border-line); background: var(--bg-subtle); color: var(--text-muted)"
      >
        <span>
          默认防刷资源上限与平台最高套餐「{{ ceilName }}」保持一致；任一维度填 0 表示沿用最高套餐上限，不可高于最高套餐；触及上限返回 HTTP 429。
        </span>
        <button type="button" class="underline shrink-0" style="color: var(--text-primary)" @click="resetToHighestPlanDefault">
          恢复最高套餐默认
        </button>
      </div>

      <!-- 1. 云函数（按自然月） -->
      <div class="rounded-lg border p-3.5 space-y-3" style="border-color: var(--border-line)">
        <div class="flex items-center justify-between">
          <h4 class="text-xs font-semibold" style="color: var(--text-primary)">1. 云函数</h4>
          <span class="text-[11px]" style="color: var(--text-muted)">按自然月累计，每月 1 日零点重置</span>
        </div>
        <div class="grid grid-cols-1 sm:grid-cols-3 gap-3">
          <FormField label="资源使用量（GBs/月）" :hint="`0 = 沿用${ceilName} ${fmtCount(ceilQuota.quota_monthly_gbs)} GBs`">
            <input v-model.number="form.max_monthly_gbs" type="number" min="0" :max="ceilQuota.quota_monthly_gbs || undefined" step="100" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="调用次数（次/月）" :hint="`0 = 沿用${ceilName} ${fmtCount(ceilQuota.quota_monthly_invocations)} 次`">
            <input v-model.number="form.max_monthly_invocations" type="number" min="0" :max="ceilQuota.quota_monthly_invocations || undefined" step="1000" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="出网流量（MB/月）" :hint="`0 = 沿用${ceilName} ${fmtMB(ceilQuota.quota_monthly_fn_egress_mb)}`">
            <input v-model.number="form.max_monthly_fn_egress_mb" type="number" min="0" :max="ceilQuota.quota_monthly_fn_egress_mb || undefined" step="128" class="deck-input font-mono-num" />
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
          <FormField label="容量（MB）" :hint="`0 = 沿用${ceilName} ${fmtMB(ceilQuota.quota_db_storage_mb)}`">
            <input v-model.number="form.max_db_storage_mb" type="number" min="0" :max="ceilQuota.quota_db_storage_mb || undefined" step="256" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="读操作使用量（RU/天）" :hint="`0 = 沿用${ceilName} ${fmtCount(ceilQuota.quota_daily_ru)} RU`">
            <input v-model.number="form.max_daily_ru" type="number" min="0" :max="ceilQuota.quota_daily_ru || undefined" step="1000" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="写操作使用量（WU/天）" :hint="`0 = 沿用${ceilName} ${fmtCount(ceilQuota.quota_daily_wu)} WU`">
            <input v-model.number="form.max_daily_wu" type="number" min="0" :max="ceilQuota.quota_daily_wu || undefined" step="1000" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="集合数量（个）" :hint="`0 = 沿用${ceilName} ${ceilQuota.quota_db_collections} 个`">
            <input v-model.number="form.max_db_collections" type="number" min="0" :max="ceilQuota.quota_db_collections || undefined" step="10" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="索引数量（个）" :hint="`0 = 沿用${ceilName} ${ceilQuota.quota_db_indexes} 个`">
            <input v-model.number="form.max_db_indexes" type="number" min="0" :max="ceilQuota.quota_db_indexes || undefined" step="10" class="deck-input font-mono-num" />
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
          <FormField label="容量（MB）" :hint="`0 = 沿用${ceilName} ${fmtMB(ceilQuota.quota_cloud_storage_mb)}`">
            <input v-model.number="form.max_cloud_storage_mb" type="number" min="0" :max="ceilQuota.quota_cloud_storage_mb || undefined" step="256" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="下载操作次数（次/月）" :hint="`0 = 沿用${ceilName} ${fmtCount(ceilQuota.quota_monthly_storage_download_ops)} 次`">
            <input v-model.number="form.max_monthly_storage_download_ops" type="number" min="0" :max="ceilQuota.quota_monthly_storage_download_ops || undefined" step="1000" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="上传操作次数（次/月）" :hint="`0 = 沿用${ceilName} ${fmtCount(ceilQuota.quota_monthly_storage_upload_ops)} 次`">
            <input v-model.number="form.max_monthly_storage_upload_ops" type="number" min="0" :max="ceilQuota.quota_monthly_storage_upload_ops || undefined" step="1000" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="出网流量（MB/月）" :hint="`0 = 沿用${ceilName} ${fmtMB(ceilQuota.quota_monthly_storage_egress_mb)}`">
            <input v-model.number="form.max_monthly_storage_egress_mb" type="number" min="0" :max="ceilQuota.quota_monthly_storage_egress_mb || undefined" step="128" class="deck-input font-mono-num" />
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
          <FormField label="容量（MB）" :hint="`0 = 沿用${ceilName} ${fmtMB(ceilQuota.quota_static_storage_mb)}`">
            <input v-model.number="form.max_static_storage_mb" type="number" min="0" :max="ceilQuota.quota_static_storage_mb || undefined" step="256" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="托管出网流量（MB/月）" :hint="`0 = 沿用${ceilName} ${fmtMB(ceilQuota.quota_monthly_static_egress_mb)}`">
            <input v-model.number="form.max_monthly_static_egress_mb" type="number" min="0" :max="ceilQuota.quota_monthly_static_egress_mb || undefined" step="128" class="deck-input font-mono-num" />
          </FormField>
        </div>
      </div>

      <label class="flex items-center gap-2 text-sm cursor-pointer pt-1">
        <input v-model="form.enabled" type="checkbox" />
        <span>启用自定义更严防刷上限（取消勾选时自动回落至平台最高套餐「{{ ceilName }}」默认上限）</span>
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
