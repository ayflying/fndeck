<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import { ArrowRight, Boxes, LogIn, Rocket, ShieldCheck, Gauge, UserRound, Check } from 'lucide-vue-next';
import { useSession } from '@/composables/useSession';
import { getBillingPlansApi } from '@/api/billing';
import type { BillingPlanItem } from '@/types/billing';
const { user } = useSession();
const plans = ref<BillingPlanItem[]>([]);
const visiblePlans = computed(() => plans.value.filter((plan) => plan.is_public && plan.is_enabled).slice(0, 3));
onMounted(async () => {
  try { plans.value = (await getBillingPlansApi()).plans || []; } catch { /* 首页套餐接口失败不阻塞首屏 */ }
});
</script>
<template>
  <main class="home-page min-h-screen overflow-hidden" style="background: var(--bg-canvas)">
    <header class="relative z-10 mx-auto flex max-w-7xl items-center justify-between px-6 py-5 lg:px-10">
      <RouterLink to="/" class="flex items-center gap-3" aria-label="返回 fndeck 首页">
        <span class="home-logo"><svg viewBox="0 0 64 64" fill="none" aria-hidden="true"><path d="M32 37L49 45L32 53L15 45Z" fill="#4F46E5"/><path d="M32 29L50 37L32 45L14 37Z" fill="#06B6D4"/><path d="M34 11L25 24H31L29 34L39 20H32.5L34 11Z" fill="#fff"/></svg></span>
        <span class="text-xl font-bold tracking-tight">fndeck</span>
      </RouterLink>
      <nav class="hidden items-center gap-6 md:flex" aria-label="首页导航">
        <a href="#plans" class="home-nav-link">套餐与权益</a>
        <a href="#capabilities" class="home-nav-link">平台能力</a>
      </nav>
      <div class="flex items-center gap-3">
        <RouterLink to="/dashboard" class="home-console-link"><Boxes class="size-4" />控制台</RouterLink>
        <RouterLink v-if="user" to="/profile" class="home-user-link">
          <img v-if="user.avatar_url" :src="user.avatar_url" :alt="user.display_name || user.username" class="size-8 rounded-full object-cover" />
          <span v-else class="grid size-8 place-items-center rounded-full bg-cyan-400/15 text-cyan-300"><UserRound class="size-4" /></span>
          <span class="hidden sm:inline max-w-28 truncate">{{ user.display_name || user.username }}</span>
        </RouterLink>
        <RouterLink v-else to="/login" class="deck-btn deck-btn-primary"><LogIn class="size-4" />登录</RouterLink>
      </div>
    </header>
    <section id="capabilities" class="relative mx-auto grid max-w-7xl items-center gap-12 px-6 pb-20 pt-14 lg:grid-cols-[1.05fr_.95fr] lg:px-10 lg:pb-28 lg:pt-24">
      <div class="home-orb home-orb-one" aria-hidden="true" /><div class="home-orb home-orb-two" aria-hidden="true" />
      <div class="relative z-10 max-w-2xl">
        <div class="home-eyebrow"><Rocket class="size-4" />面向下一代应用的云运行平台</div>
        <h1 class="mt-6 text-5xl font-semibold leading-[1.06] tracking-[-0.045em] sm:text-7xl">让每一次发布，<span>都更从容。</span></h1>
        <p class="mt-7 max-w-xl text-lg leading-8" style="color: var(--text-muted)">从代码发版到节点运维，fndeck 将云函数、容器与数据服务收进一个清晰、可靠的控制甲板。</p>
        <div class="mt-9 flex flex-wrap gap-3"><RouterLink to="/dashboard" class="deck-btn deck-btn-primary px-5 py-3"><Boxes class="size-4" />{{ user ? '进入控制台' : '开始使用' }}<ArrowRight class="size-4" /></RouterLink><RouterLink v-if="!user" to="/login" class="deck-btn px-5 py-3">查看平台</RouterLink></div>
        <div class="mt-12 grid max-w-lg grid-cols-3 gap-4 border-t pt-6" style="border-color: var(--border-line)"><div><div class="text-2xl font-semibold">0→N</div><div class="mt-1 text-xs" style="color:var(--text-muted)">弹性扩容</div></div><div><div class="text-2xl font-semibold">一站式</div><div class="mt-1 text-xs" style="color:var(--text-muted)">发布运维</div></div><div><div class="text-2xl font-semibold">可观测</div><div class="mt-1 text-xs" style="color:var(--text-muted)">运行状态</div></div></div>
      </div>
      <div class="relative z-10 home-console-card"><div class="absolute -inset-6 rounded-[2rem] bg-cyan-400/10 blur-3xl" /><div class="relative rounded-3xl border border-white/10 bg-slate-950/90 p-4 shadow-2xl shadow-cyan-950/30"><div class="flex items-center justify-between border-b border-white/10 pb-4"><div class="flex items-center gap-2"><span class="size-2 rounded-full bg-emerald-400" /><span class="text-xs text-slate-300">控制台运行正常</span></div><span class="text-[11px] text-slate-500">LIVE / 0.5.1</span></div><div class="mt-5 grid grid-cols-2 gap-3"><div class="home-stat"><Gauge class="size-4 text-cyan-300" /><span>资源使用率</span><strong>42%</strong></div><div class="home-stat"><ShieldCheck class="size-4 text-indigo-300" /><span>服务健康度</span><strong>99.9%</strong></div></div><div class="mt-4 rounded-2xl bg-white/[0.04] p-4"><div class="mb-4 flex items-center justify-between text-xs text-slate-400"><span>应用运行趋势</span><span class="text-emerald-300">+18.4%</span></div><div class="home-chart"><i /><i /><i /><i /><i /><i /><i /><i /><i /></div></div></div></div>
    </section>
    <section id="plans" class="mx-auto max-w-7xl px-6 pb-24 lg:px-10">
      <div class="mb-8 flex flex-wrap items-end justify-between gap-4"><div><p class="home-eyebrow">Plans &amp; benefits</p><h2 class="mt-3 text-3xl font-semibold tracking-tight">选择适合你的运行空间</h2><p class="mt-2 text-sm" style="color:var(--text-muted)">套餐信息已前置到首页，登录后可在控制台管理应用订阅。</p></div><RouterLink to="/billing" class="home-nav-link">查看账单与用量 <ArrowRight class="size-4" /></RouterLink></div>
      <div v-if="visiblePlans.length" class="grid gap-4 md:grid-cols-3"><article v-for="plan in visiblePlans" :key="plan.id" class="home-plan-card" :class="{ featured: plan.sort_order === 1 }"><div class="flex items-start justify-between gap-3"><div><p class="text-xs font-semibold uppercase tracking-[.16em] text-cyan-300">{{ plan.code }}</p><h3 class="mt-2 text-xl font-semibold">{{ plan.name }}</h3></div><span class="text-lg font-semibold">{{ plan.price_month_micro ? `¥${(plan.price_month_micro / 1000000).toFixed(0)}` : '免费' }}<small v-if="plan.price_month_micro" class="text-xs font-normal text-slate-400"> /月</small></span></div><p class="mt-3 min-h-10 text-sm leading-6 text-slate-400">{{ plan.description || '为应用提供稳定、透明的云运行资源。' }}</p><ul class="mt-5 space-y-2 text-sm text-slate-300"><li><Check class="size-4 text-emerald-300" />{{ plan.quota_monthly_invocations ? `${plan.quota_monthly_invocations.toLocaleString('zh-CN')} 次调用/月` : '按需使用调用资源' }}</li><li><Check class="size-4 text-emerald-300" />{{ plan.quota_cloud_storage_mb ? `${plan.quota_cloud_storage_mb.toLocaleString('zh-CN')} MB 云存储` : '云存储与数据服务' }}</li><li><Check class="size-4 text-emerald-300" />支持弹性扩容与运行观测</li></ul><RouterLink to="/dashboard" class="mt-6 inline-flex items-center gap-2 text-sm font-semibold text-cyan-300">{{ user ? '进入控制台' : '登录后使用' }} <ArrowRight class="size-4" /></RouterLink></article></div>
      <div v-else class="grid gap-4 md:grid-cols-3"><article v-for="item in ['基础运行','弹性扩容','团队协作']" :key="item" class="home-plan-card"><p class="text-xs font-semibold uppercase tracking-[.16em] text-cyan-300">fndeck</p><h3 class="mt-2 text-xl font-semibold">{{ item }}</h3><p class="mt-3 text-sm leading-6 text-slate-400">统一管理代码发布、容器运行与应用资源，套餐详情登录后实时加载。</p><RouterLink to="/login" class="mt-6 inline-flex items-center gap-2 text-sm font-semibold text-cyan-300">查看可用套餐 <ArrowRight class="size-4" /></RouterLink></article></div>
    </section>
  </main>
</template>

<style scoped>
.home-page { color: var(--text-primary); }
.home-logo { display:grid; place-items:center; width:38px; height:38px; border-radius:12px; background:#0f172a; box-shadow:0 0 0 1px rgba(56,189,248,.28), 0 12px 32px rgba(8,47,73,.18); }
.home-logo svg { width:30px; height:30px; }
.home-console-link,.home-user-link { display:flex; align-items:center; gap:8px; padding:8px 12px; border-radius:10px; color:var(--text-secondary); font-size:13px; font-weight:600; }
.home-console-link:hover,.home-user-link:hover { background:var(--bg-surface); color:var(--text-primary); }
.home-nav-link { display:inline-flex; align-items:center; gap:6px; color:var(--text-secondary); font-size:13px; font-weight:600; }
.home-nav-link:hover { color:var(--accent); }
.home-eyebrow { display:inline-flex; align-items:center; gap:8px; color:#0891b2; font-size:12px; font-weight:700; letter-spacing:.08em; text-transform:uppercase; }
.home-page h1 span { background:linear-gradient(110deg,#06b6d4,#6366f1); -webkit-background-clip:text; background-clip:text; color:transparent; }
.home-orb { position:absolute; border-radius:999px; filter:blur(2px); pointer-events:none; }
.home-orb-one { right:8%; top:7%; width:360px; height:360px; background:radial-gradient(circle,rgba(34,211,238,.2),transparent 68%); }
.home-orb-two { left:-8%; bottom:5%; width:460px; height:460px; background:radial-gradient(circle,rgba(99,102,241,.14),transparent 68%); }
.home-stat { display:grid; grid-template-columns:auto 1fr; gap:7px 8px; align-items:center; border:1px solid rgba(255,255,255,.08); border-radius:14px; padding:13px; color:#94a3b8; font-size:11px; }
.home-stat strong { grid-column:2; color:#f8fafc; font-size:21px; line-height:1; }
.home-plan-card { border:1px solid var(--border-line); border-radius:20px; padding:22px; background:linear-gradient(145deg,rgba(15,23,42,.96),rgba(15,23,42,.72)); color:#f8fafc; box-shadow:0 14px 36px rgba(15,23,42,.08); }
.home-plan-card.featured { border-color:rgba(34,211,238,.55); box-shadow:0 0 0 1px rgba(34,211,238,.14),0 18px 44px rgba(8,47,73,.18); }
.home-plan-card li { display:flex; align-items:center; gap:8px; }
.home-chart { display:flex; align-items:end; gap:8px; height:100px; padding-top:10px; }
.home-chart i { flex:1; border-radius:5px 5px 2px 2px; background:linear-gradient(180deg,#22d3ee,#4f46e5); opacity:.85; animation:rise 1.2s ease-out both; }
.home-chart i:nth-child(1){height:35%}.home-chart i:nth-child(2){height:50%}.home-chart i:nth-child(3){height:42%}.home-chart i:nth-child(4){height:67%}.home-chart i:nth-child(5){height:58%}.home-chart i:nth-child(6){height:78%}.home-chart i:nth-child(7){height:72%}.home-chart i:nth-child(8){height:90%}.home-chart i:nth-child(9){height:82%}
@keyframes rise { from { transform:scaleY(.1); transform-origin:bottom; opacity:0; } to { transform:scaleY(1); opacity:.85; } }
@media (prefers-reduced-motion: reduce) { .home-chart i { animation:none; } }
</style>
