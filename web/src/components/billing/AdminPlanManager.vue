<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue';
import { Plus, RefreshCw } from 'lucide-vue-next';
import {
  listAdminBillingPlansApi,
  saveAdminBillingPlanApi,
} from '@/api/billing';
import {
  MICRO_PER_YUAN,
  formatQuotaCount,
  formatQuotaMB,
  type BillingPlanItem,
} from '@/types/billing';
import { useToast } from '@/composables/useToast';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';

const toast = useToast();
const loading = ref(false);
const plans = ref<BillingPlanItem[]>([]);

const modalOpen = ref(false);
const saving = ref(false);
const priceYuan = ref(0);
const form = reactive({
  id: 0,
  code: '',
  name: '',
  description: '',
  sort_order: 10,
  is_public: true,
  is_enabled: true,
  quota_monthly_vcpu_sec: 0,
  quota_monthly_gbs: 0,
  quota_monthly_invocations: 0,
  quota_monthly_fn_egress_mb: 0,
  quota_db_storage_mb: 0,
  quota_daily_ru: 0,
  quota_daily_wu: 0,
  quota_db_collections: 100,
  quota_db_indexes: 400,
  quota_cloud_storage_mb: 0,
  quota_monthly_storage_download_ops: 0,
  quota_monthly_storage_upload_ops: 0,
  quota_monthly_storage_egress_mb: 0,
  quota_static_storage_mb: 0,
  quota_monthly_static_egress_mb: 0,
  allow_pg_direct: false,
});

async function loadPlans() {
  loading.value = true;
  try {
    const res = await listAdminBillingPlansApi();
    plans.value = res.items || [];
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载套餐模板失败');
  } finally {
    loading.value = false;
  }
}

function openCreate() {
  Object.assign(form, {
    id: 0,
    code: '',
    name: '',
    description: '',
    sort_order: (plans.value.length + 1) * 10,
    is_public: true,
    is_enabled: true,
    quota_monthly_vcpu_sec: 20000,
    quota_monthly_gbs: 10000,
    quota_monthly_invocations: 150000,
    quota_monthly_fn_egress_mb: 1024,
    quota_db_storage_mb: 2048,
    quota_daily_ru: 50000,
    quota_daily_wu: 30000,
    quota_db_collections: 100,
    quota_db_indexes: 400,
    quota_cloud_storage_mb: 8192,
    quota_monthly_storage_download_ops: 100000,
    quota_monthly_storage_upload_ops: 50000,
    quota_monthly_storage_egress_mb: 2048,
    quota_static_storage_mb: 8192,
    quota_monthly_static_egress_mb: 2048,
    allow_pg_direct: true,
  });
  priceYuan.value = 5;
  modalOpen.value = true;
}

function openEdit(p: BillingPlanItem) {
  Object.assign(form, {
    id: p.id,
    code: p.code,
    name: p.name,
    description: p.description,
    sort_order: p.sort_order,
    is_public: p.is_public,
    is_enabled: p.is_enabled,
    quota_monthly_vcpu_sec: p.quota_monthly_vcpu_sec,
    quota_monthly_gbs: p.quota_monthly_gbs,
    quota_monthly_invocations: p.quota_monthly_invocations,
    quota_monthly_fn_egress_mb: p.quota_monthly_fn_egress_mb,
    quota_db_storage_mb: p.quota_db_storage_mb,
    quota_daily_ru: p.quota_daily_ru,
    quota_daily_wu: p.quota_daily_wu,
    quota_db_collections: p.quota_db_collections,
    quota_db_indexes: p.quota_db_indexes,
    quota_cloud_storage_mb: p.quota_cloud_storage_mb,
    quota_monthly_storage_download_ops: p.quota_monthly_storage_download_ops,
    quota_monthly_storage_upload_ops: p.quota_monthly_storage_upload_ops,
    quota_monthly_storage_egress_mb: p.quota_monthly_storage_egress_mb,
    quota_static_storage_mb: p.quota_static_storage_mb,
    quota_monthly_static_egress_mb: p.quota_monthly_static_egress_mb,
    allow_pg_direct: Boolean(p.allow_pg_direct),
  });
  priceYuan.value = Number(((p.price_month_micro || 0) / MICRO_PER_YUAN).toFixed(2));
  modalOpen.value = true;
}

async function submitPlan() {
  saving.value = true;
  try {
    await saveAdminBillingPlanApi({
      ...form,
      price_month_micro: Math.round((Number(priceYuan.value) || 0) * MICRO_PER_YUAN),
    });
    modalOpen.value = false;
    toast.success('包月套餐模板已保存');
    await loadPlans();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存套餐模板失败');
  } finally {
    saving.value = false;
  }
}

function fmtPrice(micro: number): string {
  if (!micro) return '免费';
  return `¥${(micro / MICRO_PER_YUAN).toFixed(2).replace(/\.00$/, '')}/月`;
}

const fmtCount = (n: number) => formatQuotaCount(n, '0');
const fmtMB = (mb: number) => formatQuotaMB(mb, '0 MB');

onMounted(() => void loadPlans());
defineExpose({ reload: loadPlans, plans });
</script>

<template>
  <div class="deck-card p-4 space-y-4">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div>
        <h3 class="text-sm font-semibold">包月套餐模板（应用级订阅）</h3>
        <p class="text-xs mt-0.5" style="color: var(--text-muted)">
          修改模板仅影响后续新建应用或升级续订，已生效在期应用的配额按购买时刻快照锁定。
        </p>
      </div>
      <div class="flex items-center gap-2">
        <button type="button" class="deck-btn deck-btn-sm" :disabled="loading" @click="loadPlans">
          <RefreshCw class="size-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
        <button type="button" class="deck-btn deck-btn-sm deck-btn-primary" @click="openCreate">
          <Plus class="size-3.5" />
          新建套餐
        </button>
      </div>
    </div>

    <div class="overflow-x-auto">
      <table class="deck-table w-full text-xs">
        <thead>
          <tr>
            <th>套餐名称</th>
            <th>售价</th>
            <th>状态</th>
            <th>云函数（月）</th>
            <th>云数据库</th>
            <th>内置云存储（月）</th>
            <th>前端托管（月）</th>
            <th class="text-right">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="p in plans" :key="p.id">
            <td>
              <div class="font-semibold">{{ p.name }}</div>
              <div class="text-[11px]" style="color: var(--text-muted)">{{ p.code }} · 排序 {{ p.sort_order }}</div>
            </td>
            <td class="font-mono-num font-semibold">{{ fmtPrice(p.price_month_micro) }}</td>
            <td>
              <StatusBadge :value="p.is_enabled ? 'enabled' : 'disabled'" :label="p.is_enabled ? (p.is_public ? '公开上架' : '仅后台分配') : '已停用'" />
            </td>
            <td class="font-mono-num">
              {{ fmtCount(p.quota_monthly_vcpu_sec) }} vCPUs / {{ fmtCount(p.quota_monthly_gbs) }} GBs / {{ fmtCount(p.quota_monthly_invocations) }}次 / {{ fmtMB(p.quota_monthly_fn_egress_mb) }}
            </td>
            <td class="font-mono-num">
              <div>{{ fmtMB(p.quota_db_storage_mb) }} · 日{{ fmtCount(p.quota_daily_ru) }}RU/{{ fmtCount(p.quota_daily_wu) }}WU · {{ p.quota_db_collections }}表/{{ p.quota_db_indexes }}索引</div>
              <div class="text-[11px] mt-0.5" :style="{ color: p.allow_pg_direct ? 'var(--accent)' : 'var(--text-muted)' }">
                {{ p.allow_pg_direct ? '支持 PG 直连（DATABASE_URL）' : '仅 HTTP SQL 代理' }}
              </div>
            </td>
            <td class="font-mono-num">
              {{ fmtMB(p.quota_cloud_storage_mb) }} · 下{{ fmtCount(p.quota_monthly_storage_download_ops) }}/上{{ fmtCount(p.quota_monthly_storage_upload_ops) }} · {{ fmtMB(p.quota_monthly_storage_egress_mb) }}
            </td>
            <td class="font-mono-num">
              {{ fmtMB(p.quota_static_storage_mb) }} · {{ fmtMB(p.quota_monthly_static_egress_mb) }}
            </td>
            <td class="text-right">
              <button type="button" class="deck-btn deck-btn-sm" @click="openEdit(p)">编辑</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <BaseModal
      :open="modalOpen"
      :title="form.id ? `编辑套餐模板：${form.name}` : '新建包月套餐模板'"
      width="lg"
      @close="modalOpen = false"
    >
      <div class="space-y-4">
        <div class="grid grid-cols-1 sm:grid-cols-4 gap-3">
          <FormField label="套餐编码">
            <input v-model="form.code" type="text" class="deck-input font-mono" :disabled="form.id > 0" placeholder="如 basic" />
          </FormField>
          <FormField label="套餐名称">
            <input v-model="form.name" type="text" class="deck-input" placeholder="如 基础版" />
          </FormField>
          <FormField label="售价（元/月）">
            <input v-model.number="priceYuan" type="number" min="0" step="1" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="排序权重">
            <input v-model.number="form.sort_order" type="number" class="deck-input font-mono-num" />
          </FormField>
        </div>
        <FormField label="套餐说明">
          <input v-model="form.description" type="text" class="deck-input" />
        </FormField>
        <div class="flex flex-wrap gap-5 text-xs">
          <label class="flex items-center gap-1.5 cursor-pointer">
            <input v-model="form.is_public" type="checkbox" />
            <span>公开展示允许用户自助开通</span>
          </label>
          <label class="flex items-center gap-1.5 cursor-pointer">
            <input v-model="form.is_enabled" type="checkbox" />
            <span>启用该套餐档位</span>
          </label>
          <label class="flex items-center gap-1.5 cursor-pointer">
            <input v-model="form.allow_pg_direct" type="checkbox" />
            <span>允许 PG 数据库直连（注入 DATABASE_URL，按原生统计增量计费并联动欠费封号）</span>
          </label>
        </div>

        <div class="grid grid-cols-1 sm:grid-cols-3 gap-3 pt-2 border-t" style="border-color: var(--border-line)">
          <FormField label="云函数 CPU（vCPUs/月）"><input v-model.number="form.quota_monthly_vcpu_sec" type="number" min="0" class="deck-input font-mono-num" /></FormField>
          <FormField label="云函数内存（GBs/月）"><input v-model.number="form.quota_monthly_gbs" type="number" min="0" class="deck-input font-mono-num" /></FormField>
          <FormField label="云函数调用（次/月）"><input v-model.number="form.quota_monthly_invocations" type="number" min="0" class="deck-input font-mono-num" /></FormField>
          <FormField label="云函数出网（MB/月）"><input v-model.number="form.quota_monthly_fn_egress_mb" type="number" min="0" class="deck-input font-mono-num" /></FormField>

          <FormField label="数据库容量（MB）"><input v-model.number="form.quota_db_storage_mb" type="number" min="0" class="deck-input font-mono-num" /></FormField>
          <FormField label="数据库读操作（RU/天）"><input v-model.number="form.quota_daily_ru" type="number" min="0" class="deck-input font-mono-num" /></FormField>
          <FormField label="数据库写操作（WU/天）"><input v-model.number="form.quota_daily_wu" type="number" min="0" class="deck-input font-mono-num" /></FormField>
          <FormField label="集合/数据表数（个）"><input v-model.number="form.quota_db_collections" type="number" min="0" class="deck-input font-mono-num" /></FormField>
          <FormField label="索引数量（个）"><input v-model.number="form.quota_db_indexes" type="number" min="0" class="deck-input font-mono-num" /></FormField>

          <FormField label="云存储容量（MB）"><input v-model.number="form.quota_cloud_storage_mb" type="number" min="0" class="deck-input font-mono-num" /></FormField>
          <FormField label="云存储下载（次/月）"><input v-model.number="form.quota_monthly_storage_download_ops" type="number" min="0" class="deck-input font-mono-num" /></FormField>
          <FormField label="云存储上传（次/月）"><input v-model.number="form.quota_monthly_storage_upload_ops" type="number" min="0" class="deck-input font-mono-num" /></FormField>
          <FormField label="云存储出网（MB/月）"><input v-model.number="form.quota_monthly_storage_egress_mb" type="number" min="0" class="deck-input font-mono-num" /></FormField>

          <FormField label="前端托管容量（MB）"><input v-model.number="form.quota_static_storage_mb" type="number" min="0" class="deck-input font-mono-num" /></FormField>
          <FormField label="前端托管流量（MB/月）"><input v-model.number="form.quota_monthly_static_egress_mb" type="number" min="0" class="deck-input font-mono-num" /></FormField>
        </div>
      </div>

      <template #footer>
        <button type="button" class="deck-btn" @click="modalOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="saving" @click="submitPlan">
          {{ saving ? '保存中...' : '保存模板' }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>
