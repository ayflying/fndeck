<script setup lang="ts">
import { onMounted, ref } from 'vue';
import { useDashboard } from './composables/useDashboard';

const {
  user,
  workspaces,
  currentWorkspace,
  pools,
  nodes,
  apps,
  selectedApp,
  logType,
  logLines,
  loading,
  errorMsg,
  autoRefresh,
  initSession,
  login,
  logout,
  refreshAll,
  selectWorkspace,
  inspectApp,
  switchLogType,
} = useDashboard();

const account = ref('');
const password = ref('');

onMounted(() => {
  void initSession();
});

function handleLoginSubmit() {
  if (!account.value.trim() || !password.value) return;
  void login(account.value.trim(), password.value);
}
</script>

<template>
  <div class="shell">
    <header class="topbar">
      <div class="brand">
        <span class="dot" />
        <strong>fndeck</strong>
        <span class="badge">只读状态台</span>
      </div>

      <div v-if="user" class="controls">
        <select
          class="select"
          :value="currentWorkspace"
          @change="selectWorkspace(($event.target as HTMLSelectElement).value)"
        >
          <option v-for="ws in workspaces" :key="ws.id" :value="ws.slug">
            空间：{{ ws.name }} ({{ ws.slug }})
          </option>
        </select>

        <label class="toggle">
          <input v-model="autoRefresh" type="checkbox" />
          <span>8秒自动刷新</span>
        </label>

        <button class="btn" :disabled="loading" @click="refreshAll">刷新</button>
        <span class="user-tag">{{ user.display_name }} · {{ user.system_role }}</span>
        <button class="btn ghost" @click="logout">退出</button>
      </div>
    </header>

    <main v-if="!user" class="login-wrap">
      <form class="card login-card" @submit.prevent="handleLoginSubmit">
        <h1>登录 fndeck 状态台</h1>
        <p class="muted">一期提供只读观测视图（在线节点池、应用副本与脱敏日志流）</p>
        <label class="field">
          <span>用户名或邮箱</span>
          <input v-model="account" required autocomplete="username" placeholder="alice" />
        </label>
        <label class="field">
          <span>密码</span>
          <input v-model="password" type="password" required autocomplete="current-password" />
        </label>
        <p v-if="errorMsg" class="error">{{ errorMsg }}</p>
        <button class="btn primary" type="submit" :disabled="loading">
          {{ loading ? '登录中...' : '登录' }}
        </button>
      </form>
    </main>

    <main v-else class="content">
      <p v-if="errorMsg" class="error banner">{{ errorMsg }}</p>

      <section class="panel">
        <div class="panel-head">
          <h2>节点池与在线节点</h2>
          <span class="muted">池数 {{ pools.length }} · 节点 {{ nodes.length }}</span>
        </div>
        <div class="grid">
          <article v-for="pool in pools" :key="pool.id" class="card">
            <div class="row-between">
              <strong>{{ pool.name }}</strong>
              <span class="chip">{{ pool.driver_type }}</span>
            </div>
            <p class="muted mono">{{ pool.slug }} · {{ pool.visibility }}</p>
            <p class="stat">
              在线节点：<b>{{ pool.online_nodes }}</b> / {{ pool.total_nodes }}
            </p>
          </article>
        </div>

        <table v-if="nodes.length > 0" class="table">
          <thead>
            <tr>
              <th>节点名</th>
              <th>节点池</th>
              <th>驱动</th>
              <th>架构</th>
              <th>状态</th>
              <th>最近心跳</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="n in nodes" :key="n.id">
              <td>{{ n.name }} <span class="muted mono">({{ n.node_uid }})</span></td>
              <td class="mono">{{ n.pool_slug }}</td>
              <td class="mono">{{ n.driver_type }}</td>
              <td class="mono">{{ n.arch || '-' }}</td>
              <td>
                <span :class="['status', n.status]">{{ n.status }}</span>
              </td>
              <td class="mono muted">{{ n.last_heartbeat_at || '-' }}</td>
            </tr>
          </tbody>
        </table>
      </section>

      <section class="panel">
        <div class="panel-head">
          <h2>迷你应用列表</h2>
          <span class="muted">共 {{ apps.length }} 个应用</span>
        </div>

        <table class="table">
          <thead>
            <tr>
              <th>应用</th>
              <th>访问地址</th>
              <th>轨道 / 运行时</th>
              <th>节点池</th>
              <th>状态 / 副本</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-if="apps.length === 0">
              <td colspan="6" class="muted center">当前工作空间暂无应用，可通过 AI MCP 或 fndeckctl 创建发布</td>
            </tr>
            <tr v-for="app in apps" :key="app.id">
              <td>
                <strong>{{ app.slug }}</strong>
                <span v-if="app.enable_postgres" class="chip pg">PG</span>
              </td>
              <td class="mono">
                <a :href="app.url" target="_blank" rel="noreferrer">{{ app.url }}</a>
              </td>
              <td class="mono">{{ app.mode }}{{ app.runtime ? ` / ${app.runtime}` : '' }}</td>
              <td class="mono">{{ app.pool_slug }} ({{ app.driver_type }})</td>
              <td>
                <span :class="['status', app.status]">{{ app.status }}</span>
                <span class="muted"> · {{ app.replicas }} 副本</span>
              </td>
              <td>
                <button class="btn small" @click="inspectApp(app.slug)">日志与详情</button>
              </td>
            </tr>
          </tbody>
        </table>
      </section>

      <section v-if="selectedApp" class="panel">
        <div class="panel-head">
          <h2>应用观测：{{ selectedApp.app.slug }}</h2>
          <div class="controls">
            <button
              :class="['btn small', logType === 'runtime' ? 'primary' : '']"
              @click="switchLogType('runtime')"
            >
              运行日志
            </button>
            <button
              :class="['btn small', logType === 'build' ? 'primary' : '']"
              @click="switchLogType('build')"
            >
              发版装包日志
            </button>
          </div>
        </div>

        <div class="meta-bar">
          <span>环境变量键（仅键名脱敏展示）：<b>{{ selectedApp.env_keys.join(', ') || '无' }}</b></span>
          <span>最近版本数：<b>{{ selectedApp.releases.length }}</b></span>
          <span v-if="selectedApp.app.pg_schema_name">
            独立 Schema：<b class="mono">{{ selectedApp.app.pg_schema_name }}</b>
          </span>
        </div>

        <pre class="log-box">{{ logLines.length > 0 ? logLines.join('\n') : '暂无日志输出' }}</pre>
      </section>
    </main>
  </div>
</template>
