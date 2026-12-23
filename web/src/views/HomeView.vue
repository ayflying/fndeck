<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import { ArrowUpRight, Boxes, Check, ChevronDown, LogIn, Play, UserRound } from 'lucide-vue-next';
import { useSession } from '@/composables/useSession';
import { getBillingPlansApi } from '@/api/billing';
import type { BillingPlanItem } from '@/types/billing';

const { user } = useSession();
const plans = ref<BillingPlanItem[]>([]);
const visiblePlans = computed(() => plans.value.filter((plan) => plan.is_public && plan.is_enabled).slice(0, 3));

onMounted(async () => {
  try {
    plans.value = (await getBillingPlansApi()).plans || [];
  } catch {
    // 套餐接口失败不阻塞公开首页首屏。
  }
});
</script>

<template>
  <main class="landing-page min-h-screen overflow-hidden">
    <div class="landing-noise" aria-hidden="true" />
    <div class="landing-glow landing-glow-top" aria-hidden="true" />
    <div class="landing-glow landing-glow-bottom" aria-hidden="true" />

    <header class="landing-header">
      <RouterLink to="/" class="landing-brand" aria-label="返回 fndeck 首页">
        <span class="landing-mark" aria-hidden="true">
          <svg viewBox="0 0 48 48" fill="none"><path d="M24 28.5 39 35l-15 6.5L9 35l15-6.5Z" fill="#7CFFCB" /><path d="M24 21.5 40 28l-16 7L8 28l16-6.5Z" fill="#5B7CFF" /><path d="m26 7-8 12h5.5L22 29l9-13h-5.5L26 7Z" fill="#F5F7FF" /></svg>
        </span>
        <span class="landing-wordmark">fndeck<span>/</span></span>
      </RouterLink>

      <nav class="landing-nav" aria-label="首页导航">
        <a href="#platform" class="landing-nav-item">平台能力</a>
        <a href="#plans" class="landing-nav-item">套餐方案</a>
        <a href="#workflow" class="landing-nav-item">工作方式</a>
      </nav>

      <div class="landing-actions">
        <RouterLink to="/dashboard" class="landing-console-link"><Boxes class="size-4" />控制台 <ArrowUpRight class="size-4" /></RouterLink>
        <RouterLink v-if="user" to="/profile" class="landing-avatar-link">
          <img v-if="user.avatar_url" :src="user.avatar_url" :alt="user.display_name || user.username" />
          <span v-else><UserRound class="size-4" /></span>
          <b>{{ user.display_name || user.username }}</b>
        </RouterLink>
        <RouterLink v-else to="/login" class="landing-login"><LogIn class="size-4" />登录</RouterLink>
      </div>
    </header>

    <section class="landing-hero">
      <div class="landing-hero-copy">
        <div class="landing-kicker"><span class="landing-kicker-dot" />Cloud control, without the clutter</div>
        <h1>把复杂的云，<br /><em>收进一张甲板。</em></h1>
        <p>fndeck 让代码、容器、数据与节点在同一套控制面里协同工作。发布更快，状态更清楚，团队始终知道下一步。</p>
        <div class="landing-hero-actions">
          <RouterLink to="/dashboard" class="landing-primary-cta">{{ user ? '进入控制台' : '开始使用' }}<ArrowUpRight class="size-5" /></RouterLink>
          <a href="#workflow" class="landing-secondary-cta"><span class="landing-play"><Play class="size-3.5 fill-current" /></span>了解工作方式</a>
        </div>
        <div class="landing-proof"><div class="landing-avatars"><span>Y</span><span>A</span><span>F</span></div><span>从第一次部署开始，保持可见、可控、可回溯。</span></div>
      </div>

      <div class="landing-visual" aria-label="fndeck 控制台运行状态示意图">
        <div class="visual-orbit visual-orbit-one" aria-hidden="true" /><div class="visual-orbit visual-orbit-two" aria-hidden="true" />
        <div class="visual-window">
          <div class="visual-window-bar"><div class="visual-dots"><i /><i /><i /></div><span>fndeck / overview</span><span class="visual-live"><b /> LIVE</span></div>
          <div class="visual-window-body">
            <aside class="visual-sidebar"><strong>f<span>/</span></strong><span class="active" /><span /><span /><span /><small /></aside>
            <div class="visual-dashboard">
              <div class="visual-dashboard-head"><div><small>WORKSPACE / AYFLYING</small><h2>运行概览</h2></div><span class="visual-status"><b />所有系统正常</span></div>
              <div class="visual-metrics"><div><small>活跃应用</small><strong>12</strong><span>+ 3 本周</span></div><div><small>资源使用率</small><strong>42<span>%</span></strong><span>低于上周 8%</span></div><div><small>可用性</small><strong>99.9<span>%</span></strong><span>过去 30 天</span></div></div>
              <div class="visual-chart"><div class="visual-chart-head"><span>部署活动</span><span>近 7 天 <ChevronDown class="size-3" /></span></div><div class="visual-bars"><i /><i /><i /><i /><i /><i /><i /><i /><i /><i /><i /><i /></div><div class="visual-chart-labels"><span>周一</span><span>周三</span><span>周五</span><span>今天</span></div></div>
              <div class="visual-feed"><span class="feed-check">✓</span><div><b>api-gateway</b><small>部署成功 · production</small></div><time>刚刚</time></div>
            </div>
          </div>
        </div>
        <div class="visual-float visual-float-top"><span class="float-icon">↗</span><div><small>最新部署</small><b>api-gateway</b></div><strong>成功</strong></div>
        <div class="visual-float visual-float-bottom"><span class="float-pulse" /><div><small>节点状态</small><b>4 / 4 在线</b></div></div>
      </div>
    </section>

    <section id="platform" class="landing-section landing-platform">
      <div class="section-intro"><span class="section-index">01 / PLATFORM</span><h2>一套控制面，<br />覆盖从代码到运行。</h2><p class="section-lead">不是又一个复杂的运维后台，而是把应用生命周期拆成清晰的几步：部署、观测、数据和协作。</p></div>
      <div class="platform-grid"><article><span class="feature-number">01</span><h3>发布不再分散</h3><p>代码、镜像与静态资源共用一条清晰的发版路径，版本、日志和回滚都在同一处。支持 Node、Bun、Python 运行时，也支持自定义 OCI 镜像。</p><a href="#workflow">查看工作方式 <ArrowUpRight class="size-4" /></a></article><article><span class="feature-number">02</span><h3>节点始终可见</h3><p>算力、应用、运行状态和异常告警实时汇聚。你能看到副本、资源、健康状态与最近一次发布，让运维从猜测变成判断。</p><a href="#plans">查看套餐方案 <ArrowUpRight class="size-4" /></a></article><article><span class="feature-number">03</span><h3>数据稳稳托住</h3><p>PostgreSQL Schema、Redis、对象存储与静态托管按应用隔离。配额、用量、账单和审计记录清晰可追溯。</p><a href="/login">登录开始使用 <ArrowUpRight class="size-4" /></a></article></div>
      <div class="product-detail-grid"><div class="product-detail"><span class="detail-label">发布层</span><strong>从提交到上线，保持一条链路</strong><p>部署代码后自动生成版本，查看构建日志、运行日志与实时状态；新版本异常时可以快速回滚到已验证版本。</p><div class="detail-tags"><span>版本记录</span><span>健康检查</span><span>一键回滚</span></div></div><div class="product-detail"><span class="detail-label">运行层</span><strong>容器与云函数，同一套控制面</strong><p>按需选择代码热加载或镜像部署，平台负责节点调度、弹性副本、端口映射和应用访问入口。</p><div class="detail-tags"><span>Node / Bun / Python</span><span>OCI 镜像</span><span>自动扩缩</span></div></div><div class="product-detail"><span class="detail-label">数据层</span><strong>应用数据与平台资源分开管理</strong><p>每个应用拥有独立的数据边界，可通过 KV、SQL、文件与定时任务 API 使用，不需要自己拼装基础设施。</p><div class="detail-tags"><span>PostgreSQL</span><span>Redis KV</span><span>S3 文件</span></div></div></div>
    </section>

    <section id="workflow" class="landing-section landing-workflow"><div class="workflow-label"><span class="section-index">02 / WORKFLOW</span><span>从一次提交开始</span></div><div class="workflow-line"><div><b>01</b><strong>连接代码</strong><span>接入你的应用与运行时</span></div><i /><div><b>02</b><strong>推送版本</strong><span>构建、发布、生成记录</span></div><i /><div><b>03</b><strong>看见结果</strong><span>健康、日志、资源一屏掌握</span></div></div></section>

    <section id="plans" class="landing-section landing-plans"><div class="section-intro plans-intro"><span class="section-index">03 / PLANS</span><h2>套餐写清楚，<br />用多少、付多少。</h2><p class="section-lead">先用免费套餐验证产品，再按应用数量、调用量、存储和出网需求升级。收费套餐不限制应用数量，超出套餐额度按量计费。</p><RouterLink to="/billing" class="landing-text-link">查看账单与用量 <ArrowUpRight class="size-4" /></RouterLink></div><div v-if="visiblePlans.length" class="plans-grid"><article v-for="plan in visiblePlans" :key="plan.id" class="plan-card" :class="{ featured: plan.sort_order === 1 }"><div v-if="plan.sort_order === 1" class="plan-recommend">推荐方案</div><div class="plan-card-top"><span>{{ plan.code }}</span><strong>{{ plan.price_month_micro ? `¥${(plan.price_month_micro / 1000000).toFixed(0)}` : '免费' }}<small v-if="plan.price_month_micro"> /月</small></strong></div><h3>{{ plan.name }}</h3><p>{{ plan.description || '为应用提供稳定、透明的云运行资源。' }}</p><div class="plan-capacity"><div><small>月调用</small><b>{{ plan.quota_monthly_invocations ? plan.quota_monthly_invocations.toLocaleString('zh-CN') : '按量' }}</b><span>次</span></div><div><small>云存储</small><b>{{ plan.quota_cloud_storage_mb ? plan.quota_cloud_storage_mb.toLocaleString('zh-CN') : '按需' }}</b><span>MB</span></div></div><ul><li><Check class="size-4" />弹性扩容与运行观测</li><li><Check class="size-4" />PostgreSQL、Redis 与对象存储</li><li><Check class="size-4" />超额用量按实际使用计费</li></ul><RouterLink to="/dashboard" class="plan-link">{{ user ? '进入控制台' : '登录后使用' }} <ArrowUpRight class="size-4" /></RouterLink></article></div><div v-else class="plans-grid"><article v-for="item in ['免费版', '基础版', '团队版']" :key="item" class="plan-card"><span>fndeck</span><h3>{{ item }}</h3><p>统一管理代码发布、容器运行与应用资源。</p><RouterLink to="/login" class="plan-link">登录查看实时套餐 <ArrowUpRight class="size-4" /></RouterLink></article></div><div class="billing-note"><strong>计费说明</strong><span>套餐月费按订阅周期结算；函数调用、计算时长、数据库读写、存储与出网等资源按平台实际用量统计。控制台会展示每日用量、当月累计和预计费用。</span></div></section>

    <section class="landing-section landing-faq"><div class="section-intro"><span class="section-index">04 / FAQ</span><h2>开始之前，<br />你可能想知道。</h2></div><div class="faq-grid"><details open><summary>fndeck 适合什么应用？</summary><p>适合 API、Webhook、后台任务、定时任务、轻量数据服务、静态网页以及需要快速发布的全栈应用。你可以从代码开始，也可以直接部署 OCI 镜像。</p></details><details><summary>我需要自己准备数据库和 Redis 吗？</summary><p>不需要从零搭建。按应用启用的数据层由 fndeck 统一管理，并通过应用专属的访问边界提供 KV、SQL 和文件能力。</p></details><details><summary>套餐额度用完后会发生什么？</summary><p>控制台会持续展示用量与预计费用。对于允许按量计费的套餐，超出部分按实际资源消耗计费；具体额度和规则以当前套餐详情为准。</p></details></div></section>

    <footer class="landing-footer"><RouterLink to="/" class="landing-brand"><span class="landing-mark"><svg viewBox="0 0 48 48" fill="none"><path d="M24 28.5 39 35l-15 6.5L9 35l15-6.5Z" fill="#7CFFCB" /><path d="M24 21.5 40 28l-16 7L8 28l16-6.5Z" fill="#5B7CFF" /><path d="m26 7-8 12h5.5L22 29l9-13h-5.5L26 7Z" fill="#F5F7FF" /></svg></span><span class="landing-wordmark">fndeck<span>/</span></span></RouterLink><span>让每一次发布，都更从容。</span><span>© 2026 fndeck</span></footer>
  </main>
</template>

<style scoped>
.landing-page { position:relative; color:#f4f6fb; background:#08111f; font-family:Inter,-apple-system,BlinkMacSystemFont,"PingFang SC","Microsoft YaHei",sans-serif; }
.landing-noise { position:absolute; inset:0; opacity:.045; pointer-events:none; background-image:url("data:image/svg+xml,%3Csvg viewBox='0 0 180 180' xmlns='http://www.w3.org/2000/svg'%3E%3Cfilter id='n'%3E%3CfeTurbulence type='fractalNoise' baseFrequency='.85' numOctaves='3' stitchTiles='stitch'/%3E%3C/filter%3E%3Crect width='100%25' height='100%25' filter='url(%23n)' opacity='.8'/%3E%3C/svg%3E"); }
.landing-glow { position:absolute; border-radius:999px; pointer-events:none; filter:blur(2px); }
.landing-glow-top { width:700px; height:550px; top:-250px; right:-140px; background:radial-gradient(circle,rgba(75,104,255,.24),transparent 67%); }
.landing-glow-bottom { width:700px; height:500px; top:550px; left:-280px; background:radial-gradient(circle,rgba(0,209,180,.12),transparent 68%); }
.landing-header { position:relative; z-index:2; display:flex; align-items:center; justify-content:space-between; gap:28px; max-width:1440px; min-height:86px; margin:0 auto; padding:0 48px; border-bottom:1px solid rgba(255,255,255,.1); }
.landing-brand { display:flex; align-items:center; gap:12px; color:#fff; text-decoration:none; }
.landing-mark { display:grid; place-items:center; width:42px; height:42px; border:1px solid rgba(124,255,203,.36); border-radius:13px; background:linear-gradient(145deg,#162541,#0b1424); box-shadow:0 0 30px rgba(78,112,255,.22); }
.landing-mark svg { width:34px; height:34px; }
.landing-wordmark { font-size:25px; font-weight:750; letter-spacing:-.065em; }
.landing-wordmark span { color:#7cffcb; font-weight:400; }
.landing-nav { display:flex; align-items:center; gap:7px; margin-left:auto; }
.landing-nav-item { padding:12px 18px; border-radius:999px; color:#a8b6cb; font-size:15px; font-weight:600; text-decoration:none; transition:color .2s,background .2s; }
.landing-nav-item:hover { color:#fff; background:rgba(255,255,255,.08); }
.landing-actions { display:flex; align-items:center; gap:12px; }
.landing-console-link,.landing-avatar-link { display:flex; align-items:center; gap:8px; color:#bcc8da; font-size:14px; font-weight:600; text-decoration:none; }
.landing-console-link:hover { color:#fff; }
.landing-login { display:flex; align-items:center; gap:8px; padding:11px 18px; border:1px solid rgba(124,255,203,.5); border-radius:999px; color:#08111f; background:#7cffcb; font-size:14px; font-weight:750; text-decoration:none; box-shadow:0 8px 26px rgba(124,255,203,.15); }
.landing-avatar-link img,.landing-avatar-link span { display:grid; place-items:center; width:32px; height:32px; border-radius:50%; object-fit:cover; background:#203252; color:#7cffcb; }
.landing-hero { position:relative; z-index:1; display:grid; grid-template-columns:1fr 1.05fr; align-items:center; gap:42px; max-width:1440px; min-height:700px; margin:0 auto; padding:92px 48px 108px; }
.landing-hero-copy { max-width:650px; }
.landing-kicker,.section-index { display:flex; align-items:center; gap:10px; color:#7cffcb; font-size:12px; font-weight:750; letter-spacing:.14em; text-transform:uppercase; }
.landing-kicker-dot { width:7px; height:7px; border-radius:50%; background:#7cffcb; box-shadow:0 0 0 5px rgba(124,255,203,.12); }
.landing-hero h1 { margin:26px 0 0; font-size:clamp(58px,6.4vw,100px); font-weight:650; letter-spacing:-.075em; line-height:.96; }
.landing-hero h1 em { color:#7cffcb; font-style:normal; }
.landing-hero-copy > p { max-width:535px; margin:30px 0 0; color:#9baac0; font-size:18px; line-height:1.8; }
.landing-hero-actions { display:flex; align-items:center; gap:25px; margin-top:39px; }
.landing-primary-cta { display:inline-flex; align-items:center; gap:14px; padding:16px 22px; border-radius:10px; color:#07131e; background:#7cffcb; font-size:15px; font-weight:800; text-decoration:none; box-shadow:0 16px 35px rgba(124,255,203,.16); transition:transform .2s,box-shadow .2s; }
.landing-primary-cta:hover { transform:translateY(-2px); box-shadow:0 20px 45px rgba(124,255,203,.25); }
.landing-secondary-cta { display:flex; align-items:center; gap:10px; color:#d3dbea; font-size:14px; font-weight:650; text-decoration:none; }
.landing-play { display:grid; place-items:center; width:30px; height:30px; border:1px solid rgba(255,255,255,.3); border-radius:50%; }
.landing-proof { display:flex; align-items:center; gap:13px; margin-top:58px; color:#77879d; font-size:12px; }
.landing-avatars { display:flex; }
.landing-avatars span { display:grid; place-items:center; width:26px; height:26px; margin-left:-5px; border:2px solid #08111f; border-radius:50%; color:#08111f; background:#7cffcb; font-size:10px; font-weight:800; }
.landing-avatars span:nth-child(2) { color:#fff; background:#5b7cff; }.landing-avatars span:nth-child(3) { background:#e4b668; }
.landing-visual { position:relative; min-height:510px; display:grid; place-items:center; }
.visual-orbit { position:absolute; border:1px solid rgba(124,255,203,.14); border-radius:50%; transform:rotate(-18deg); }.visual-orbit-one { width:590px; height:290px; }.visual-orbit-two { width:460px; height:230px; border-color:rgba(91,124,255,.18); transform:rotate(25deg); }
.visual-window { position:relative; z-index:1; width:min(100%,610px); overflow:hidden; border:1px solid rgba(255,255,255,.15); border-radius:16px; background:#101c30; box-shadow:0 35px 100px rgba(0,0,0,.42),0 0 90px rgba(75,104,255,.16); transform:perspective(1300px) rotateY(-7deg) rotateX(3deg); }
.visual-window-bar { display:flex; align-items:center; gap:14px; height:47px; padding:0 16px; border-bottom:1px solid rgba(255,255,255,.08); color:#73849c; font-size:10px; }.visual-dots { display:flex; gap:5px; }.visual-dots i { width:7px; height:7px; border-radius:50%; background:#f06e70; }.visual-dots i:nth-child(2){background:#e9b45b}.visual-dots i:nth-child(3){background:#64ca8b}.visual-live { display:flex; align-items:center; gap:5px; margin-left:auto; color:#7cffcb; }.visual-live b,.visual-status b { width:6px; height:6px; border-radius:50%; background:#7cffcb; }
.visual-window-body { display:flex; min-height:380px; }.visual-sidebar { display:flex; flex-direction:column; align-items:center; gap:26px; width:54px; padding:19px 0; border-right:1px solid rgba(255,255,255,.08); color:#51647f; }.visual-sidebar strong { margin-bottom:14px; color:#7cffcb; font-size:19px; }.visual-sidebar strong span { font-weight:400; }.visual-sidebar span { width:18px; height:18px; border:1px solid currentColor; border-radius:5px; }.visual-sidebar .active { color:#7cffcb; background:rgba(124,255,203,.17); }.visual-sidebar small { width:24px; height:1px; margin-top:auto; background:#2b3d58; }
.visual-dashboard { flex:1; padding:27px; }.visual-dashboard-head { display:flex; align-items:flex-start; justify-content:space-between; }.visual-dashboard-head small,.visual-metrics small,.visual-feed small,.visual-float small { color:#71839b; font-size:9px; letter-spacing:.1em; }.visual-dashboard-head h2 { margin:5px 0 0; font-size:22px; letter-spacing:-.04em; }.visual-status { display:flex; align-items:center; gap:6px; color:#7cffcb; font-size:10px; }.visual-metrics { display:grid; grid-template-columns:repeat(3,1fr); gap:10px; margin-top:27px; }.visual-metrics > div { padding:14px; border:1px solid rgba(255,255,255,.08); border-radius:9px; background:rgba(255,255,255,.025); }.visual-metrics strong { display:block; margin:8px 0 4px; font-size:25px; letter-spacing:-.05em; }.visual-metrics strong span { color:#a7b5c9; font-size:13px; }.visual-metrics > div > span { color:#7cffcb; font-size:9px; }.visual-chart { margin-top:12px; padding:16px 15px 11px; border:1px solid rgba(255,255,255,.08); border-radius:9px; }.visual-chart-head,.visual-chart-labels { display:flex; justify-content:space-between; color:#8393a8; font-size:10px; }.visual-chart-head span:last-child { display:flex; align-items:center; gap:4px; }.visual-bars { display:flex; align-items:end; gap:8px; height:105px; margin-top:16px; border-bottom:1px solid rgba(255,255,255,.08); background:repeating-linear-gradient(to top,transparent 0,transparent 34px,rgba(255,255,255,.045) 35px); }.visual-bars i { flex:1; min-height:12%; border-radius:3px 3px 0 0; background:linear-gradient(to top,#5b7cff,#7cffcb); opacity:.9; }.visual-bars i:nth-child(1){height:34%}.visual-bars i:nth-child(2){height:48%}.visual-bars i:nth-child(3){height:41%}.visual-bars i:nth-child(4){height:63%}.visual-bars i:nth-child(5){height:55%}.visual-bars i:nth-child(6){height:74%}.visual-bars i:nth-child(7){height:67%}.visual-bars i:nth-child(8){height:85%}.visual-bars i:nth-child(9){height:77%}.visual-bars i:nth-child(10){height:91%}.visual-bars i:nth-child(11){height:82%}.visual-bars i:nth-child(12){height:96%}.visual-chart-labels { margin-top:8px; }.visual-feed { display:flex; align-items:center; gap:10px; margin-top:12px; padding:11px 12px; border:1px solid rgba(124,255,203,.17); border-radius:9px; background:rgba(124,255,203,.045); }.feed-check { display:grid; place-items:center; width:24px; height:24px; border-radius:50%; color:#08111f; background:#7cffcb; font-weight:900; }.visual-feed b,.visual-feed small { display:block; letter-spacing:0; }.visual-feed b { font-size:11px; }.visual-feed time { margin-left:auto; color:#71839b; font-size:9px; }.visual-float { position:absolute; z-index:2; display:flex; align-items:center; gap:10px; min-width:164px; padding:12px 14px; border:1px solid rgba(255,255,255,.14); border-radius:10px; background:rgba(15,28,48,.92); box-shadow:0 14px 35px rgba(0,0,0,.25); }.visual-float-top { top:57px; right:-8px; }.visual-float-bottom { bottom:55px; left:-18px; }.visual-float small,.visual-float b { display:block; }.visual-float b { color:#f4f6fb; font-size:11px; }.visual-float strong { margin-left:auto; color:#7cffcb; font-size:10px; }.float-icon,.float-pulse { display:grid; place-items:center; width:27px; height:27px; border-radius:8px; color:#07131e; background:#7cffcb; font-weight:900; }.float-pulse { box-shadow:0 0 0 5px rgba(124,255,203,.1); }
.landing-section { position:relative; z-index:1; max-width:1440px; margin:0 auto; padding:112px 48px; border-top:1px solid rgba(255,255,255,.1); }.section-intro h2 { margin:22px 0 0; color:#f4f6fb; font-size:clamp(38px,4.5vw,66px); font-weight:600; letter-spacing:-.065em; line-height:1.02; }.section-lead { max-width:520px; margin-top:25px; color:#8999af; font-size:16px; line-height:1.8; }.platform-grid { display:grid; grid-template-columns:repeat(3,1fr); gap:1px; margin-top:72px; border:1px solid rgba(255,255,255,.12); background:rgba(255,255,255,.12); }.platform-grid article { min-height:290px; padding:28px; background:#0b1727; }.feature-number { color:#7cffcb; font:12px var(--mono); }.platform-grid h3 { margin:60px 0 13px; font-size:22px; letter-spacing:-.04em; }.platform-grid p { max-width:340px; color:#8999af; font-size:14px; line-height:1.75; }.platform-grid a,.landing-text-link,.plan-link { display:inline-flex; align-items:center; gap:8px; margin-top:24px; color:#7cffcb; font-size:13px; font-weight:700; text-decoration:none; }.product-detail-grid { display:grid; grid-template-columns:repeat(3,1fr); gap:14px; margin-top:14px; }.product-detail { padding:25px; border:1px solid rgba(255,255,255,.1); border-radius:12px; background:rgba(255,255,255,.025); }.detail-label { color:#7cffcb; font:11px var(--mono); text-transform:uppercase; }.product-detail strong { display:block; margin-top:22px; font-size:18px; letter-spacing:-.03em; }.product-detail p { margin-top:12px; color:#8999af; font-size:13px; line-height:1.75; }.detail-tags { display:flex; flex-wrap:wrap; gap:7px; margin-top:20px; }.detail-tags span { padding:5px 8px; border:1px solid rgba(255,255,255,.12); border-radius:999px; color:#a9b6c8; font-size:10px; }.landing-workflow { padding-top:90px; padding-bottom:95px; }.workflow-label { display:flex; justify-content:space-between; color:#7c8ca1; font-size:13px; }.workflow-line { display:grid; grid-template-columns:1fr 80px 1fr 80px 1fr; align-items:center; gap:20px; margin-top:76px; }.workflow-line > div { display:flex; flex-direction:column; gap:8px; }.workflow-line b { color:#7cffcb; font:12px var(--mono); }.workflow-line strong { font-size:22px; }.workflow-line span { color:#8494a8; font-size:13px; }.workflow-line i { height:1px; background:linear-gradient(90deg,#7cffcb,rgba(124,255,203,.1)); }.landing-plans { display:grid; grid-template-columns:.75fr 1.25fr; gap:80px; align-items:start; }.plans-intro .landing-text-link { margin-top:40px; }.plans-grid { display:grid; grid-template-columns:repeat(2,1fr); gap:14px; }.plan-card { position:relative; padding:26px; border:1px solid rgba(255,255,255,.13); border-radius:14px; background:#0d1b2e; }.plan-card.featured { border-color:rgba(124,255,203,.5); box-shadow:0 0 40px rgba(124,255,203,.08); }.plan-recommend { position:absolute; top:-12px; right:18px; padding:5px 9px; border-radius:999px; color:#08111f; background:#7cffcb; font-size:10px; font-weight:800; }.plan-card-top { display:flex; justify-content:space-between; color:#7cffcb; font:12px var(--mono); text-transform:uppercase; }.plan-card-top strong { color:#fff; font:700 23px Inter,sans-serif; }.plan-card-top small { color:#8798ad; font-size:10px; font-weight:400; }.plan-card h3 { margin-top:28px; font-size:22px; }.plan-card p { min-height:43px; margin-top:10px; color:#8999af; font-size:13px; line-height:1.7; }.plan-capacity { display:grid; grid-template-columns:1fr 1fr; gap:8px; margin-top:20px; }.plan-capacity div { padding:11px; border:1px solid rgba(255,255,255,.1); border-radius:8px; }.plan-capacity small,.plan-capacity b,.plan-capacity span { display:block; }.plan-capacity small { color:#8090a5; font-size:10px; }.plan-capacity b { margin-top:5px; font-size:18px; }.plan-capacity span { color:#8090a5; font-size:10px; }.plan-card ul { margin-top:18px; color:#c2cada; font-size:12px; line-height:2.3; list-style:none; }.plan-card li { display:flex; align-items:center; gap:8px; }.plan-card li svg { color:#7cffcb; }.plan-link { margin-top:20px; }.billing-note { grid-column:2; display:flex; gap:14px; padding:18px 20px; border:1px solid rgba(124,255,203,.18); border-radius:10px; color:#9aaac0; background:rgba(124,255,203,.04); font-size:12px; line-height:1.7; }.billing-note strong { flex:none; color:#7cffcb; }.landing-faq { display:grid; grid-template-columns:.75fr 1.25fr; gap:80px; }.faq-grid { display:grid; gap:10px; }.faq-grid details { padding:20px 22px; border:1px solid rgba(255,255,255,.12); border-radius:10px; background:#0b1727; }.faq-grid summary { cursor:pointer; color:#f4f6fb; font-size:15px; font-weight:650; list-style:none; }.faq-grid summary::-webkit-details-marker { display:none; }.faq-grid p { margin-top:12px; color:#8999af; font-size:13px; line-height:1.75; }.landing-footer { position:relative; z-index:1; display:flex; align-items:center; gap:34px; max-width:1440px; min-height:100px; margin:0 auto; padding:0 48px; border-top:1px solid rgba(255,255,255,.1); color:#718199; font-size:12px; }.landing-footer .landing-brand { margin-right:auto; }.landing-footer .landing-mark { width:32px; height:32px; border-radius:9px; }.landing-footer .landing-mark svg { width:26px; height:26px; }.landing-footer .landing-wordmark { font-size:19px; }
@media (max-width: 980px) { .landing-header { padding:0 24px; }.landing-nav { display:none; }.landing-hero { grid-template-columns:1fr; padding:76px 24px 85px; }.landing-hero-copy { max-width:700px; }.landing-visual { min-height:460px; }.landing-section { padding:80px 24px; }.landing-plans,.landing-faq { grid-template-columns:1fr; gap:50px; }.billing-note { grid-column:auto; }.product-detail-grid { grid-template-columns:1fr; } }
@media (max-width: 640px) { .landing-header { min-height:76px; padding:0 18px; }.landing-wordmark { font-size:21px; }.landing-actions { gap:7px; }.landing-console-link { display:none; }.landing-login { padding:9px 13px; }.landing-hero { padding:70px 18px 72px; }.landing-hero h1 { font-size:56px; }.landing-hero-copy > p { font-size:16px; }.landing-hero-actions { align-items:flex-start; flex-direction:column; }.landing-proof { margin-top:35px; }.landing-visual { min-height:370px; margin-top:10px; }.visual-window { transform:none; }.visual-dashboard { padding:16px; }.visual-sidebar { width:40px; gap:19px; }.visual-metrics { gap:5px; }.visual-metrics > div { padding:9px; }.visual-metrics strong { font-size:18px; }.visual-float { transform:scale(.8); }.visual-float-top { top:25px; right:-23px; }.visual-float-bottom { bottom:16px; left:-24px; }.platform-grid { grid-template-columns:1fr; margin-top:50px; }.platform-grid article { min-height:auto; }.platform-grid h3 { margin-top:35px; }.workflow-line { grid-template-columns:1fr; gap:20px; margin-top:48px; }.workflow-line i { width:1px; height:38px; margin-left:5px; }.plans-grid { grid-template-columns:1fr; }.landing-footer { flex-wrap:wrap; gap:14px; padding:24px 18px; }.landing-footer .landing-brand { width:100%; } }
@media (prefers-reduced-motion: reduce) { .landing-primary-cta,.landing-nav-item { transition:none; } }
</style>
