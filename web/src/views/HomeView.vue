<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import {
  ArrowRight,
  Boxes,
  ChevronDown,
  CloudUpload,
  Cpu,
  Database,
  Globe,
  HardDrive,
  LogIn,
  Shield,
  ShieldCheck,
  UserRound,
} from 'lucide-vue-next';
import { useSession } from '@/composables/useSession';
import { useSiteConfig } from '@/composables/useSiteConfig';
import { getPublicBillingPlansApi } from '@/api/billing';
import type { BillingPlanItem } from '@/types/billing';
import HomeHeroShowcase from '@/components/home/HomeHeroShowcase.vue';
import HomePlansSection from '@/components/home/HomePlansSection.vue';
import HomeDocsSection from '@/components/home/HomeDocsSection.vue';

const { user } = useSession();
const { siteInfo, analyticsVisibleHtml, loadPublicSiteConfig, resolvePsbHref } = useSiteConfig();
const plans = ref<BillingPlanItem[]>([]);
const brandTitle = computed(() => siteInfo.site_title || 'fndeck');
const footerCopyright = computed(() => siteInfo.footer_text || `© 2026 ${brandTitle.value}`);
const psbHref = computed(() => resolvePsbHref(siteInfo.psb_number, siteInfo.psb_url));

const capabilities = [
  {
    icon: CloudUpload,
    title: '多运行时热发布与 OCI 镜像',
    desc: '支持 Node、Bun、Python 源码热加载、压缩包上传与自定义容器镜像。自动保留版本记录，支持构建日志实时查看与一键回滚。',
    tags: ['Node / Bun / Python', '压缩包发版', 'OCI 镜像'],
  },
  {
    icon: Globe,
    title: '前端网页托管与泛域名网关',
    desc: '单活静态目录由网关直接输出，不启动后端容器、不消耗云函数算力。支持自动分配泛域名、自定义独立域名及全自动 HTTPS 证书。',
    tags: ['零容器直出', 'SPA 路由回退', '独立域名'],
  },
  {
    icon: Database,
    title: '应用隔离的内置数据层',
    desc: '开箱即用提供 Redis KV、轻量集合文档与独立 PostgreSQL Schema，按应用隔离访问边界，无需手动搭建维护数据库集群。',
    tags: ['PostgreSQL', 'Redis KV', '集合文档'],
  },
  {
    icon: HardDrive,
    title: '内置云存储与大文件分片上传',
    desc: '面向业务文件提供统一文件管理器，支持嵌套文件夹拖拽、大文件分片上传与断点重试，并提供公开直链与签名下载能力。',
    tags: ['拖拽文件夹', '分片上传', '公开与签名直链'],
  },
  {
    icon: Cpu,
    title: 'Docker 与 K3s 异构节点调度',
    desc: '通过加密反向隧道统一纳管云端 K3s Knative 弹性集群与本地轻量 Docker 主机，按需休眠与毫秒唤醒，最大化利用已有算力。',
    tags: ['K3s + Knative', 'Docker 节点', '反向隧道'],
  },
  {
    icon: ShieldCheck,
    title: '内置防刷护盾与透明用量观测',
    desc: '内置真实 IP 限流、异常自动临时封禁、泛域名负缓存与冷启动闸门；实时监控算力、调用、读写与出网流量，每一笔账单清晰可查。',
    tags: ['并发去重计费', '应用层防护', '实时日志'],
  },
];

const workflowSteps = [
  {
    step: '01',
    title: '上传代码或接入 MCP',
    desc: '在网页工作区拖拽压缩包、在线编辑源码，或直接让 AI 编程助手通过 MCP 协议提交代码与静态站点。',
  },
  {
    step: '02',
    title: '自动调度与安全隔离',
    desc: '平台自动完成依赖装配、节点分配、泛域名路由配置，并按应用挂载独立的数据库、KV 与云存储空间。',
  },
  {
    step: '03',
    title: '实时观测与弹性运行',
    desc: '在线查看实时日志、资源概况与预估费用；有流量自动唤醒、无流量自动休眠，业务增长时随时升配套餐。',
  },
];

const faqs = [
  {
    q: 'fndeck 适合部署哪类业务？',
    a: '非常适合 API 服务、联机小游戏 WebSocket 后端、AI Agent 与 Webhook、定时任务、前端静态站点以及需要内置数据库的全栈应用。',
  },
  {
    q: '云函数使用量（GBs）是怎么计费的？长连接会不会很贵？',
    a: '平台采用同应用并发去重口径：同一容器同时服务多条 HTTP 或 WebSocket 并发连接时，只按容器实际活跃时长计 1 份内存算力，不按连接数叠加，且剔除冷启动唤醒等待时间。',
  },
  {
    q: '需要自己额外购买和配置数据库、Redis 或对象存储吗？',
    a: '不需要。每个应用自带开箱即用的 KV、集合文档、云存储与前端静态托管，并可按需一键开通独立 PostgreSQL Schema，免去繁琐的基础设施运维。',
  },
  {
    q: '套餐额度用完后会直接停服还是继续扣费？',
    a: '由你按应用自主决定：默认关闭「超额转按量」，额度用满即拦截请求，绝不产生意外扣费；对生产关键应用可随时开启「超额转按量」，超出部分按实际用量平滑扣减。',
  },
];

function scrollToSection(id: string) {
  document.getElementById(id)?.scrollIntoView({ behavior: 'smooth', block: 'start' });
}

onMounted(async () => {
  void loadPublicSiteConfig();
  try {
    plans.value = (await getPublicBillingPlansApi()).plans || [];
  } catch {
    // 公开套餐接口异常时由 HomePlansSection 自动回退到完整 6 档默认展示
  }
});
</script>

<template>
  <main class="home-page">
    <!-- 顶部通栏导航 -->
    <header class="home-header">
      <div class="header-inner">
        <RouterLink to="/" class="brand-link" aria-label="返回 fndeck 首页">
          <span class="brand-mark" aria-hidden="true">
            <svg viewBox="0 0 48 48" fill="none">
              <path d="M24 28.5 39 35l-15 6.5L9 35l15-6.5Z" fill="#93C5FD" />
              <path d="M24 21.5 40 28l-16 7L8 28l16-6.5Z" fill="#2563EB" />
              <path d="m26 7-8 12h5.5L22 29l9-13h-5.5L26 7Z" fill="#FFFFFF" />
            </svg>
          </span>
          <span class="brand-name">{{ brandTitle }}</span>
        </RouterLink>

        <nav class="header-nav" aria-label="主导航">
          <button type="button" class="nav-link" @click="scrollToSection('capabilities')">产品能力</button>
          <button type="button" class="nav-link" @click="scrollToSection('workflow')">工作流程</button>
          <button type="button" class="nav-link" @click="scrollToSection('plans')">套餐方案</button>
          <RouterLink to="/docs" class="nav-link">开发文档</RouterLink>
          <button type="button" class="nav-link" @click="scrollToSection('faq')">常见问题</button>
        </nav>

        <div class="header-actions">
          <RouterLink to="/dashboard" class="header-console">
            <Boxes class="size-4" />
            <span>控制台</span>
          </RouterLink>
          <RouterLink v-if="user" to="/profile" class="header-user">
            <img v-if="user.avatar_url" :src="user.avatar_url" :alt="user.display_name || user.username" />
            <span v-else class="user-fallback"><UserRound class="size-4" /></span>
            <span>{{ user.display_name || user.username }}</span>
          </RouterLink>
          <RouterLink v-else to="/login" class="header-login">
            <LogIn class="size-4" />
            <span>登录 / 注册</span>
          </RouterLink>
        </div>
      </div>
    </header>

    <!-- 首屏 Hero 产品展示区 -->
    <section class="hero-band">
      <div class="hero-backdrop" aria-hidden="true" />
      <div class="hero-inner">
        <div class="hero-copy">
          <h1>云函数、容器与数据层，收进同一张控制甲板</h1>
          <p class="hero-lead">
            面向现代全栈应用与实时服务的轻量云平台。统一承接源码热加载、前端网页托管、内置数据库与异构节点调度，告别零散运维，专注业务交付。
          </p>
          <div class="hero-actions">
            <RouterLink :to="user ? '/dashboard' : '/login'" class="btn-primary">
              <span>{{ user ? '进入控制台' : '免费开始使用' }}</span>
              <ArrowRight class="size-4" />
            </RouterLink>
            <RouterLink to="/docs" class="btn-secondary">
              查看开发文档
            </RouterLink>
          </div>
          <div class="hero-highlights">
            <span>支持 Node / Bun / Python 与 OCI 镜像</span>
            <span>内置 PostgreSQL、Redis KV 与云存储</span>
            <span>原生支持 MCP 一键部署</span>
          </div>
        </div>

        <div class="hero-showcase-wrap">
          <HomeHeroShowcase />
        </div>
      </div>
    </section>

    <!-- 核心产品能力区 -->
    <section id="capabilities" class="section-band section-tinted">
      <div class="section-container">
        <div class="section-head">
          <h2>一套控制面，覆盖应用全生命周期</h2>
          <p>把发布、运行、数据存储、域名网关与安全防护整合为开箱即用的标准化能力，团队不再在多个后台间来回切换。</p>
        </div>

        <div class="cap-grid">
          <article v-for="item in capabilities" :key="item.title" class="cap-card">
            <div class="cap-icon">
              <component :is="item.icon" class="size-5" />
            </div>
            <h3>{{ item.title }}</h3>
            <p>{{ item.desc }}</p>
            <div class="cap-tags">
              <span v-for="tag in item.tags" :key="tag">{{ tag }}</span>
            </div>
          </article>
        </div>
      </div>
    </section>

    <!-- 工作流程区 -->
    <section id="workflow" class="section-band">
      <div class="section-container">
        <div class="section-head">
          <h2>三步上线，让每一次发布都清晰可控</h2>
          <p>无论是手工上传压缩包，还是通过 MCP 协议由 AI 辅助交付，发布流程始终统一、可观测、可回滚。</p>
        </div>

        <div class="workflow-grid">
          <article v-for="item in workflowSteps" :key="item.step" class="workflow-card">
            <span class="workflow-step">{{ item.step }}</span>
            <h3>{{ item.title }}</h3>
            <p>{{ item.desc }}</p>
          </article>
        </div>
      </div>
    </section>

    <!-- 全量套餐展示区（展示全部 6 档） -->
    <HomePlansSection :plans="plans" :is-logged-in="Boolean(user)" />

    <!-- 公开开发者文档速览区（无需登录即可直达完整开发文档） -->
    <HomeDocsSection />

    <!-- 常见问题区 -->
    <section id="faq" class="section-band">
      <div class="section-container">
        <div class="section-head">
          <h2>常见问题</h2>
          <p>关于适用场景、计费口径与基础设施边界的直接解答。</p>
        </div>

        <div class="faq-grid">
          <details v-for="(item, idx) in faqs" :key="item.q" :open="idx === 0" class="faq-item">
            <summary>
              <span>{{ item.q }}</span>
              <ChevronDown class="size-4 faq-chevron" />
            </summary>
            <p>{{ item.a }}</p>
          </details>
        </div>
      </div>
    </section>

    <!-- 底部行动号召横幅 -->
    <section class="cta-band">
      <div class="section-container">
        <div class="cta-card">
          <div>
            <h2>准备好把你的应用搬上 fndeck 了吗？</h2>
            <p>免费套餐即可完整体验云函数、前端静态托管、内置数据库与云存储，随时按需平滑升配。</p>
          </div>
          <div class="cta-actions">
            <RouterLink :to="user ? '/dashboard' : '/login'" class="cta-btn-white">
              <span>{{ user ? '进入控制台' : '立即免费开始' }}</span>
              <ArrowRight class="size-4" />
            </RouterLink>
          </div>
        </div>
      </div>
    </section>

    <!-- 页脚（含备案信息与统计展示区） -->
    <footer class="home-footer">
      <div class="footer-inner">
        <div class="footer-top-row">
          <RouterLink to="/" class="brand-link">
            <span class="brand-mark brand-mark-sm" aria-hidden="true">
              <svg viewBox="0 0 48 48" fill="none">
                <path d="M24 28.5 39 35l-15 6.5L9 35l15-6.5Z" fill="#93C5FD" />
                <path d="M24 21.5 40 28l-16 7L8 28l16-6.5Z" fill="#2563EB" />
                <path d="m26 7-8 12h5.5L22 29l9-13h-5.5L26 7Z" fill="#FFFFFF" />
              </svg>
            </span>
            <span class="brand-name brand-name-sm">{{ brandTitle }}</span>
          </RouterLink>
          <p class="footer-slogan">异构云函数与全栈应用控制甲板</p>
          <RouterLink to="/docs" class="nav-link">开发文档</RouterLink>
          <span class="footer-copy">{{ footerCopyright }}</span>
        </div>

        <div
          v-if="siteInfo.icp_number || siteInfo.psb_number || analyticsVisibleHtml"
          class="footer-compliance"
        >
          <a
            v-if="siteInfo.icp_number"
            href="https://beian.miit.gov.cn/"
            target="_blank"
            rel="noopener noreferrer"
            class="footer-legal-link"
          >
            {{ siteInfo.icp_number }}
          </a>
          <a
            v-if="siteInfo.psb_number"
            :href="psbHref"
            target="_blank"
            rel="noopener noreferrer"
            class="footer-legal-link"
          >
            <Shield class="size-3.5" />
            <span>{{ siteInfo.psb_number }}</span>
          </a>
          <span
            v-if="analyticsVisibleHtml"
            class="footer-analytics"
            v-html="analyticsVisibleHtml"
          />
        </div>
      </div>
    </footer>
  </main>
</template>

<style scoped>
/* 统一纯亮色产品展示页体系：零暗色背景、零绿色元素、严格统一字号层级 */
.home-page {
  min-height: 100vh;
  background: #ffffff;
  color: #0f172a;
  font-family: "Inter", -apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei", sans-serif;
}

/* 顶部导航 */
.home-header {
  position: sticky;
  top: 0;
  z-index: 40;
  background: rgba(255, 255, 255, 0.92);
  backdrop-filter: blur(12px);
  border-bottom: 1px solid #e2e8f0;
}

.header-inner {
  max-width: 1240px;
  height: 72px;
  margin: 0 auto;
  padding: 0 32px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 24px;
}

.brand-link {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  text-decoration: none;
  color: #0f172a;
}

.brand-mark {
  display: grid;
  place-items: center;
  width: 36px;
  height: 36px;
  border-radius: 10px;
  background: linear-gradient(135deg, #1d4ed8, #1e3a8a);
  box-shadow: 0 4px 12px rgba(29, 78, 216, 0.22);
}

.brand-mark svg {
  width: 26px;
  height: 26px;
}

.brand-mark-sm {
  width: 30px;
  height: 30px;
  border-radius: 8px;
}

.brand-mark-sm svg {
  width: 22px;
  height: 22px;
}

.brand-name {
  font-size: 20px;
  font-weight: 700;
  letter-spacing: -0.03em;
  color: #0f172a;
}

.brand-name-sm {
  font-size: 18px;
}

.header-nav {
  display: flex;
  align-items: center;
  gap: 8px;
}

.nav-link {
  border: none;
  background: transparent;
  padding: 8px 14px;
  border-radius: 8px;
  font-size: 14px;
  font-weight: 500;
  color: #475569;
  text-decoration: none;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.nav-link:hover {
  background: #f1f5f9;
  color: #0f172a;
}

.header-actions {
  display: flex;
  align-items: center;
  gap: 12px;
}

.header-console {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 8px 14px;
  border-radius: 8px;
  font-size: 14px;
  font-weight: 500;
  color: #334155;
  text-decoration: none;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.header-console:hover {
  background: #f1f5f9;
  color: #0f172a;
}

.header-login {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 9px 18px;
  border-radius: 9px;
  background: #1d4ed8;
  color: #ffffff;
  font-size: 14px;
  font-weight: 600;
  text-decoration: none;
  transition: background-color 0.15s ease;
}

.header-login:hover {
  background: #1e40af;
}

.header-user {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 5px 12px 5px 6px;
  border-radius: 999px;
  border: 1px solid #dbe4f0;
  background: #f8fafc;
  color: #0f172a;
  font-size: 14px;
  font-weight: 500;
  text-decoration: none;
}

.header-user img,
.user-fallback {
  width: 28px;
  height: 28px;
  border-radius: 50%;
  object-fit: cover;
  display: grid;
  place-items: center;
  background: #eff6ff;
  color: #1d4ed8;
}

/* 首屏 Hero 区域 */
.hero-band {
  position: relative;
  overflow: hidden;
  padding: 76px 0 92px;
  background: linear-gradient(180deg, #f8fbff 0%, #ffffff 72%);
}

.hero-backdrop {
  position: absolute;
  inset: 0;
  pointer-events: none;
  background-image:
    radial-gradient(ellipse 68% 44% at 50% 0%, rgba(37, 99, 235, 0.1), transparent 70%),
    linear-gradient(to right, rgba(148, 163, 184, 0.08) 1px, transparent 1px),
    linear-gradient(to bottom, rgba(148, 163, 184, 0.08) 1px, transparent 1px);
  background-size: 100% 100%, 48px 48px, 48px 48px;
  mask-image: linear-gradient(180deg, rgba(0, 0, 0, 0.65) 0%, transparent 72%);
}

.hero-inner {
  position: relative;
  z-index: 1;
  max-width: 1240px;
  margin: 0 auto;
  padding: 0 32px;
}

.hero-copy {
  max-width: 820px;
  margin: 0 auto;
  text-align: center;
}

.hero-copy h1 {
  margin: 0;
  font-size: clamp(34px, 4.2vw, 52px);
  font-weight: 700;
  line-height: 1.2;
  letter-spacing: -0.025em;
  color: #0f172a;
}

.hero-lead {
  max-width: 680px;
  margin: 22px auto 0;
  font-size: 17px;
  line-height: 1.75;
  color: #475569;
}

.hero-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: center;
  gap: 14px;
  margin-top: 32px;
}

.btn-primary {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  padding: 13px 26px;
  border-radius: 10px;
  background: #1d4ed8;
  color: #ffffff;
  font-size: 15px;
  font-weight: 600;
  text-decoration: none;
  box-shadow: 0 8px 22px rgba(29, 78, 216, 0.24);
  transition: background-color 0.15s ease, box-shadow 0.15s ease;
}

.btn-primary:hover {
  background: #1e40af;
  box-shadow: 0 10px 26px rgba(29, 78, 216, 0.3);
}

.btn-secondary {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 13px 24px;
  border-radius: 10px;
  border: 1px solid #cbd5e1;
  background: #ffffff;
  color: #0f172a;
  font-size: 15px;
  font-weight: 600;
  text-decoration: none;
  cursor: pointer;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}

.btn-secondary:hover {
  background: #f8fafc;
  border-color: #94a3b8;
}

.hero-highlights {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: center;
  gap: 10px 28px;
  margin-top: 28px;
  font-size: 14px;
  color: #64748b;
}

.hero-highlights span {
  position: relative;
  padding-left: 14px;
}

.hero-highlights span::before {
  content: "";
  position: absolute;
  left: 0;
  top: 50%;
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: #2563eb;
  transform: translateY(-50%);
}

.hero-showcase-wrap {
  max-width: 1120px;
  margin: 52px auto 0;
}

/* 通用板块布局 */
.section-band {
  padding: 92px 0;
  background: #ffffff;
}

.section-tinted {
  background: #f7f9fc;
  border-top: 1px solid #e2e8f0;
  border-bottom: 1px solid #e2e8f0;
}

.section-container {
  max-width: 1240px;
  margin: 0 auto;
  padding: 0 32px;
}

.section-head {
  max-width: 720px;
  margin: 0 auto 52px;
  text-align: center;
}

.section-head h2 {
  margin: 0;
  font-size: clamp(26px, 2.8vw, 34px);
  font-weight: 700;
  line-height: 1.25;
  letter-spacing: -0.02em;
  color: #0f172a;
}

.section-head p {
  margin: 14px 0 0;
  font-size: 16px;
  line-height: 1.7;
  color: #475569;
}

/* 产品能力 3×2 网格 */
.cap-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 24px;
}

.cap-card {
  display: flex;
  flex-direction: column;
  padding: 28px;
  background: #ffffff;
  border: 1px solid #e2e8f0;
  border-radius: 16px;
}

.cap-icon {
  display: grid;
  place-items: center;
  width: 44px;
  height: 44px;
  border-radius: 11px;
  background: #eff6ff;
  border: 1px solid #dbeafe;
  color: #1d4ed8;
}

.cap-card h3 {
  margin: 20px 0 0;
  font-size: 18px;
  font-weight: 600;
  line-height: 1.35;
  color: #0f172a;
}

.cap-card p {
  margin: 10px 0 0;
  flex: 1;
  font-size: 14px;
  line-height: 1.7;
  color: #475569;
}

.cap-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 20px;
  padding-top: 16px;
  border-top: 1px solid #f1f5f9;
}

.cap-tags span {
  padding: 4px 10px;
  border-radius: 6px;
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  font-size: 13px;
  color: #334155;
}

/* 三步工作流程 */
.workflow-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 24px;
}

.workflow-card {
  padding: 30px 28px;
  background: #f8fbff;
  border: 1px solid #dbe4f0;
  border-radius: 16px;
}

.workflow-step {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 40px;
  height: 40px;
  border-radius: 10px;
  background: #1d4ed8;
  color: #ffffff;
  font-family: var(--mono);
  font-size: 14px;
  font-weight: 700;
}

.workflow-card h3 {
  margin: 20px 0 0;
  font-size: 18px;
  font-weight: 600;
  color: #0f172a;
}

.workflow-card p {
  margin: 10px 0 0;
  font-size: 14px;
  line-height: 1.7;
  color: #475569;
}

/* 常见问题 */
.faq-grid {
  max-width: 920px;
  margin: 0 auto;
  display: grid;
  grid-template-columns: 1fr;
  gap: 14px;
}

.faq-item {
  padding: 20px 24px;
  background: #ffffff;
  border: 1px solid #e2e8f0;
  border-radius: 12px;
}

.faq-item summary {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  cursor: pointer;
  list-style: none;
  font-size: 16px;
  font-weight: 600;
  color: #0f172a;
}

.faq-item summary::-webkit-details-marker {
  display: none;
}

.faq-chevron {
  color: #64748b;
  flex-shrink: 0;
  transition: transform 0.2s ease;
}

.faq-item[open] .faq-chevron {
  transform: rotate(180deg);
  color: #1d4ed8;
}

.faq-item p {
  margin: 12px 0 0;
  font-size: 14px;
  line-height: 1.75;
  color: #475569;
}

/* 底部蓝底高亮号召横幅 */
.cta-band {
  padding: 0 0 88px;
  background: #ffffff;
}

.cta-card {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 24px;
  padding: 44px 48px;
  border-radius: 20px;
  background: linear-gradient(135deg, #1d4ed8 0%, #1e40af 100%);
  color: #ffffff;
  box-shadow: 0 18px 40px rgba(29, 78, 216, 0.2);
}

.cta-card h2 {
  margin: 0;
  font-size: clamp(24px, 2.5vw, 30px);
  font-weight: 700;
  line-height: 1.3;
}

.cta-card p {
  margin: 10px 0 0;
  font-size: 15px;
  line-height: 1.65;
  color: #dbeafe;
}

.cta-btn-white {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 13px 26px;
  border-radius: 10px;
  background: #ffffff;
  color: #1d4ed8;
  font-size: 15px;
  font-weight: 600;
  text-decoration: none;
  transition: background-color 0.15s ease;
}

.cta-btn-white:hover {
  background: #eff6ff;
}

/* 页脚 */
.home-footer {
  background: #f7f9fc;
  border-top: 1px solid #e2e8f0;
}

.footer-inner {
  max-width: 1240px;
  margin: 0 auto;
  padding: 26px 32px;
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.footer-top-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}

.footer-slogan {
  margin: 0;
  font-size: 14px;
  color: #64748b;
}

.footer-copy {
  font-size: 14px;
  color: #64748b;
}

.footer-compliance {
  padding-top: 14px;
  border-top: 1px solid #e2e8f0;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: center;
  gap: 10px 24px;
  font-size: 13px;
  color: #64748b;
}

.footer-legal-link {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  color: #64748b;
  text-decoration: none;
  transition: color 0.15s ease;
}

.footer-legal-link:hover {
  color: #1d4ed8;
}

.footer-analytics {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  color: #64748b;
}

.footer-analytics :deep(a) {
  color: #64748b;
  text-decoration: none;
}

.footer-analytics :deep(a:hover) {
  color: #1d4ed8;
}

@media (max-width: 1024px) {
  .cap-grid,
  .workflow-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 820px) {
  .header-nav {
    display: none;
  }

  .cap-grid,
  .workflow-grid {
    grid-template-columns: 1fr;
  }

  .cta-card {
    padding: 32px 24px;
  }
}

@media (max-width: 640px) {
  .header-inner,
  .hero-inner,
  .section-container,
  .footer-inner {
    padding-left: 20px;
    padding-right: 20px;
  }

  .header-console {
    display: none;
  }

  .hero-band {
    padding: 52px 0 64px;
  }

  .section-band {
    padding: 64px 0;
  }
}

@media (prefers-reduced-motion: reduce) {
  .btn-primary,
  .btn-secondary,
  .nav-link,
  .faq-chevron {
    transition: none;
  }
}
</style>
