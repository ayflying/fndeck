<script setup lang="ts">
import { reactive, watch } from 'vue';
import { Globe, ShieldAlert, User } from 'lucide-vue-next';
import type { AntiAbuseConfig, AntiAbuseLimits, AntiAbuseTodayStats } from '@/types/api';
import { formatBytes } from '@/types/billing';
import FormField from '@/components/ui/FormField.vue';

const props = defineProps<{
  modelValue: AntiAbuseConfig;
  todayStats?: AntiAbuseTodayStats | null;
  saving?: boolean;
}>();

const emit = defineEmits<{
  (e: 'save', payload: AntiAbuseConfig): void;
}>();

function cloneLimits(src?: AntiAbuseLimits): AntiAbuseLimits {
  return {
    max_qps: Number(src?.max_qps || 0),
    max_daily_requests: Number(src?.max_daily_requests || 0),
    max_daily_egress_mb: Number(src?.max_daily_egress_mb || 0),
    max_daily_fn_gbs: Number(src?.max_daily_fn_gbs || 0),
    max_daily_data_ops: Number(src?.max_daily_data_ops || 0),
  };
}

const form = reactive<AntiAbuseConfig>({
  enabled: props.modelValue.enabled,
  global: cloneLimits(props.modelValue.global),
  per_user: cloneLimits(props.modelValue.per_user),
});

watch(
  () => props.modelValue,
  (val) => {
    form.enabled = Boolean(val.enabled);
    Object.assign(form.global, cloneLimits(val.global));
    Object.assign(form.per_user, cloneLimits(val.per_user));
  },
  { deep: true },
);

function formatCount(n?: number): string {
  const v = Number(n || 0);
  if (v >= 10000) return `${(v / 10000).toFixed(2).replace(/\.?0+$/, '')} 万`;
  return v.toLocaleString('zh-CN');
}

function handleSave() {
  emit('save', {
    enabled: form.enabled,
    global: cloneLimits(form.global),
    per_user: cloneLimits(form.per_user),
  });
}
</script>

<template>
  <div class="deck-panel p-5 flex flex-col gap-5">
    <!-- 标题与防刷总开关 -->
    <div class="flex flex-wrap items-center justify-between gap-3 border-b pb-3.5" style="border-color: var(--border-line)">
      <div>
        <h2 class="text-sm font-semibold flex items-center gap-2">
          <ShieldAlert class="w-4 h-4 text-amber-500" />
          平台防刷保护（独立于计费）
        </h2>
        <p class="text-xs mt-0.5" style="color: var(--text-muted)">
          防止死循环、恶意刷接口与流量洪峰打满服务器；仅控制瞬时 QPS 与每日高频消耗，不管存储容量（容量由应用套餐控制）。所有维度填 0 表示不限制，保存后全集群秒级热生效。
        </p>
      </div>
      <label class="inline-flex items-center gap-2 text-xs font-medium cursor-pointer shrink-0">
        <input v-model="form.enabled" type="checkbox" />
        <span>启用防刷保护（关闭计费时也独立生效）</span>
      </label>
    </div>

    <!-- 平台今日实时全局消耗参考 -->
    <div
      v-if="todayStats"
      class="rounded-lg border p-3.5 grid grid-cols-2 sm:grid-cols-4 gap-3 text-xs"
      style="border-color: var(--border-line); background: var(--bg-subtle)"
    >
      <div>
        <div style="color: var(--text-muted)">今日全站请求次数（{{ todayStats.date }}）</div>
        <div class="mt-1 text-sm font-semibold font-mono-num">{{ formatCount(todayStats.total_requests) }} 次</div>
      </div>
      <div>
        <div style="color: var(--text-muted)">今日全站总出网流量</div>
        <div class="mt-1 text-sm font-semibold font-mono-num">{{ formatBytes(todayStats.total_egress_bytes) }}</div>
      </div>
      <div>
        <div style="color: var(--text-muted)">今日全站函数算力</div>
        <div class="mt-1 text-sm font-semibold font-mono-num">{{ (todayStats.total_fn_gbs || 0).toFixed(2) }} GBs</div>
      </div>
      <div>
        <div style="color: var(--text-muted)">今日全站数据读写（RU+WU）</div>
        <div class="mt-1 text-sm font-semibold font-mono-num">{{ formatCount(todayStats.total_data_ops) }}</div>
      </div>
    </div>

    <!-- 两级防刷卡片：平台全局总上限 + 统一单用户上限 -->
    <div class="grid grid-cols-1 lg:grid-cols-2 gap-4">
      <!-- 1. 平台全局总上限 -->
      <div class="rounded-lg border p-4 space-y-3.5" style="border-color: var(--border-line)">
        <div class="flex items-center gap-2 border-b pb-2.5" style="border-color: var(--border-line)">
          <Globe class="w-4 h-4 text-blue-500 shrink-0" />
          <div>
            <div class="text-xs font-semibold">平台全局总上限</div>
            <div class="text-[11px]" style="color: var(--text-muted)">全站所有用户与全部应用合并统计，兜底保护服务器与出口带宽</div>
          </div>
        </div>

        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <FormField label="每秒最大请求数（QPS）" hint="全站瞬时并发频率上限，0 不限">
            <input v-model.number="form.global.max_qps" type="number" min="0" step="10" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="每日最大请求次数" hint="函数 + 静态 + 存储请求合计，0 不限">
            <input v-model.number="form.global.max_daily_requests" type="number" min="0" step="10000" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="每日最大总出网流量（MB）" hint="函数 + 存储 + 静态出网合并，0 不限">
            <input v-model.number="form.global.max_daily_egress_mb" type="number" min="0" step="1024" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="每日最大云函数算力（GBs）" hint="防死循环/长耗时占满算力，0 不限">
            <input v-model.number="form.global.max_daily_fn_gbs" type="number" min="0" step="1000" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="每日最大数据读写量（RU+WU）" hint="KV / 集合 / SQL 读写合并，0 不限" class="sm:col-span-2">
            <input v-model.number="form.global.max_daily_data_ops" type="number" min="0" step="10000" class="deck-input font-mono-num" />
          </FormField>
        </div>
      </div>

      <!-- 2. 统一单用户上限 -->
      <div class="rounded-lg border p-4 space-y-3.5" style="border-color: var(--border-line)">
        <div class="flex items-center gap-2 border-b pb-2.5" style="border-color: var(--border-line)">
          <User class="w-4 h-4 text-emerald-500 shrink-0" />
          <div>
            <div class="text-xs font-semibold">单用户统一上限</div>
            <div class="text-[11px]" style="color: var(--text-muted)">单个账号名下所有应用合并统计，防止单用户异常拖垮全局</div>
          </div>
        </div>

        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <FormField label="每秒最大请求数（QPS）" hint="单用户瞬时请求频率上限，0 不限">
            <input v-model.number="form.per_user.max_qps" type="number" min="0" step="5" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="每日最大请求次数" hint="单用户函数 + 静态 + 存储合计，0 不限">
            <input v-model.number="form.per_user.max_daily_requests" type="number" min="0" step="10000" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="每日最大总出网流量（MB）" hint="单用户全部出网合并，0 不限">
            <input v-model.number="form.per_user.max_daily_egress_mb" type="number" min="0" step="1024" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="每日最大云函数算力（GBs）" hint="单用户每日函数算力上限，0 不限">
            <input v-model.number="form.per_user.max_daily_fn_gbs" type="number" min="0" step="1000" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="每日最大数据读写量（RU+WU）" hint="单用户每日数据读写合并，0 不限" class="sm:col-span-2">
            <input v-model.number="form.per_user.max_daily_data_ops" type="number" min="0" step="10000" class="deck-input font-mono-num" />
          </FormField>
        </div>
      </div>
    </div>

    <div class="flex justify-end pt-3 border-t" style="border-color: var(--border-line)">
      <button type="button" class="deck-btn deck-btn-primary" :disabled="saving" @click="handleSave">
        {{ saving ? '保存中...' : '保存防刷保护配置' }}
      </button>
    </div>
  </div>
</template>
