<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import {
  ArrowLeft,
  ArrowRight,
  BookOpen,
  Boxes,
  Info,
  LogIn,
  Search,
  UserRound,
} from 'lucide-vue-next';
import { useSession } from '@/composables/useSession';
import { useSiteConfig } from '@/composables/useSiteConfig';
import { buildDevDocSections } from '@/data/devDocs';
import DocCodeBlock from '@/components/docs/DocCodeBlock.vue';

const route = useRoute();
const router = useRouter();
const { user } = useSession();
const { siteInfo, loadPublicSiteConfig } = useSiteConfig();

const keyword = ref('');
const activeId = ref('quickstart');

const brandTitle = computed(() => siteInfo.site_title || 'fndeck');
const currentOrigin = computed(() =>
  typeof window !== 'undefined' && window.location.origin
    ? window.location.origin
    : 'https://fn.example.com',
);

const allSections = computed(() => buildDevDocSections(currentOrigin.value, brandTitle.value));

const filteredSections = computed(() => {
  const q = keyword.value.trim().toLowerCase();
  if (!q) return allSections.value;
  return allSections.value.filter((sec) => {
    const parts = [
      sec.title,
      sec.shortTitle,
      sec.badge,
      sec.summary,
      ...(sec.paragraphs || []),
      ...(sec.callout?.items || []),
      ...(sec.codes || []).map((c) => `${c.title} ${c.code}`),
      ...(sec.tables || []).flatMap((t) => [t.caption || '', ...t.headers, ...t.rows.flat()]),
    ];
    return parts.join(' ').toLowerCase().includes(q);
  });
});

function scrollToDocSection(id: string, updateRoute = true) {
  activeId.value = id;
  if (updateRoute && route.params.section !== id) {
    void router.replace({ name: 'docs', params: { section: id } });
  }
  void nextTick(() => {
    const el = document.getElementById(`doc-${id}`);
    if (el) {
      el.scrollIntoView({ behavior: 'smooth', block: 'start' });
    }
  });
}

watch(
  () => route.params.section,
  (raw) => {
    const target = typeof raw === 'string' && raw.trim() ? raw.trim() : 'quickstart';
    if (allSections.value.some((s) => s.id === target)) {
      activeId.value = target;
      if (raw) {
        scrollToDocSection(target, false);
      }
    }
  },
  { immediate: true },
);

onMounted(() => {
  void loadPublicSiteConfig();
  const raw = typeof route.params.section === 'string' ? route.params.section.trim() : '';
  if (raw && allSections.value.some((s) => s.id === raw)) {
    scrollToDocSection(raw, false);
  }
});
</script>

<template>
  <main class="docs-page">
    <!-- 顶部通栏导航（与官网首页保持一致的纯亮色体系） -->
    <header class="docs-header">
      <div class="header-inner">
        <RouterLink to="/" class="brand-link" aria-label="返回首页">
          <span class="brand-mark" aria-hidden="true">
            <svg viewBox="0 0 48 48" fill="none">
              <path d="M24 28.5 39 35l-15 6.5L9 35l15-6.5Z" fill="#93C5FD" />
              <path d="M24 21.5 40 28l-16 7L8 28l16-6.5Z" fill="#2563EB" />
              <path d="m26 7-8 12h5.5L22 29l9-13h-5.5L26 7Z" fill="#FFFFFF" />
            </svg>
          </span>
          <span class="brand-name">{{ brandTitle }}</span>
        </RouterLink>

        <nav class="header-nav" aria-label="文档导航">
          <RouterLink to="/" class="nav-link">
            <ArrowLeft class="size-3.5" />
            <span>返回首页</span>
          </RouterLink>
          <RouterLink to="/docs" class="nav-link nav-link-active">
            <BookOpen class="size-3.5" />
            <span>开发文档</span>
          </RouterLink>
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

    <!-- 文档页顶部横幅 -->
    <section class="docs-banner">
      <div class="docs-banner-inner">
        <div class="banner-badge">
          <BookOpen class="size-3.5" />
          <span>{{ brandTitle }} 公开开发者文档 · 面向所有访客开放</span>
        </div>
        <h1>开发者文档与平台接口契约</h1>
        <p>
          覆盖快速上手、AI 编程助手 MCP 接入、Node / Bun / Python / OCI 镜像与静态托管写法、O(1) 原子 KV、PostgreSQL 代理与套餐直连计费、多实例粘性路由与安全边界。
        </p>

        <!-- 移动端/平板快捷章节条 -->
        <div class="mobile-toc" role="navigation" aria-label="章节快速切换">
          <button
            v-for="sec in allSections"
            :key="sec.id"
            type="button"
            class="mobile-toc-pill"
            :class="{ active: activeId === sec.id }"
            @click="scrollToDocSection(sec.id)"
          >
            {{ sec.shortTitle }}
          </button>
        </div>
      </div>
    </section>

    <!-- 主体两栏布局：左侧粘性目录 + 右侧正文 -->
    <div class="docs-layout">
      <aside class="docs-sidebar" aria-label="文档目录">
        <div class="sidebar-sticky">
          <div class="sidebar-search">
            <Search class="size-4 sidebar-search-icon" />
            <input
              v-model="keyword"
              type="text"
              class="sidebar-search-input"
              placeholder="搜索章节、接口或环境变量..."
            />
          </div>

          <div class="sidebar-label">章节目录</div>
          <nav class="sidebar-nav">
            <button
              v-for="sec in allSections"
              :key="sec.id"
              type="button"
              class="sidebar-item"
              :class="{ active: activeId === sec.id }"
              @click="scrollToDocSection(sec.id)"
            >
              <span class="sidebar-item-title">{{ sec.shortTitle }}</span>
              <span class="sidebar-item-badge">{{ sec.badge }}</span>
            </button>
          </nav>

          <div class="sidebar-tip">
            <div class="sidebar-tip-title">当前 MCP 端点</div>
            <code class="sidebar-tip-code">{{ currentOrigin }}/mcp</code>
            <RouterLink :to="user ? '/profile?tab=access' : '/login'" class="sidebar-tip-link">
              <span>{{ user ? '前往签发个人访问令牌 (PAT)' : '登录后签发个人访问令牌' }}</span>
              <ArrowRight class="size-3.5" />
            </RouterLink>
          </div>
        </div>
      </aside>

      <div class="docs-content">
        <div v-if="filteredSections.length === 0" class="docs-empty">
          <p>未找到包含「{{ keyword }}」的文档内容。</p>
          <button type="button" class="docs-reset-btn" @click="keyword = ''">清空搜索条件</button>
        </div>

        <article
          v-for="sec in filteredSections"
          :id="`doc-${sec.id}`"
          :key="sec.id"
          class="doc-section-card"
        >
          <div class="doc-section-head">
            <span class="doc-section-badge">{{ sec.badge }}</span>
            <h2>{{ sec.title }}</h2>
            <p class="doc-section-summary">{{ sec.summary }}</p>
          </div>

          <div v-if="sec.paragraphs?.length" class="doc-paragraphs">
            <p v-for="(p, idx) in sec.paragraphs" :key="idx">{{ p }}</p>
          </div>

          <div v-if="sec.callout" class="doc-callout">
            <div class="doc-callout-title">
              <Info class="size-4" />
              <span>{{ sec.callout.title }}</span>
            </div>
            <ul>
              <li v-for="(item, idx) in sec.callout.items" :key="idx">{{ item }}</li>
            </ul>
          </div>

          <div v-if="sec.codes?.length" class="doc-codes-stack">
            <DocCodeBlock
              v-for="(codeItem, idx) in sec.codes"
              :key="idx"
              :title="codeItem.title"
              :lang="codeItem.lang"
              :code="codeItem.code"
            />
          </div>

          <div v-if="sec.tables?.length" class="doc-tables-stack">
            <div v-for="(tbl, idx) in sec.tables" :key="idx" class="doc-table-wrap">
              <div v-if="tbl.caption" class="doc-table-caption">{{ tbl.caption }}</div>
              <div class="doc-table-scroll">
                <table class="doc-table">
                  <thead>
                    <tr>
                      <th v-for="h in tbl.headers" :key="h">{{ h }}</th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr v-for="(row, rIdx) in tbl.rows" :key="rIdx">
                      <td v-for="(cell, cIdx) in row" :key="cIdx" :class="{ 'doc-cell-key': cIdx === 0 }">
                        {{ cell }}
                      </td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </div>
          </div>
        </article>

        <!-- 底部快速行动卡片 -->
        <section class="docs-footer-cta">
          <div>
            <h3>准备好部署第一个应用了吗？</h3>
            <p>免费套餐即可完整体验热加载云函数、零容器静态托管、原子 KV、云存储与 MCP 自动化交付。</p>
          </div>
          <div class="docs-footer-actions">
            <RouterLink to="/" class="btn-outline">返回首页</RouterLink>
            <RouterLink :to="user ? '/dashboard' : '/login'" class="btn-solid">
              <span>{{ user ? '进入控制台' : '立即免费开始' }}</span>
              <ArrowRight class="size-4" />
            </RouterLink>
          </div>
        </section>
      </div>
    </div>
  </main>
</template>

<style scoped>
/* 与官网首页完全统一的纯亮色产品文档体系（零暗色背景、零绿色元素） */
.docs-page {
  min-height: 100vh;
  background: #ffffff;
  color: #0f172a;
  font-family: "Inter", -apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei", sans-serif;
}

.docs-header {
  position: sticky;
  top: 0;
  z-index: 40;
  background: rgba(255, 255, 255, 0.94);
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

.brand-name {
  font-size: 20px;
  font-weight: 700;
  letter-spacing: -0.03em;
  color: #0f172a;
}

.header-nav {
  display: flex;
  align-items: center;
  gap: 8px;
}

.nav-link {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 8px 14px;
  border-radius: 8px;
  font-size: 14px;
  font-weight: 500;
  color: #475569;
  text-decoration: none;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.nav-link:hover {
  background: #f1f5f9;
  color: #0f172a;
}

.nav-link-active {
  background: #eff6ff;
  color: #1d4ed8;
  font-weight: 600;
}

.header-actions {
  display: flex;
  align-items: center;
  gap: 10px;
}

.header-console,
.header-user,
.header-login {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 38px;
  padding: 0 14px;
  border-radius: 10px;
  font-size: 13.5px;
  font-weight: 600;
  text-decoration: none;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}

.header-console {
  border: 1px solid #cbd5e1;
  background: #ffffff;
  color: #0f172a;
}

.header-console:hover {
  border-color: #93c5fd;
  background: #f8fafc;
}

.header-login {
  background: #1d4ed8;
  color: #ffffff;
}

.header-login:hover {
  background: #1e40af;
}

.header-user {
  border: 1px solid #e2e8f0;
  background: #f8fafc;
  color: #0f172a;
}

.header-user img,
.user-fallback {
  width: 22px;
  height: 22px;
  border-radius: 999px;
  object-fit: cover;
}

.user-fallback {
  display: grid;
  place-items: center;
  background: #dbeafe;
  color: #1d4ed8;
}

/* 顶部横幅 */
.docs-banner {
  background: linear-gradient(180deg, #f8fafc 0%, #ffffff 100%);
  border-bottom: 1px solid #e2e8f0;
  padding: 44px 0 36px;
}

.docs-banner-inner {
  max-width: 1240px;
  margin: 0 auto;
  padding: 0 32px;
}

.banner-badge {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 5px 12px;
  border-radius: 999px;
  background: #eff6ff;
  border: 1px solid #bfdbfe;
  color: #1d4ed8;
  font-size: 12px;
  font-weight: 600;
  margin-bottom: 14px;
}

.docs-banner h1 {
  margin: 0 0 10px;
  font-size: 34px;
  font-weight: 800;
  letter-spacing: -0.03em;
  color: #0f172a;
}

.docs-banner p {
  margin: 0;
  max-width: 820px;
  font-size: 15px;
  line-height: 1.75;
  color: #475569;
}

.mobile-toc {
  display: none;
  margin-top: 20px;
  gap: 8px;
  overflow-x: auto;
  padding-bottom: 4px;
}

.mobile-toc-pill {
  border: 1px solid #cbd5e1;
  background: #ffffff;
  color: #334155;
  padding: 6px 12px;
  border-radius: 999px;
  font-size: 12.5px;
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
}

.mobile-toc-pill.active {
  border-color: #1d4ed8;
  background: #eff6ff;
  color: #1d4ed8;
  font-weight: 600;
}

/* 主体两栏 */
.docs-layout {
  max-width: 1240px;
  margin: 0 auto;
  padding: 36px 32px 80px;
  display: grid;
  grid-template-columns: 276px minmax(0, 1fr);
  gap: 36px;
  align-items: start;
}

.sidebar-sticky {
  position: sticky;
  top: 96px;
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.sidebar-search {
  position: relative;
}

.sidebar-search-icon {
  position: absolute;
  left: 11px;
  top: 50%;
  transform: translateY(-50%);
  color: #94a3b8;
  pointer-events: none;
}

.sidebar-search-input {
  width: 100%;
  height: 38px;
  padding: 0 12px 0 34px;
  border-radius: 10px;
  border: 1px solid #cbd5e1;
  background: #ffffff;
  color: #0f172a;
  font-size: 13px;
  outline: none;
  transition: border-color 0.15s ease, box-shadow 0.15s ease;
}

.sidebar-search-input:focus {
  border-color: #2563eb;
  box-shadow: 0 0 0 3px rgba(37, 99, 235, 0.12);
}

.sidebar-label {
  font-size: 11.5px;
  font-weight: 700;
  letter-spacing: 0.04em;
  text-transform: uppercase;
  color: #64748b;
  padding: 0 6px;
}

.sidebar-nav {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.sidebar-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
  padding: 9px 12px;
  border-radius: 10px;
  border: 1px solid transparent;
  background: transparent;
  color: #334155;
  font-size: 13.5px;
  font-weight: 500;
  text-align: left;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease, border-color 0.15s ease;
}

.sidebar-item:hover {
  background: #f8fafc;
  color: #0f172a;
}

.sidebar-item.active {
  background: #eff6ff;
  border-color: #bfdbfe;
  color: #1d4ed8;
  font-weight: 600;
}

.sidebar-item-badge {
  font-size: 11px;
  color: #64748b;
  flex-shrink: 0;
}

.sidebar-item.active .sidebar-item-badge {
  color: #2563eb;
}

.sidebar-tip {
  padding: 14px;
  border-radius: 12px;
  border: 1px solid #e2e8f0;
  background: #f8fafc;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.sidebar-tip-title {
  font-size: 12px;
  font-weight: 700;
  color: #334155;
}

.sidebar-tip-code {
  display: block;
  padding: 7px 9px;
  border-radius: 8px;
  background: #ffffff;
  border: 1px solid #e2e8f0;
  color: #1d4ed8;
  font-size: 11.5px;
  word-break: break-all;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.sidebar-tip-link {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 12px;
  font-weight: 600;
  color: #1d4ed8;
  text-decoration: none;
}

.sidebar-tip-link:hover {
  text-decoration: underline;
}

/* 右侧正文 */
.docs-content {
  display: flex;
  flex-direction: column;
  gap: 28px;
  min-width: 0;
}

.docs-empty {
  padding: 48px 24px;
  border-radius: 16px;
  border: 1px dashed #cbd5e1;
  background: #f8fafc;
  text-align: center;
  color: #475569;
}

.docs-reset-btn {
  margin-top: 12px;
  padding: 7px 14px;
  border-radius: 8px;
  border: 1px solid #cbd5e1;
  background: #ffffff;
  color: #0f172a;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
}

.doc-section-card {
  scroll-margin-top: 96px;
  padding: 28px;
  border-radius: 16px;
  border: 1px solid #e2e8f0;
  background: #ffffff;
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.doc-section-badge {
  display: inline-flex;
  align-items: center;
  padding: 3px 9px;
  border-radius: 6px;
  background: #eff6ff;
  color: #1d4ed8;
  font-size: 12px;
  font-weight: 600;
  margin-bottom: 8px;
}

.doc-section-head h2 {
  margin: 0 0 8px;
  font-size: 22px;
  font-weight: 700;
  letter-spacing: -0.02em;
  color: #0f172a;
}

.doc-section-summary {
  margin: 0;
  font-size: 14.5px;
  line-height: 1.75;
  color: #334155;
}

.doc-paragraphs {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.doc-paragraphs p {
  margin: 0;
  font-size: 14px;
  line-height: 1.75;
  color: #475569;
}

.doc-callout {
  padding: 16px 18px;
  border-radius: 12px;
  border: 1px solid #bfdbfe;
  background: #eff6ff;
}

.doc-callout-title {
  display: flex;
  align-items: center;
  gap: 7px;
  font-size: 13.5px;
  font-weight: 700;
  color: #1e3a8a;
  margin-bottom: 8px;
}

.doc-callout ul {
  margin: 0;
  padding-left: 18px;
  display: flex;
  flex-direction: column;
  gap: 6px;
  font-size: 13.5px;
  line-height: 1.68;
  color: #1e40af;
}

.doc-codes-stack,
.doc-tables-stack {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.doc-table-wrap {
  border: 1px solid #e2e8f0;
  border-radius: 12px;
  overflow: hidden;
}

.doc-table-caption {
  padding: 10px 14px;
  background: #f8fafc;
  border-bottom: 1px solid #e2e8f0;
  font-size: 12.5px;
  font-weight: 700;
  color: #334155;
}

.doc-table-scroll {
  overflow-x: auto;
}

.doc-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 13px;
  text-align: left;
}

.doc-table th {
  padding: 10px 14px;
  background: #f8fafc;
  color: #475569;
  font-weight: 600;
  border-bottom: 1px solid #e2e8f0;
  white-space: nowrap;
}

.doc-table td {
  padding: 11px 14px;
  border-bottom: 1px solid #f1f5f9;
  color: #334155;
  line-height: 1.6;
  vertical-align: top;
}

.doc-table tbody tr:last-child td {
  border-bottom: none;
}

.doc-cell-key {
  font-weight: 600;
  color: #0f172a;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  white-space: nowrap;
}

/* 底部行动卡 */
.docs-footer-cta {
  padding: 26px 28px;
  border-radius: 16px;
  border: 1px solid #bfdbfe;
  background: linear-gradient(135deg, #eff6ff 0%, #f8fafc 100%);
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 18px;
}

.docs-footer-cta h3 {
  margin: 0 0 6px;
  font-size: 18px;
  font-weight: 700;
  color: #0f172a;
}

.docs-footer-cta p {
  margin: 0;
  font-size: 13.5px;
  color: #475569;
}

.docs-footer-actions {
  display: flex;
  align-items: center;
  gap: 10px;
}

.btn-outline,
.btn-solid {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 40px;
  padding: 0 18px;
  border-radius: 10px;
  font-size: 14px;
  font-weight: 600;
  text-decoration: none;
}

.btn-outline {
  border: 1px solid #cbd5e1;
  background: #ffffff;
  color: #0f172a;
}

.btn-outline:hover {
  border-color: #93c5fd;
  background: #f8fafc;
}

.btn-solid {
  background: #1d4ed8;
  color: #ffffff;
}

.btn-solid:hover {
  background: #1e40af;
}

@media (max-width: 960px) {
  .docs-layout {
    grid-template-columns: 1fr;
    padding: 24px 20px 64px;
  }
  .docs-sidebar {
    display: none;
  }
  .mobile-toc {
    display: flex;
  }
  .header-inner,
  .docs-banner-inner {
    padding: 0 20px;
  }
  .doc-section-card {
    padding: 20px;
  }
  .docs-banner h1 {
    font-size: 26px;
  }
}
</style>
