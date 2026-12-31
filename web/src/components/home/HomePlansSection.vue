<script setup lang="ts">
import { computed } from 'vue';
import { ArrowRight, Check } from 'lucide-vue-next';
import {
  MICRO_PER_YUAN,
  formatQuotaCount,
  formatQuotaMB,
  type BillingPlanItem,
} from '@/types/billing';

const props = defineProps<{
  plans: BillingPlanItem[];
  isLoggedIn: boolean;
}>();

// 接口异常时的兜底展示（与系统默认 6 档公开套餐保持一致，保证全量呈现）
const FALLBACK_PLANS: BillingPlanItem[] = [
  {
    id: 1,
    code: 'free',
    name: '免费版',
    description: '适合个人学习、轻量原型与低频工具体验',
    price_month_micro: 0,
    sort_order: 10,
    is_public: true,
    is_enabled: true,
    quota_monthly_vcpu_sec: 2000,
    quota_monthly_gbs: 1000,
    quota_monthly_invocations: 15000,
    quota_monthly_fn_egress_mb: 1024,
    quota_db_storage_mb: 2048,
    quota_daily_ru: 500,
    quota_daily_wu: 300,
    quota_db_collections: 100,
    quota_db_indexes: 400,
    quota_cloud_storage_mb: 5120,
    quota_monthly_storage_download_ops: 2000,
    quota_monthly_storage_upload_ops: 1000,
    quota_monthly_storage_egress_mb: 1024,
    quota_static_storage_mb: 200,
    quota_monthly_static_egress_mb: 1024,
    updated_at: '',
  },
  {
    id: 2,
    code: 'basic',
    name: '基础版',
    description: '适合开发测试、个人项目与小型联机应用',
    price_month_micro: 5000000,
    sort_order: 20,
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
    quota_static_storage_mb: 512,
    quota_monthly_static_egress_mb: 2048,
    updated_at: '',
  },
  {
    id: 3,
    code: 'standard',
    name: '标准版',
    description: '适合正式上线的小型业务与活跃应用',
    price_month_micro: 24000000,
    sort_order: 30,
    is_public: true,
    is_enabled: true,
    quota_monthly_vcpu_sec: 400000,
    quota_monthly_gbs: 200000,
    quota_monthly_invocations: 3000000,
    quota_monthly_fn_egress_mb: 20480,
    quota_db_storage_mb: 3072,
    quota_daily_ru: 250000,
    quota_daily_wu: 150000,
    quota_db_collections: 100,
    quota_db_indexes: 400,
    quota_cloud_storage_mb: 10240,
    quota_monthly_storage_download_ops: 2000000,
    quota_monthly_storage_upload_ops: 1000000,
    quota_monthly_storage_egress_mb: 10240,
    quota_static_storage_mb: 1024,
    quota_monthly_static_egress_mb: 10240,
    updated_at: '',
  },
  {
    id: 4,
    code: 'pro',
    name: '专业版',
    description: '适合成长型应用与中高并发实时联机服务',
    price_month_micro: 82000000,
    sort_order: 40,
    is_public: true,
    is_enabled: true,
    quota_monthly_vcpu_sec: 800000,
    quota_monthly_gbs: 400000,
    quota_monthly_invocations: 6000000,
    quota_monthly_fn_egress_mb: 40960,
    quota_db_storage_mb: 5120,
    quota_daily_ru: 500000,
    quota_daily_wu: 300000,
    quota_db_collections: 100,
    quota_db_indexes: 400,
    quota_cloud_storage_mb: 51200,
    quota_monthly_storage_download_ops: 7500000,
    quota_monthly_storage_upload_ops: 3000000,
    quota_monthly_storage_egress_mb: 51200,
    quota_static_storage_mb: 5120,
    quota_monthly_static_egress_mb: 51200,
    updated_at: '',
  },
  {
    id: 5,
    code: 'enterprise',
    name: '企业版',
    description: '适合高流量多应用团队与商业化线上服务',
    price_month_micro: 316000000,
    sort_order: 50,
    is_public: true,
    is_enabled: true,
    quota_monthly_vcpu_sec: 3000000,
    quota_monthly_gbs: 1500000,
    quota_monthly_invocations: 24000000,
    quota_monthly_fn_egress_mb: 163840,
    quota_db_storage_mb: 10240,
    quota_daily_ru: 1500000,
    quota_daily_wu: 1000000,
    quota_db_collections: 100,
    quota_db_indexes: 400,
    quota_cloud_storage_mb: 102400,
    quota_monthly_storage_download_ops: 15000000,
    quota_monthly_storage_upload_ops: 6000000,
    quota_monthly_storage_egress_mb: 153600,
    quota_static_storage_mb: 10240,
    quota_monthly_static_egress_mb: 153600,
    updated_at: '',
  },
  {
    id: 6,
    code: 'flagship',
    name: '旗舰版',
    description: '适合超高并发峰值业务与重度存储静态托管',
    price_month_micro: 688000000,
    sort_order: 60,
    is_public: true,
    is_enabled: true,
    quota_monthly_vcpu_sec: 8000000,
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
    quota_static_storage_mb: 51200,
    quota_monthly_static_egress_mb: 512000,
    updated_at: '',
  },
  {
    id: 7,
    code: 'enterprise_plus',
    name: '企业增强版',
    description: '适合中大型商业集群、高并发实时联机与 TB 级存储流量业务',
    price_month_micro: 4999000000,
    sort_order: 70,
    is_public: true,
    is_enabled: true,
    quota_monthly_vcpu_sec: 30000000,
    quota_monthly_gbs: 15000000,
    quota_monthly_invocations: 200000000,
    quota_monthly_fn_egress_mb: 1024000,
    quota_db_storage_mb: 51200,
    quota_daily_ru: 15000000,
    quota_daily_wu: 9000000,
    quota_db_collections: 300,
    quota_db_indexes: 1200,
    quota_cloud_storage_mb: 2048000,
    quota_monthly_storage_download_ops: 100000000,
    quota_monthly_storage_upload_ops: 40000000,
    quota_monthly_storage_egress_mb: 4096000,
    quota_static_storage_mb: 102400,
    quota_monthly_static_egress_mb: 4096000,
    updated_at: '',
  },
  {
    id: 8,
    code: 'team_advanced',
    name: '团队进阶版',
    description: '适合多业务线并行、千万级日活与大规模数据读写场景',
    price_month_micro: 9999000000,
    sort_order: 80,
    is_public: true,
    is_enabled: true,
    quota_monthly_vcpu_sec: 40000000,
    quota_monthly_gbs: 20000000,
    quota_monthly_invocations: 400000000,
    quota_monthly_fn_egress_mb: 1536000,
    quota_db_storage_mb: 102400,
    quota_daily_ru: 30000000,
    quota_daily_wu: 18000000,
    quota_db_collections: 300,
    quota_db_indexes: 1200,
    quota_cloud_storage_mb: 3072000,
    quota_monthly_storage_download_ops: 200000000,
    quota_monthly_storage_upload_ops: 80000000,
    quota_monthly_storage_egress_mb: 5120000,
    quota_static_storage_mb: 153600,
    quota_monthly_static_egress_mb: 5120000,
    updated_at: '',
  },
  {
    id: 9,
    code: 'team_flagship',
    name: '团队旗舰版',
    description: '适合超大型商业平台、亿级月调用与高频多媒体分发业务',
    price_month_micro: 19999000000,
    sort_order: 90,
    is_public: true,
    is_enabled: true,
    quota_monthly_vcpu_sec: 80000000,
    quota_monthly_gbs: 40000000,
    quota_monthly_invocations: 800000000,
    quota_monthly_fn_egress_mb: 2560000,
    quota_db_storage_mb: 204800,
    quota_daily_ru: 60000000,
    quota_daily_wu: 36000000,
    quota_db_collections: 300,
    quota_db_indexes: 1200,
    quota_cloud_storage_mb: 5120000,
    quota_monthly_storage_download_ops: 400000000,
    quota_monthly_storage_upload_ops: 160000000,
    quota_monthly_storage_egress_mb: 8192000,
    quota_static_storage_mb: 256000,
    quota_monthly_static_egress_mb: 8192000,
    updated_at: '',
  },
  {
    id: 10,
    code: 'enterprise_ultimate',
    name: '企业至尊版',
    description: '适合集团级峰值算力、十亿级调用与 10TB 级分发流量旗舰场景',
    price_month_micro: 29999000000,
    sort_order: 100,
    is_public: true,
    is_enabled: true,
    quota_monthly_vcpu_sec: 120000000,
    quota_monthly_gbs: 60000000,
    quota_monthly_invocations: 1000000000,
    quota_monthly_fn_egress_mb: 4096000,
    quota_db_storage_mb: 307200,
    quota_daily_ru: 100000000,
    quota_daily_wu: 60000000,
    quota_db_collections: 300,
    quota_db_indexes: 1200,
    quota_cloud_storage_mb: 8192000,
    quota_monthly_storage_download_ops: 600000000,
    quota_monthly_storage_upload_ops: 250000000,
    quota_monthly_storage_egress_mb: 10240000,
    quota_static_storage_mb: 512000,
    quota_monthly_static_egress_mb: 10240000,
    updated_at: '',
  },
];

// 完整展示全部公开启用的套餐（按 sort_order 升序，不做截断）
const displayPlans = computed(() => {
  const live = props.plans
    .filter((p) => p.is_public && p.is_enabled)
    .slice()
    .sort((a, b) => a.sort_order - b.sort_order || a.id - b.id);
  return live.length > 0 ? live : FALLBACK_PLANS;
});

function isRecommended(plan: BillingPlanItem): boolean {
  return plan.code === 'standard';
}

function formatPriceNumber(micro: number): string {
  if (!micro || micro <= 0) return '0';
  const y = micro / MICRO_PER_YUAN;
  return Number.isInteger(y) ? String(y) : y.toFixed(2);
}

const formatCount = (n: number) => formatQuotaCount(n);
const formatMB = (mb: number) => formatQuotaMB(mb);
</script>

<template>
  <section id="plans" class="plans-band">
    <div class="band-container">
      <div class="band-head">
        <h2>透明套餐，覆盖从个人原型到商业高并发</h2>
        <p>
          全量展示平台全部 {{ displayPlans.length }} 档应用级包月套餐，支持随时升级（补差价）与降级（剩余天数折算退还）。
          付费套餐不限应用数量，单应用可独立开关「超额自动转按量」。
        </p>
      </div>

      <div class="plans-grid">
        <article
          v-for="plan in displayPlans"
          :key="plan.id"
          class="plan-card"
          :class="{ recommended: isRecommended(plan) }"
        >
          <div class="plan-top">
            <div class="plan-name-row">
              <h3>{{ plan.name }}</h3>
              <span v-if="isRecommended(plan)" class="recommend-tag">推荐方案</span>
              <span v-else-if="plan.price_month_micro <= 0" class="free-tag">入门体验</span>
            </div>
            <p class="plan-desc">{{ plan.description || '为应用提供稳定、透明的云运行与存储资源。' }}</p>
            <div class="plan-price">
              <span class="price-currency">¥</span>
              <strong class="price-amount">{{ formatPriceNumber(plan.price_month_micro) }}</strong>
              <span class="price-unit">/ 月</span>
            </div>
          </div>

          <dl class="plan-specs">
            <div class="spec-row">
              <dt>云函数算力（CPU / 内存）</dt>
              <dd>{{ formatCount(plan.quota_monthly_vcpu_sec) }} vCPUs · {{ formatCount(plan.quota_monthly_gbs) }} GBs</dd>
            </div>
            <div class="spec-row">
              <dt>云函数调用</dt>
              <dd>{{ formatCount(plan.quota_monthly_invocations) }} 次 / 月</dd>
            </div>
            <div class="spec-row">
              <dt>云函数出网流量</dt>
              <dd>{{ formatMB(plan.quota_monthly_fn_egress_mb) }} / 月</dd>
            </div>
            <div class="spec-row">
              <dt>云数据库容量（PG / KV）</dt>
              <dd>{{ formatMB(plan.quota_db_storage_mb) }}</dd>
            </div>
            <div class="spec-row">
              <dt>数据库每日读写（PG / KV）</dt>
              <dd>{{ formatCount(plan.quota_daily_ru) }} RU / {{ formatCount(plan.quota_daily_wu) }} WU</dd>
            </div>
            <div class="spec-row">
              <dt>内置云存储</dt>
              <dd>{{ formatMB(plan.quota_cloud_storage_mb) }}（流量 {{ formatMB(plan.quota_monthly_storage_egress_mb) }}）</dd>
            </div>
            <div class="spec-row">
              <dt>前端网页托管</dt>
              <dd>{{ formatMB(plan.quota_static_storage_mb) }}（流量 {{ formatMB(plan.quota_monthly_static_egress_mb) }}）</dd>
            </div>
          </dl>

          <div class="plan-perks">
            <span>
              <Check class="size-4 perk-icon" />
              {{ plan.price_month_micro > 0 ? '收费套餐不限创建应用数' : '免费体验完整开发闭环' }}
            </span>
            <span>
              <Check class="size-4 perk-icon" />
              云函数并发去重计费，不含冷启动等待
            </span>
          </div>

          <RouterLink
            :to="isLoggedIn ? '/apps' : '/login'"
            class="plan-cta"
            :class="{ primary: isRecommended(plan) }"
          >
            <span>{{ isLoggedIn ? '前往控制台选用' : plan.price_month_micro > 0 ? '登录开通此套餐' : '免费开始使用' }}</span>
            <ArrowRight class="size-4" />
          </RouterLink>
        </article>
      </div>

      <div class="plans-footnote">
        <strong>计费与额度说明</strong>
        <p>
          每个应用独立绑定套餐并核算额度；云函数采用同应用并发去重算法，多条 WebSocket/HTTP 并发共享容器仅计 1 份算力，冷启动等待不计费。
          套餐用满后默认直接拦截以防产生意外账单，需要不中断服务时可在应用概况页一键开启「超额转按量」。
        </p>
      </div>
    </div>
  </section>
</template>

<style scoped>
.plans-band {
  padding: 92px 0;
  background: #f7f9fc;
  border-top: 1px solid #e2e8f0;
  border-bottom: 1px solid #e2e8f0;
}

.band-container {
  width: 100%;
  padding: 0 clamp(20px, 3vw, 48px);
}

.band-head {
  width: 100%;
  margin: 0 0 52px;
  text-align: center;
}

.band-head h2 {
  margin: 0;
  font-size: clamp(26px, 2.8vw, 34px);
  font-weight: 700;
  line-height: 1.25;
  letter-spacing: -0.02em;
  color: #0f172a;
}

.band-head p {
  margin: 14px 0 0;
  font-size: 16px;
  line-height: 1.7;
  color: #475569;
}

.plans-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 24px;
}

@media (min-width: 1520px) {
  .plans-grid {
    grid-template-columns: repeat(4, minmax(0, 1fr));
  }
}

@media (min-width: 1920px) {
  .plans-grid {
    grid-template-columns: repeat(5, minmax(0, 1fr));
  }
}

.plan-card {
  display: flex;
  flex-direction: column;
  padding: 28px;
  background: #ffffff;
  border: 1px solid #e2e8f0;
  border-radius: 16px;
  box-shadow: 0 4px 18px rgba(15, 23, 42, 0.03);
}

.plan-card.recommended {
  border-color: #2563eb;
  box-shadow:
    0 12px 32px rgba(29, 78, 216, 0.1),
    0 0 0 1px rgba(37, 99, 235, 0.18);
}

.plan-name-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.plan-name-row h3 {
  margin: 0;
  font-size: 18px;
  font-weight: 600;
  color: #0f172a;
}

.recommend-tag {
  padding: 3px 10px;
  border-radius: 999px;
  background: #1d4ed8;
  color: #ffffff;
  font-size: 13px;
  font-weight: 500;
}

.free-tag {
  padding: 3px 10px;
  border-radius: 999px;
  background: #eff6ff;
  border: 1px solid #dbeafe;
  color: #1d4ed8;
  font-size: 13px;
  font-weight: 500;
}

.plan-desc {
  margin: 10px 0 0;
  min-height: 46px;
  font-size: 14px;
  line-height: 1.6;
  color: #64748b;
}

.plan-price {
  display: flex;
  align-items: baseline;
  gap: 3px;
  margin-top: 18px;
  padding-bottom: 20px;
  border-bottom: 1px solid #eef2f7;
}

.price-currency {
  font-size: 18px;
  font-weight: 600;
  color: #0f172a;
}

.price-amount {
  font-size: 32px;
  font-weight: 700;
  line-height: 1;
  font-family: var(--mono);
  letter-spacing: -0.02em;
  color: #0f172a;
}

.price-unit {
  margin-left: 4px;
  font-size: 14px;
  color: #64748b;
}

.plan-specs {
  margin: 18px 0 0;
  display: flex;
  flex-direction: column;
  gap: 10px;
  flex: 1;
}

.spec-row {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
  font-size: 14px;
  line-height: 1.5;
}

.spec-row dt {
  color: #64748b;
  flex-shrink: 0;
}

.spec-row dd {
  margin: 0;
  color: #0f172a;
  font-weight: 500;
  font-family: var(--mono);
  text-align: right;
}

.plan-perks {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-top: 18px;
  padding-top: 16px;
  border-top: 1px solid #eef2f7;
  font-size: 13px;
  color: #475569;
}

.plan-perks span {
  display: flex;
  align-items: center;
  gap: 8px;
}

.perk-icon {
  color: #1d4ed8;
  flex-shrink: 0;
}

.plan-cta {
  margin-top: 22px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  width: 100%;
  padding: 11px 16px;
  border-radius: 10px;
  border: 1px solid #cbd5e1;
  background: #ffffff;
  color: #0f172a;
  font-size: 14px;
  font-weight: 600;
  text-decoration: none;
  transition: background-color 0.15s ease, border-color 0.15s ease, color 0.15s ease;
}

.plan-cta:hover {
  background: #f8fafc;
  border-color: #94a3b8;
}

.plan-cta.primary {
  background: #1d4ed8;
  border-color: #1d4ed8;
  color: #ffffff;
}

.plan-cta.primary:hover {
  background: #1e40af;
  border-color: #1e40af;
}

.plans-footnote {
  margin-top: 32px;
  padding: 20px 24px;
  background: #ffffff;
  border: 1px solid #dbe4f0;
  border-radius: 12px;
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 10px 20px;
}

.plans-footnote strong {
  font-size: 14px;
  font-weight: 600;
  color: #1d4ed8;
  flex-shrink: 0;
}

.plans-footnote p {
  margin: 0;
  flex: 1;
  min-width: 260px;
  font-size: 14px;
  line-height: 1.65;
  color: #475569;
}

@media (max-width: 1060px) {
  .plans-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 680px) {
  .plans-band {
    padding: 64px 0;
  }

  .band-container {
    padding: 0 20px;
  }

  .plans-grid {
    grid-template-columns: 1fr;
  }
}
</style>
