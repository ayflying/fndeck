<script setup lang="ts">
import { ref } from 'vue';
import { Activity, Cpu, Database, Globe, Layers, Rocket, Server } from 'lucide-vue-next';

type ShowcaseTab = 'apps' | 'usage' | 'cluster';

const activeTab = ref<ShowcaseTab>('apps');

const tabs: { key: ShowcaseTab; label: string }[] = [
  { key: 'apps', label: '应用与发版' },
  { key: 'usage', label: '资源与用量' },
  { key: 'cluster', label: '节点与数据层' },
];

const demoApps = [
  {
    name: 'realtime-room',
    mode: 'Node / Bun 热加载',
    plan: '标准版',
    domain: 'realtime-room-team.fn.example.com',
    replicas: '1 / 4 弹性副本',
    version: 'v18 · 2 分钟前发布',
  },
  {
    name: 'ai-webhook-worker',
    mode: 'Python 3.12 运行时',
    plan: '专业版',
    domain: 'ai-webhook-team.fn.example.com',
    replicas: '2 / 8 弹性副本',
    version: 'v42 · 18 分钟前发布',
  },
  {
    name: 'portal-web',
    mode: '前端网页静态托管',
    plan: '基础版',
    domain: 'portal-team.fn.example.com',
    replicas: '网关直出 · 零容器',
    version: '已生效 · 14.2 MB',
  },
];

const demoUsageCards = [
  {
    title: '云函数使用量',
    value: '1,420 GBs',
    limit: '总限额 20万 GBs',
    percent: 28,
    detail: '同应用并发去重 · 剔除冷启动等待',
  },
  {
    title: '云数据库容量',
    value: '186 MB',
    limit: '总限额 3 GB',
    percent: 18,
    detail: 'KV + 集合文档 + 独立 PG Schema',
  },
  {
    title: '内置云存储',
    value: '1.24 GB',
    limit: '总限额 10 GB',
    percent: 24,
    detail: '支持公开直链与大文件分片上传',
  },
  {
    title: '前端网页托管',
    value: '26.8 MB',
    limit: '总限额 10 GB',
    percent: 12,
    detail: '单活静态目录 · 自动覆盖无冗余',
  },
];

const demoNodes = [
  { name: 'cn-east-k3s-01', driver: 'K3s + Knative', arch: 'linux/amd64', apps: '14 个应用', load: 'CPU 32% · 内存 46%' },
  { name: 'edge-docker-02', driver: 'Docker 轻量节点', arch: 'linux/arm64', apps: '6 个应用', load: 'CPU 18% · 内存 38%' },
  { name: 'pg-tenant-pool', driver: 'PostgreSQL 隔离池', arch: '独立 Schema', apps: '12 个库实例', load: '连接池稳定 · 延迟 1.8ms' },
  { name: 'redis-kv-cluster', driver: 'Redis 键值与缓存', arch: '命名空间隔离', apps: '18 个应用接入', load: '命中率 99.4%' },
];
</script>

<template>
  <div class="showcase-shell">
    <!-- 顶部浏览器与交互切换栏 -->
    <div class="showcase-topbar">
      <div class="showcase-dots" aria-hidden="true">
        <span />
        <span />
        <span />
      </div>
      <div class="showcase-url">console.fndeck.io / workspaces / product-team</div>
      <div class="showcase-tabs" role="tablist" aria-label="控制台场景预览">
        <button
          v-for="tab in tabs"
          :key="tab.key"
          type="button"
          role="tab"
          :aria-selected="activeTab === tab.key"
          class="showcase-tab-btn"
          :class="{ active: activeTab === tab.key }"
          @click="activeTab = tab.key"
        >
          {{ tab.label }}
        </button>
      </div>
    </div>

    <!-- 主体预览区 -->
    <div class="showcase-body">
      <!-- 左侧轻量导航骨架 -->
      <aside class="showcase-sidebar" aria-hidden="true">
        <div class="sidebar-group">
          <div class="sidebar-item" :class="{ active: activeTab === 'apps' }">
            <Layers class="size-4" />
            <span>应用管理</span>
          </div>
          <div class="sidebar-item" :class="{ active: activeTab === 'usage' }">
            <Activity class="size-4" />
            <span>资源概况</span>
          </div>
          <div class="sidebar-item" :class="{ active: activeTab === 'cluster' }">
            <Server class="size-4" />
            <span>节点与数据池</span>
          </div>
          <div class="sidebar-item">
            <Globe class="size-4" />
            <span>域名与网关</span>
          </div>
          <div class="sidebar-item">
            <Database class="size-4" />
            <span>存储与定时</span>
          </div>
        </div>
        <div class="sidebar-footnote">
          <Cpu class="size-4" />
          <span>4 个节点全部在线</span>
        </div>
      </aside>

      <!-- 右侧内容画布 -->
      <div class="showcase-content">
        <!-- 场景 1：应用与发版 -->
        <div v-if="activeTab === 'apps'" class="panel-view">
          <div class="panel-header">
            <div>
              <h3>工作空间应用列表</h3>
              <p>代码热加载、OCI 镜像与前端网页共用统一入口，随时回滚与升级套餐</p>
            </div>
            <span class="panel-pill">
              <Rocket class="size-4" />
              支持压缩包与 MCP 秒级发布
            </span>
          </div>

          <div class="app-list">
            <div v-for="item in demoApps" :key="item.name" class="app-row">
              <div class="app-main">
                <div class="app-name-line">
                  <strong>{{ item.name }}</strong>
                  <span class="badge-blue">{{ item.plan }}</span>
                </div>
                <div class="app-sub">{{ item.mode }} · {{ item.domain }}</div>
              </div>
              <div class="app-meta">
                <span>{{ item.replicas }}</span>
                <small>{{ item.version }}</small>
              </div>
            </div>
          </div>
        </div>

        <!-- 场景 2：资源与用量 -->
        <div v-else-if="activeTab === 'usage'" class="panel-view">
          <div class="panel-header">
            <div>
              <h3>应用实时资源概况</h3>
              <p>按自然月统计累计消耗与套餐剩余额度，支持单应用按需开启超额转按量</p>
            </div>
            <span class="panel-pill">当月预估 ¥0.00（套餐内全额抵扣）</span>
          </div>

          <div class="usage-grid">
            <div v-for="card in demoUsageCards" :key="card.title" class="usage-card">
              <div class="usage-card-head">
                <span>{{ card.title }}</span>
                <small>{{ card.limit }}</small>
              </div>
              <strong class="usage-value">{{ card.value }}</strong>
              <div class="usage-bar-track">
                <div class="usage-bar-fill" :style="{ width: `${card.percent}%` }" />
              </div>
              <p class="usage-detail">{{ card.detail }}</p>
            </div>
          </div>
        </div>

        <!-- 场景 3：节点与数据层 -->
        <div v-else class="panel-view">
          <div class="panel-header">
            <div>
              <h3>异构算力与内置数据池</h3>
              <p>统一纳管云端 K3s 集群与本地 Docker 主机，应用数据按租户严格隔离</p>
            </div>
            <span class="panel-pill">加密反向隧道 · 免公网暴露</span>
          </div>

          <div class="node-grid">
            <div v-for="node in demoNodes" :key="node.name" class="node-card">
              <div class="node-card-top">
                <strong>{{ node.name }}</strong>
                <span class="badge-blue">在线</span>
              </div>
              <div class="node-driver">{{ node.driver }} · {{ node.arch }}</div>
              <div class="node-foot">
                <span>{{ node.apps }}</span>
                <span>{{ node.load }}</span>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.showcase-shell {
  width: 100%;
  background: #ffffff;
  border: 1px solid #dbe4f0;
  border-radius: 16px;
  overflow: hidden;
  box-shadow:
    0 24px 60px rgba(15, 23, 42, 0.08),
    0 4px 16px rgba(29, 78, 216, 0.05);
}

.showcase-topbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 14px 20px;
  background: #f8fafc;
  border-bottom: 1px solid #e2e8f0;
}

.showcase-dots {
  display: flex;
  align-items: center;
  gap: 7px;
}

.showcase-dots span {
  width: 10px;
  height: 10px;
  border-radius: 999px;
  background: #cbd5e1;
}

.showcase-url {
  font-family: var(--mono);
  font-size: 13px;
  color: #64748b;
  padding: 5px 12px;
  background: #ffffff;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
}

.showcase-tabs {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 4px;
  background: #eef2f7;
  border-radius: 10px;
}

.showcase-tab-btn {
  border: none;
  background: transparent;
  color: #475569;
  font-size: 13px;
  font-weight: 500;
  padding: 6px 14px;
  border-radius: 7px;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.showcase-tab-btn:hover {
  color: #0f172a;
}

.showcase-tab-btn.active {
  background: #ffffff;
  color: #1d4ed8;
  font-weight: 600;
  box-shadow: 0 1px 3px rgba(15, 23, 42, 0.08);
}

.showcase-body {
  display: grid;
  grid-template-columns: 210px 1fr;
  min-height: 360px;
  text-align: left;
}

.showcase-sidebar {
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  padding: 20px 14px;
  background: #fafcff;
  border-right: 1px solid #e2e8f0;
}

.sidebar-group {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.sidebar-item {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 12px;
  border-radius: 8px;
  font-size: 14px;
  font-weight: 500;
  color: #475569;
}

.sidebar-item.active {
  background: #eff6ff;
  color: #1d4ed8;
  font-weight: 600;
}

.sidebar-footnote {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 12px;
  border-radius: 8px;
  background: #f1f5f9;
  color: #334155;
  font-size: 13px;
  font-weight: 500;
}

.showcase-content {
  padding: 26px 28px;
  background: #ffffff;
}

.panel-header {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  padding-bottom: 18px;
  border-bottom: 1px solid #edf2f7;
}

.panel-header h3 {
  margin: 0;
  font-size: 18px;
  font-weight: 600;
  color: #0f172a;
}

.panel-header p {
  margin: 6px 0 0;
  font-size: 14px;
  color: #64748b;
}

.panel-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 6px 12px;
  border-radius: 999px;
  background: #eff6ff;
  border: 1px solid #dbeafe;
  color: #1d4ed8;
  font-size: 13px;
  font-weight: 500;
}

.app-list {
  display: flex;
  flex-direction: column;
  gap: 12px;
  margin-top: 20px;
}

.app-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  padding: 16px 18px;
  border: 1px solid #e2e8f0;
  border-radius: 12px;
  background: #fcfdff;
}

.app-name-line {
  display: flex;
  align-items: center;
  gap: 10px;
}

.app-name-line strong {
  font-size: 15px;
  font-weight: 600;
  color: #0f172a;
}

.app-sub {
  margin-top: 5px;
  font-size: 13px;
  color: #64748b;
  font-family: var(--mono);
}

.app-meta {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 4px;
  font-size: 13px;
  color: #334155;
  font-weight: 500;
}

.app-meta small {
  font-size: 13px;
  font-weight: 400;
  color: #64748b;
}

.badge-blue {
  display: inline-flex;
  align-items: center;
  padding: 2px 10px;
  border-radius: 999px;
  background: #eff6ff;
  border: 1px solid #bfdbfe;
  color: #1d4ed8;
  font-size: 13px;
  font-weight: 500;
}

.usage-grid,
.node-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px;
  margin-top: 20px;
}

.usage-card,
.node-card {
  padding: 16px 18px;
  border: 1px solid #e2e8f0;
  border-radius: 12px;
  background: #fcfdff;
}

.usage-card-head,
.node-card-top,
.node-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.usage-card-head span {
  font-size: 14px;
  font-weight: 600;
  color: #0f172a;
}

.usage-card-head small {
  font-size: 13px;
  color: #64748b;
}

.usage-value {
  display: block;
  margin-top: 10px;
  font-size: 22px;
  font-weight: 700;
  font-family: var(--mono);
  color: #0f172a;
}

.usage-bar-track {
  width: 100%;
  height: 7px;
  margin-top: 12px;
  border-radius: 999px;
  background: #e2e8f0;
  overflow: hidden;
}

.usage-bar-fill {
  height: 100%;
  border-radius: 999px;
  background: #2563eb;
}

.usage-detail {
  margin: 10px 0 0;
  font-size: 13px;
  color: #64748b;
}

.node-card-top strong {
  font-size: 15px;
  font-weight: 600;
  font-family: var(--mono);
  color: #0f172a;
}

.node-driver {
  margin-top: 6px;
  font-size: 14px;
  color: #475569;
}

.node-foot {
  margin-top: 14px;
  padding-top: 12px;
  border-top: 1px solid #edf2f7;
  font-size: 13px;
  color: #64748b;
}

@media (max-width: 900px) {
  .showcase-body {
    grid-template-columns: 1fr;
  }

  .showcase-sidebar {
    display: none;
  }

  .showcase-url {
    display: none;
  }
}

@media (max-width: 640px) {
  .showcase-content {
    padding: 18px;
  }

  .usage-grid,
  .node-grid {
    grid-template-columns: 1fr;
  }

  .app-meta {
    align-items: flex-start;
  }
}
</style>
