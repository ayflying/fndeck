<script setup lang="ts">
import { ArrowRight, Boxes, LogIn, Rocket, ShieldCheck, Gauge, UserRound } from 'lucide-vue-next';
import { useSession } from '@/composables/useSession';
const { user } = useSession();
</script>
<template>
  <main class="home-page min-h-screen overflow-hidden" style="background: var(--bg-canvas)">
    <header class="relative z-10 mx-auto flex max-w-7xl items-center justify-between px-6 py-5 lg:px-10">
      <RouterLink to="/" class="flex items-center gap-3" aria-label="返回 fndeck 首页">
        <span class="home-logo"><svg viewBox="0 0 64 64" fill="none" aria-hidden="true"><path d="M32 37L49 45L32 53L15 45Z" fill="#4F46E5"/><path d="M32 29L50 37L32 45L14 37Z" fill="#06B6D4"/><path d="M34 11L25 24H31L29 34L39 20H32.5L34 11Z" fill="#fff"/></svg></span>
        <span class="text-xl font-bold tracking-tight">fndeck</span>
      </RouterLink>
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
    <section class="relative mx-auto grid max-w-7xl items-center gap-12 px-6 pb-20 pt-14 lg:grid-cols-[1.05fr_.95fr] lg:px-10 lg:pb-28 lg:pt-24">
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
  </main>
</template>

<style scoped>
.home-page { color: var(--text-primary); }
.home-logo { display:grid; place-items:center; width:38px; height:38px; border-radius:12px; background:#0f172a; box-shadow:0 0 0 1px rgba(56,189,248,.28), 0 12px 32px rgba(8,47,73,.18); }
.home-logo svg { width:30px; height:30px; }
.home-console-link,.home-user-link { display:flex; align-items:center; gap:8px; padding:8px 12px; border-radius:10px; color:var(--text-secondary); font-size:13px; font-weight:600; }
.home-console-link:hover,.home-user-link:hover { background:var(--bg-surface); color:var(--text-primary); }
.home-eyebrow { display:inline-flex; align-items:center; gap:8px; color:#0891b2; font-size:12px; font-weight:700; letter-spacing:.08em; text-transform:uppercase; }
.home-page h1 span { background:linear-gradient(110deg,#06b6d4,#6366f1); -webkit-background-clip:text; background-clip:text; color:transparent; }
.home-orb { position:absolute; border-radius:999px; filter:blur(2px); pointer-events:none; }
.home-orb-one { right:8%; top:7%; width:360px; height:360px; background:radial-gradient(circle,rgba(34,211,238,.2),transparent 68%); }
.home-orb-two { left:-8%; bottom:5%; width:460px; height:460px; background:radial-gradient(circle,rgba(99,102,241,.14),transparent 68%); }
.home-stat { display:grid; grid-template-columns:auto 1fr; gap:7px 8px; align-items:center; border:1px solid rgba(255,255,255,.08); border-radius:14px; padding:13px; color:#94a3b8; font-size:11px; }
.home-stat strong { grid-column:2; color:#f8fafc; font-size:21px; line-height:1; }
.home-chart { display:flex; align-items:end; gap:8px; height:100px; padding-top:10px; }
.home-chart i { flex:1; border-radius:5px 5px 2px 2px; background:linear-gradient(180deg,#22d3ee,#4f46e5); opacity:.85; animation:rise 1.2s ease-out both; }
.home-chart i:nth-child(1){height:35%}.home-chart i:nth-child(2){height:50%}.home-chart i:nth-child(3){height:42%}.home-chart i:nth-child(4){height:67%}.home-chart i:nth-child(5){height:58%}.home-chart i:nth-child(6){height:78%}.home-chart i:nth-child(7){height:72%}.home-chart i:nth-child(8){height:90%}.home-chart i:nth-child(9){height:82%}
@keyframes rise { from { transform:scaleY(.1); transform-origin:bottom; opacity:0; } to { transform:scaleY(1); opacity:.85; } }
@media (prefers-reduced-motion: reduce) { .home-chart i { animation:none; } }
</style>
