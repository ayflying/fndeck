<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue';
import { Check, Crown } from 'lucide-vue-next';
import type { AppItem, NodePoolItem } from '@/types/api';
import { MICRO_PER_YUAN, type BillingPlanItem } from '@/types/billing';
import { createAppApi } from '@/api/apps';
import { getBillingPlansApi } from '@/api/billing';
import { useToast } from '@/composables/useToast';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';
import CopyBlock from '@/components/ui/CopyBlock.vue';

const props = defineProps<{
  open: boolean;
  workspace: string;
  pools: NodePoolItem[];
}>();

const emit = defineEmits<{
  (e: 'close'): void;
  (e: 'created', app: AppItem, hasToken: boolean): void;
  (e: 'enter', appId: number): void;
}>();

const toast = useToast();
const loadingPlans = ref(false);
const plans = ref<BillingPlanItem[]>([]);
const creating = ref(false);
const createdAccessToken = ref('');
const createdAppId = ref(0);

const form = reactive({
  plan_id: 0,
  overage_payg: false,
  slug: '',
  pool_slug: '',
  mode: 'code',
  runtime: 'node',
  auth_mode: 'public',
  enable_postgres: false,
  min_scale: 0,
  max_scale: 5,
});

const SLUG_RE = /^[a-z0-9][a-z0-9-]*[a-z0-9]$/;

const slugError = computed(() => {
  const s = form.slug.trim();
  if (!s) return '';
  if (s.length < 2 || s.length > 32) return '应用短名需为 2~32 位字符';
  if (!SLUG_RE.test(s)) return '仅支持小写字母、数字和短横线，且不能以短横线开头或结尾';
  return '';
});

const selectedPlan = computed(() => plans.value.find((p) => p.id === form.plan_id) || null);

async function loadPlans() {
  loadingPlans.value = true;
  try {
    const res = await getBillingPlansApi();
    plans.value = res.plans || [];
    if (plans.value.length > 0 && !plans.value.some((p) => p.id === form.plan_id)) {
      const freePlan = plans.value.find((p) => p.code === 'free' || p.price_month_micro === 0);
      form.plan_id = freePlan ? freePlan.id : plans.value[0].id;
    }
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载可选套餐列表失败');
  } finally {
    loadingPlans.value = false;
  }
}

watch(
  () => props.open,
  (isOpen) => {
    if (!isOpen) return;
    form.slug = '';
    form.mode = 'code';
    form.runtime = 'node';
    form.auth_mode = 'public';
    form.enable_postgres = false;
    form.min_scale = 0;
    form.max_scale = 5;
    form.overage_payg = false;
    if (props.pools.length > 0 && !props.pools.some((p) => p.slug === form.pool_slug)) {
      form.pool_slug = props.pools[0].slug;
    }
    createdAccessToken.value = '';
    createdAppId.value = 0;
    void loadPlans();
  },
);

watch(
  () => props.pools,
  (list) => {
    if (!form.pool_slug && list.length > 0) {
      form.pool_slug = list[0].slug;
    }
  },
  { immediate: true },
);

function handleSlugInput(e: Event) {
  const target = e.target as HTMLInputElement;
  form.slug = target.value.toLowerCase();
}

function formatPriceYuan(micro: number): string {
  if (!micro || micro <= 0) return '免费';
  const y = micro / MICRO_PER_YUAN;
  return Number.isInteger(y) ? `¥${y}/月` : `¥${y.toFixed(2)}/月`;
}

function formatQuotaCount(n: number): string {
  if (!n || n <= 0) return '不限';
  if (n >= 10000) return `${(n / 10000).toFixed(2).replace(/\.?0+$/, '')}万`;
  return n.toLocaleString('zh-CN');
}

function formatQuotaMB(mb: number): string {
  if (!mb || mb <= 0) return '不限';
  if (mb >= 1024) return `${(mb / 1024).toFixed(2).replace(/\.?0+$/, '')}GB`;
  return `${mb}MB`;
}

async function handleCreate() {
  if (!props.workspace) return;
  if (!form.plan_id || form.plan_id <= 0) {
    toast.error('请先为该应用选择一个套餐');
    return;
  }
  const normalizedSlug = form.slug.trim().toLowerCase();
  form.slug = normalizedSlug;
  if (!SLUG_RE.test(normalizedSlug) || normalizedSlug.length < 2 || normalizedSlug.length > 32) {
    toast.error('应用短名（slug）仅支持 2~32 位小写字母、数字和短横线，且不能以短横线开头或结尾');
    return;
  }
  creating.value = true;
  try {
    const res = await createAppApi(props.workspace, {
      slug: normalizedSlug,
      pool_slug: form.pool_slug,
      plan_id: form.plan_id,
      overage_payg: form.overage_payg,
      mode: form.mode,
      runtime: form.mode === 'code' ? form.runtime : '',
      auth_mode: form.auth_mode,
      enable_postgres: form.enable_postgres,
      scale_config: {
        min_scale: Number(form.min_scale),
        max_scale: Number(form.max_scale),
      },
    });
    toast.success(`应用 ${res.app.slug} 创建成功`);
    createdAppId.value = res.app.id;
    if (res.access_token) {
      createdAccessToken.value = res.access_token;
      emit('created', res.app, true);
    } else {
      emit('created', res.app, false);
    }
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '创建应用失败');
  } finally {
    creating.value = false;
  }
}
</script>

<template>
  <BaseModal
    :open="open"
    title="创建迷你应用"
    subtitle="请先为应用选择计费套餐（本平台无纯按量套餐），创建后自动分配独立泛域名与内置数据令牌"
    width="lg"
    @close="emit('close')"
  >
    <div v-if="createdAccessToken" class="flex flex-col gap-3">
      <p class="text-sm" style="color: var(--ok)">
        应用已创建成功！请立即保存一次性访问令牌（关闭后不再明文展示）：
      </p>
      <CopyBlock label="应用访问令牌 (X-Fndeck-Token / Bearer)" :content="createdAccessToken" />
    </div>

    <form v-else class="flex flex-col gap-4" @submit.prevent="handleCreate">
      <!-- 第一步：必选应用套餐与超额转按量开关 -->
      <div class="space-y-3">
        <div class="flex items-center justify-between gap-2">
          <div class="flex items-center gap-1.5 text-xs font-semibold" style="color: var(--text-primary)">
            <Crown class="w-3.5 h-3.5 text-amber-500" />
            <span>第一步 · 选择应用套餐（必选，独立绑定到本应用）</span>
          </div>
          <span class="text-[11px]" style="color: var(--text-muted)">
            每个应用独立计量与扣费，默认提供免费版
          </span>
        </div>

        <div v-if="loadingPlans && plans.length === 0" class="py-4 text-center text-xs" style="color: var(--text-muted)">
          正在加载可选套餐...
        </div>

        <div v-else class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-2.5">
          <button
            v-for="p in plans"
            :key="p.id"
            type="button"
            class="text-left rounded-lg border p-3 transition-colors cursor-pointer space-y-1.5"
            :style="{
              borderColor: form.plan_id === p.id ? 'var(--accent)' : 'var(--border-line)',
              background: form.plan_id === p.id ? 'var(--bg-subtle)' : 'transparent',
            }"
            @click="form.plan_id = p.id"
          >
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-semibold flex items-center gap-1" style="color: var(--text-primary)">
                <Check v-if="form.plan_id === p.id" class="w-3.5 h-3.5" style="color: var(--accent)" />
                {{ p.name }}
              </span>
              <span class="text-xs font-bold font-mono-num" style="color: var(--accent)">
                {{ formatPriceYuan(p.price_month_micro) }}
              </span>
            </div>
            <div class="text-[11px] leading-relaxed font-mono-num" style="color: var(--text-muted)">
              <div>函数 {{ formatQuotaCount(p.quota_monthly_vcpu_sec) }} vCPUs · {{ formatQuotaCount(p.quota_monthly_gbs) }} GBs / {{ formatQuotaCount(p.quota_monthly_invocations) }}次</div>
              <div>数据 {{ formatQuotaMB(p.quota_db_storage_mb) }} · 日 {{ formatQuotaCount(p.quota_daily_ru) }}RU/{{ formatQuotaCount(p.quota_daily_wu) }}WU</div>
              <div>存储 {{ formatQuotaMB(p.quota_cloud_storage_mb) }} · 托管 {{ formatQuotaMB(p.quota_static_storage_mb) }}</div>
            </div>
          </button>
        </div>

        <!-- 超额转按量开关 -->
        <div
          class="rounded-lg border p-3 flex flex-col gap-1.5"
          style="border-color: var(--border-line); background: var(--bg-subtle)"
        >
          <label class="flex items-start gap-2 text-xs cursor-pointer">
            <input v-model="form.overage_payg" type="checkbox" class="mt-0.5" />
            <span>
              <strong>套餐用超后自动转为按量计费</strong>（可随时在应用详情或计费中心切换开关）
              <span class="block text-[11px] mt-0.5" style="color: var(--text-muted)">
                关闭时：任一维度用完套餐额度即返回 HTTP 429 拦截，零超额费用；开启时：超出套餐额度的部分按平台标准按量单价计费，保障服务不中断。
              </span>
            </span>
          </label>
          <div
            v-if="selectedPlan && selectedPlan.price_month_micro > 0"
            class="text-[11px] pl-5"
            style="color: var(--warn)"
          >
            已选付费套餐「{{ selectedPlan.name }}」，创建应用时将立即从您的账户体验金/余额扣除首月费用
            {{ formatPriceYuan(selectedPlan.price_month_micro) }}。
          </div>
        </div>
      </div>

      <!-- 第二步：填写应用基础配置 -->
      <div class="border-t pt-3.5 space-y-3.5" style="border-color: var(--border-line)">
        <div class="text-xs font-semibold" style="color: var(--text-primary)">
          第二步 · 填写应用基础信息
        </div>

        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
          <FormField
            label="应用短名 (slug)"
            required
            :hint="slugError ? '' : '仅支持小写字母、数字、短横线（2~32 位，输入大写将自动转小写）'"
            :error="slugError"
          >
            <input
              :value="form.slug"
              class="deck-input font-mono-num"
              required
              placeholder="score-board"
              @input="handleSlugInput"
            />
          </FormField>
          <FormField label="目标节点池" required>
            <select v-model="form.pool_slug" class="deck-select" required>
              <option v-for="p in pools" :key="p.id" :value="p.slug">
                {{ p.name }} ({{ p.driver_type }})
              </option>
            </select>
          </FormField>
        </div>

        <div class="grid grid-cols-1 sm:grid-cols-3 gap-3.5">
          <FormField label="运行轨道" required>
            <select v-model="form.mode" class="deck-select">
              <option value="code">代码热加载 (code)</option>
              <option value="image">自定义镜像 (image)</option>
            </select>
          </FormField>
          <FormField v-if="form.mode === 'code'" label="代码运行时" required>
            <select v-model="form.runtime" class="deck-select">
              <option value="node">Node.js</option>
              <option value="bun">Bun (JS/TS)</option>
              <option value="python">Python</option>
            </select>
          </FormField>
          <FormField label="公网访问控制">
            <select v-model="form.auth_mode" class="deck-select">
              <option value="public">公开访问 (public)</option>
              <option value="token">令牌访问 (token)</option>
            </select>
          </FormField>
        </div>

        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
          <FormField label="最小实例数 (0 为缩容到零)">
            <input v-model.number="form.min_scale" type="number" min="0" max="5" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="最大实例数 (Docker 固定 1)">
            <input v-model.number="form.max_scale" type="number" min="1" max="20" class="deck-input font-mono-num" />
          </FormField>
        </div>

        <label class="flex items-center gap-2 text-xs cursor-pointer pt-1">
          <input v-model="form.enable_postgres" type="checkbox" />
          <span>同时开通独立 PostgreSQL Schema（支持免驱动 /data/v1/sql 与 DATABASE_URL）</span>
        </label>
      </div>
    </form>

    <template #footer>
      <template v-if="createdAccessToken">
        <button
          type="button"
          class="deck-btn deck-btn-primary"
          @click="emit('close'); emit('enter', createdAppId)"
        >
          进入应用工作区
        </button>
      </template>
      <template v-else>
        <button type="button" class="deck-btn" @click="emit('close')">取消</button>
        <button
          type="button"
          class="deck-btn deck-btn-primary"
          :disabled="creating || !form.plan_id || !!slugError"
          @click="handleCreate"
        >
          {{
            creating
              ? '创建中...'
              : selectedPlan && selectedPlan.price_month_micro > 0
                ? `确认支付 ${formatPriceYuan(selectedPlan.price_month_micro)} 并创建`
                : '确认创建应用'
          }}
        </button>
      </template>
    </template>
  </BaseModal>
</template>
