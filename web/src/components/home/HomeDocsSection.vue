<script setup lang="ts">
import { ArrowRight, BookOpen } from 'lucide-vue-next';
import { homeDocCards } from '@/data/devDocs';
</script>

<template>
  <section id="docs" class="docs-section">
    <div class="docs-container">
      <div class="docs-head">
        <div class="docs-head-copy">
          <span class="docs-kicker">
            <BookOpen class="size-3.5" />
            <span>开放开发者文档 · 无需登录即可查阅</span>
          </span>
          <h2>开箱即用的开发指南与接口契约</h2>
          <p>
            从 3 分钟快速上线、AI 编程助手 MCP 接入，到原子 KV、PostgreSQL 代理与直连计费、多实例粘性路由，所有开发细节一站查阅。
          </p>
        </div>
        <RouterLink to="/docs" class="docs-all-btn">
          <span>阅读完整开发文档</span>
          <ArrowRight class="size-4" />
        </RouterLink>
      </div>

      <div class="docs-grid">
        <RouterLink
          v-for="card in homeDocCards"
          :key="card.sectionId"
          :to="`/docs/${card.sectionId}`"
          class="doc-card"
        >
          <div class="doc-card-top">
            <span class="doc-badge">{{ card.badge }}</span>
            <ArrowRight class="size-4 doc-card-arrow" />
          </div>
          <h3>{{ card.title }}</h3>
          <p>{{ card.desc }}</p>
          <div class="doc-tags">
            <span v-for="tag in card.highlights" :key="tag">{{ tag }}</span>
          </div>
        </RouterLink>
      </div>
    </div>
  </section>
</template>

<style scoped>
.docs-section {
  padding: 88px 0;
  background: #f8fafc;
  border-top: 1px solid #e2e8f0;
  border-bottom: 1px solid #e2e8f0;
}

.docs-container {
  width: 100%;
  padding: 0 clamp(20px, 3vw, 48px);
}

.docs-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  justify-content: space-between;
  gap: 20px;
  margin-bottom: 40px;
}

.docs-head-copy {
  flex: 1;
  min-width: 280px;
}

.docs-kicker {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 5px 11px;
  border-radius: 999px;
  background: #eff6ff;
  border: 1px solid #bfdbfe;
  color: #1d4ed8;
  font-size: 12px;
  font-weight: 600;
  margin-bottom: 14px;
}

.docs-head h2 {
  margin: 0 0 10px;
  font-size: 32px;
  font-weight: 700;
  letter-spacing: -0.025em;
  color: #0f172a;
}

.docs-head p {
  margin: 0;
  font-size: 15px;
  line-height: 1.7;
  color: #475569;
}

.docs-all-btn {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 11px 20px;
  border-radius: 10px;
  background: #1d4ed8;
  color: #ffffff;
  font-size: 14px;
  font-weight: 600;
  text-decoration: none;
  box-shadow: 0 4px 14px rgba(29, 78, 216, 0.22);
  transition: background-color 0.15s ease, transform 0.15s ease;
}

.docs-all-btn:hover {
  background: #1e40af;
  transform: translateY(-1px);
}

.docs-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 20px;
}

.doc-card {
  display: flex;
  flex-direction: column;
  padding: 24px;
  border-radius: 16px;
  border: 1px solid #e2e8f0;
  background: #ffffff;
  text-decoration: none;
  color: inherit;
  transition: border-color 0.18s ease, box-shadow 0.18s ease, transform 0.18s ease;
}

.doc-card:hover {
  border-color: #93c5fd;
  box-shadow: 0 12px 28px rgba(15, 23, 42, 0.06);
  transform: translateY(-2px);
}

.doc-card-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 14px;
}

.doc-badge {
  display: inline-flex;
  align-items: center;
  padding: 3px 9px;
  border-radius: 6px;
  background: #eff6ff;
  color: #1d4ed8;
  font-size: 12px;
  font-weight: 600;
}

.doc-card-arrow {
  color: #94a3b8;
  transition: color 0.15s ease, transform 0.15s ease;
}

.doc-card:hover .doc-card-arrow {
  color: #1d4ed8;
  transform: translateX(3px);
}

.doc-card h3 {
  margin: 0 0 8px;
  font-size: 17px;
  font-weight: 700;
  color: #0f172a;
}

.doc-card p {
  margin: 0 0 16px;
  font-size: 13.5px;
  line-height: 1.65;
  color: #475569;
  flex: 1;
}

.doc-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.doc-tags span {
  padding: 3px 9px;
  border-radius: 6px;
  background: #f1f5f9;
  color: #334155;
  font-size: 11.5px;
  font-weight: 500;
}

@media (max-width: 1024px) {
  .docs-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 640px) {
  .docs-section {
    padding: 64px 0;
  }
  .docs-container {
    padding: 0 20px;
  }
  .docs-head h2 {
    font-size: 26px;
  }
  .docs-grid {
    grid-template-columns: 1fr;
  }
}
</style>
