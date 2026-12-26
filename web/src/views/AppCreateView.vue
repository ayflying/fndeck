<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue';
import { useRouter } from 'vue-router';
import { ArrowLeft, Check, CheckCircle2, Crown, Layers } from 'lucide-vue-next';
import type { NodePoolItem } from '@/types/api';
import {
  MICRO_PER_YUAN,
  formatQuotaCount,
  formatQuotaMB,
  type BillingPlanItem,
} from '@/types/billing';
import { createAppApi } from '@/api/apps';
import { listNodesApi } from '@/api/nodes';
import { getBillingPlansApi } from '@/api/billing';
import { appDetailPath } from '@/router';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';
import PageHeader from '@/components/ui/PageHeader.vue';
import FormField from '@/components/ui/FormField.vue';
import CopyBlock from '@/components/ui/CopyBlock.vue';

const router = useRouter();
const { currentWorkspace } = useSession();
const toast = useToast();

const loadingPools = ref(false);
const loadingPlans = ref(false);
const pools = ref<NodePoolItem[]>([]);
const plans = ref<BillingPlanItem[]>([]);
const creating = ref(false);
const createdAccessToken = ref('');
const createdAppId = ref(0);
const createdAppSlug = ref('');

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

async function loadPools() {
  if (!currentWorkspace.value) return;
  loadingPools.value = true;
  try {
    const res = await listNodesApi(currentWorkspace.value);
    pools.value = res.pools || [];
    if (pools.value.length > 0 && !pools.value.some((p) => p.slug === form.pool_slug)) {
      form.pool_slug = pools.value[0].slug;
    }
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载可用算力节点池失败');
  } finally {
    loadingPools.value = false;
  }
}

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

function handleSlugInput(e: Event) {
  const target = e.target as HTMLInputElement;
  form.slug = target.value.toLowerCase();
}

function formatPriceYuan(micro: number): string {
  if (!micro || micro <= 0) return '免费';
  const y = micro / MICRO_PER_YUAN;
  return Number.isInteger(y) ? `¥${y}/月` : `¥${y.toFixed(2)}/月`;
}

async function handleCreate() {
  if (!currentWorkspace.value) return;
  const normalizedSlug = form.slug.trim().toLowerCase();
  form.slug = normalizedSlug;
  if (!SLUG_RE.test(normalizedSlug) || normalizedSlug.length < 2 || normalizedSlug.length > 32) {
    toast.error('应用短名（slug）仅支持 2~32 位小写字母、数字和短横线，且不能以短横线开头或结尾');
    return;
  }
  if (!form.pool_slug) {
    toast.error('请选择目标算力节点池');
    return;
  }
  if (!form.plan_id || form.plan_id <= 0) {
    toast.error('请为该应用选择一个计费套餐');
    return;
  }
  creating.value = true;
  try {
    const res = await createAppApi(currentWorkspace.value, {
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
    createdAppSlug.value = res.app.slug;
    if (res.access_token) {
      createdAccessToken.value = res.access_token;
    } else {
      void router.push(appDetailPath(res.app.id));
    }
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '创建应用失败');
  } finally {
    creating.value = false;
  }
}

watch(currentWorkspace, () => {
  void loadPools();
});

onMounted(() => {
  void Promise.all([loadPools(), loadPlans()]);
});
</script>

<template>
  <div class="w-full flex flex-col gap-5 pb-8">
    <PageHeader
      title="创建应用"
      :subtitle="`空间 ${currentWorkspace} · 先填写应用基础信息，再于下方选择独立绑定的计费套餐`"
    >
      <template #actions>
        <RouterLink to="/apps" class="deck-btn">
          <ArrowLeft class="w-3.5 h-3.5" />
          返回应用列表
        </RouterLink>
      </template>
    </PageHeader>

    <!-- 令牌模式创建成功回执卡片 -->
    <div v-if="createdAccessToken" class="deck-panel p-6 flex flex-col gap-4 max-w-3xl">
      <div class="flex items-center gap-2 text-sm font-semibold" style="color: var(--ok)">
        <CheckCircle2 class="w-4 h-4 shrink-0" />
        <span>应用 {{ createdAppSlug }} 已创建成功！请立即保存一次性访问令牌（离开页面后不再明文展示）：</span>
      </div>
      <CopyBlock label="应用访问令牌 (X-Fndeck-Token / Bearer)" :content="createdAccessToken" />
      <div class="flex items-center gap-2.5 pt-2">
        <button
          type="button"
          class="deck-btn deck-btn-primary"
          @click="router.push(appDetailPath(createdAppId))"
        >
          进入应用工作区
        </button>
        <RouterLink to="/apps" class="deck-btn">返回应用列表</RouterLink>
      </div>
    </div>

    <form v-else class="flex flex-col gap-5" @submit.prevent="handleCreate">
      <!-- 第一步：应用基础信息（置顶，避免被众多套餐卡片遮挡） -->
      <section class="deck-panel p-5 flex flex-col gap-4">
        <div class="flex items-center justify-between gap-2 pb-3 border-b" style="border-color: var(--border-line)">
          <div class="flex items-center gap-2 text-sm font-semibold" style="color: var(--text-primary)">
            <Layers class="w-4 h-4" style="color: var(--accent)" />
            <span>1. 应用基础配置</span>
          </div>
          <span class="text-xs" style="color: var(--text-muted)">
            创建后自动分配独立泛域名与内置数据访问令牌
          </span>
        </div>

        <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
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
          <FormField label="目标算力节点池" required>
            <select v-model="form.pool_slug" class="deck-select" required :disabled="loadingPools">
              <option v-if="pools.length === 0" value="">暂无可用节点池</option>
              <option v-for="p in pools" :key="p.id" :value="p.slug">
                {{ p.name }} ({{ p.driver_type }})
              </option>
            </select>
          </FormField>
        </div>

        <div class="grid grid-cols-1 md:grid-cols-3 gap-4">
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

        <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
          <FormField label="最小实例数（0 为空闲缩容到零）">
            <input v-model.number="form.min_scale" type="number" min="0" max="20" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="最大实例数（1~20，Docker 与 K3s 均支持自动扩缩）">
            <input v-model.number="form.max_scale" type="number" min="1" max="20" class="deck-input font-mono-num" />
          </FormField>
        </div>

        <label class="flex items-center gap-2 text-xs cursor-pointer pt-1">
          <input v-model="form.enable_postgres" type="checkbox" />
          <span>同时开通独立 PostgreSQL Schema（支持免驱动 /data/v1/sql 与 DATABASE_URL）</span>
        </label>
      </section>

      <!-- 第二步：选择应用套餐（置于下方宽屏铺展，便于浏览对比多档套餐） -->
      <section class="deck-panel p-5 flex flex-col gap-4">
        <div class="flex flex-wrap items-center justify-between gap-2 pb-3 border-b" style="border-color: var(--border-line)">
          <div class="flex items-center gap-2 text-sm font-semibold" style="color: var(--text-primary)">
            <Crown class="w-4 h-4 text-amber-500" />
            <span>2. 选择应用套餐（必选，独立绑定到本应用）</span>
          </div>
          <span class="text-xs" style="color: var(--text-muted)">
            每个应用独立计量与扣费，默认提供免费版（本平台无纯按量套餐）
          </span>
        </div>

        <div v-if="loadingPlans && plans.length === 0" class="py-8 text-center text-xs" style="color: var(--text-muted)">
          正在加载可选套餐...
        </div>

        <div v-else class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4 gap-3">
          <button
            v-for="p in plans"
            :key="p.id"
            type="button"
            class="text-left rounded-lg border p-3.5 transition-colors cursor-pointer space-y-2"
            :style="{
              borderColor: form.plan_id === p.id ? 'var(--accent)' : 'var(--border-line)',
              background: form.plan_id === p.id ? 'var(--bg-subtle)' : 'transparent',
            }"
            @click="form.plan_id = p.id"
          >
            <div class="flex items-center justify-between gap-2">
              <span class="text-sm font-semibold flex items-center gap-1.5" style="color: var(--text-primary)">
                <Check v-if="form.plan_id === p.id" class="w-4 h-4 shrink-0" style="color: var(--accent)" />
                {{ p.name }}
              </span>
              <span class="text-sm font-bold font-mono-num shrink-0" style="color: var(--accent)">
                {{ formatPriceYuan(p.price_month_micro) }}
              </span>
            </div>
            <div class="text-[11px] leading-relaxed font-mono-num space-y-0.5" style="color: var(--text-muted)">
              <div>函数 {{ formatQuotaCount(p.quota_monthly_vcpu_sec) }} vCPUs · {{ formatQuotaCount(p.quota_monthly_gbs) }} GBs / {{ formatQuotaCount(p.quota_monthly_invocations) }}次</div>
              <div>数据 {{ formatQuotaMB(p.quota_db_storage_mb) }} · 日 {{ formatQuotaCount(p.quota_daily_ru) }}RU / {{ formatQuotaCount(p.quota_daily_wu) }}WU</div>
              <div>存储 {{ formatQuotaMB(p.quota_cloud_storage_mb) }} · 托管 {{ formatQuotaMB(p.quota_static_storage_mb) }}</div>
            </div>
          </button>
        </div>

        <!-- 超额转按量开关 -->
        <div
          class="rounded-lg border p-3.5 flex flex-col gap-1.5"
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
      </section>

      <!-- 底部吸底提交栏：实时展示已选配置摘要与提交按钮 -->
      <div
        class="sticky bottom-3 z-20 deck-panel px-5 py-3.5 flex flex-wrap items-center justify-between gap-3 shadow-lg"
      >
        <div class="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs" style="color: var(--text-muted)">
          <span>
            应用：<strong class="font-mono-num" style="color: var(--text-primary)">{{ form.slug.trim() || '未填写' }}</strong>
          </span>
          <span>
            套餐：<strong style="color: var(--text-primary)">{{ selectedPlan?.name || '未选择' }}</strong>
            <span v-if="selectedPlan" class="ml-1 font-mono-num font-semibold" style="color: var(--accent)">
              ({{ formatPriceYuan(selectedPlan.price_month_micro) }})
            </span>
          </span>
          <span>
            节点池：<strong class="font-mono-num" style="color: var(--text-primary)">{{ form.pool_slug || '-' }}</strong>
          </span>
        </div>
        <div class="flex items-center gap-2.5">
          <RouterLink to="/apps" class="deck-btn">取消</RouterLink>
          <button
            type="submit"
            class="deck-btn deck-btn-primary"
            :disabled="creating || !form.plan_id || !form.pool_slug || !!slugError"
          >
            {{
              creating
                ? '创建中...'
                : selectedPlan && selectedPlan.price_month_micro > 0
                  ? `确认支付 ${formatPriceYuan(selectedPlan.price_month_micro)} 并创建`
                  : '确认创建应用'
            }}
          </button>
        </div>
      </div>
    </form>
  </div>
</template>
