<script setup lang="ts">
import { computed, defineAsyncComponent, onUnmounted, ref, shallowRef, watch } from 'vue';
import { ExternalLink, RefreshCw, Boxes, ArrowRight } from 'lucide-vue-next';
import type { DashboardData } from '@/types/api';
import { fetchDashboardApi } from '@/api/dashboard';
import { useSession } from '@/composables/useSession';
import { appDetailPath, appLegacyDetailPath } from '@/router';
import PageHeader from '@/components/ui/PageHeader.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import MiniTrendChart from '@/components/ui/MiniTrendChart.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import DashboardSummary from '@/components/DashboardSummary.vue';

const ResourcePanel = defineAsyncComponent(() => import('@/components/monitor/ResourcePanel.vue'));
const DistributionPanel = defineAsyncComponent(() => import('@/components/monitor/DistributionPanel.vue'));
const resourceUid = ref('');
const resourceMinutes = ref(60);
const activeUid = ref('');
const activeMinutes = ref(60);

const { currentWorkspace, isSuperAdmin, refreshHealth } = useSession();
const data = shallowRef<DashboardData | null>(null);
const loading = ref(false);
const failed = ref(false);
const updated = ref('');
const ranges = [{ value: 15, label: '近 15 分钟' }, { value: 60, label: '近 1 小时' }] as const;
const minutes = ref<15 | 60>(60);
const range = computed(() => ranges.find(r => r.value === minutes.value)!.label);
let sequence = 0;

async function loadDashboard() {
  // 切换空间或时间范围时，旧请求即使更晚完成也不能覆盖新数据。
  const id = ++sequence;
  loading.value = true;
  try {
    const result = await fetchDashboardApi(currentWorkspace.value, minutes.value, resourceUid.value, resourceMinutes.value);
    if (id !== sequence) return;
    activeUid.value = resourceUid.value;
    activeMinutes.value = resourceMinutes.value;
    data.value = result;
    updated.value = new Date().toLocaleTimeString('zh-CN', { hour12: false });
    failed.value = false;
    void refreshHealth();
  } catch {
    if (id === sequence) failed.value = true;
  } finally {
    if (id === sequence) loading.value = false;
  }
}
watch(currentWorkspace, () => { resourceUid.value = ''; });
watch([currentWorkspace, minutes, resourceUid, resourceMinutes], ([ws, span], [oldWs, oldSpan]) => {
  // 仅切换资源时保持页面高度与上次成功的筛选条件，避免图表闪烁或数据错位。
  if (ws !== oldWs || span !== oldSpan) data.value = null;
  failed.value = false;
  void loadDashboard();
}, { immediate: true });
const timer = window.setInterval(() => {
  if (!loading.value) void loadDashboard();
}, 15000);
onUnmounted(() => {
  sequence++;
  window.clearInterval(timer);
});
</script>

<template>
  <div class="overview flex flex-col gap-4 min-w-0">
    <PageHeader title="运行概览" :subtitle="`应用与部署：${currentWorkspace || '可见空间'} · 流量：当前网关`">
      <template #actions>
        <div class="period" role="group" aria-label="网关统计时段">
          <button v-for="r in ranges" :key="r.value" type="button" :aria-pressed="minutes === r.value" @click="minutes = r.value">{{ r.label }}</button>
        </div>
        <button type="button" class="deck-btn" :disabled="loading" @click="loadDashboard">
          <RefreshCw class="size-4" :class="{ 'animate-spin': loading }" />刷新
        </button>
        <RouterLink to="/apps" class="deck-btn deck-btn-primary"><Boxes class="size-4" />管理应用</RouterLink>
      </template>
    </PageHeader>
    <p v-if="failed" class="rounded-lg px-4 py-3 bg-(--danger-soft) text-(--danger)" role="alert">
      {{ data ? '刷新失败，以下为上次获取的数据。' : '无法加载运行数据，请点击刷新重试。' }}
      <button v-if="resourceUid" type="button" class="underline cursor-pointer" @click="resourceUid = ''">返回全部服务器</button>
    </p>
    <div v-if="!data && !failed" class="deck-panel p-10 text-center" role="status">正在获取运行数据…</div>
    <template v-if="data">
      <DashboardSummary :data="data" :updated="updated" :range="range" :stale="failed" :show-nodes="isSuperAdmin" />
      <ResourcePanel
        v-if="isSuperAdmin"
        :data="data"
        :uid="activeUid"
        :minutes="activeMinutes"
        @update:uid="resourceUid = $event"
        @update:minutes="resourceMinutes = $event"
      />
      <section class="panels" :class="{ 'panels-single': !isSuperAdmin }">
        <div class="deck-panel p-5 min-w-0">
          <header>
            <h2>网关流量 <small>{{ range }}</small></h2>
            <a v-if="data.otlp_enabled && data.otlp_external_url_tpl" :href="data.otlp_external_url_tpl.replace('{app}', '')" target="_blank" rel="noreferrer">
              外部观测台 <ExternalLink class="size-4" />
            </a>
          </header>
          <MiniTrendChart :series="data.traffic.series || []" />
        </div>
        <div v-if="isSuperAdmin" class="deck-panel p-5 min-w-0">
          <header><h2>节点运行状态</h2><RouterLink to="/nodes">管理节点 <ArrowRight class="size-4" /></RouterLink></header>
          <EmptyState v-if="!data.pools?.length" title="暂无节点池" description="在节点与池页面接入节点后，可查看在线率和资源用量。" />
          <div v-else class="max-h-80 overflow-y-auto">
            <article v-for="p in data.pools" :key="p.id" class="pool">
              <div class="flex items-center gap-2">
                <strong class="truncate" :title="p.slug">{{ p.name }}</strong><StatusBadge :value="p.driver_type" />
                <span class="ml-auto shrink-0" :class="{ 'text-(--danger)': p.online_nodes < p.total_nodes }">{{ p.total_nodes ? `${p.online_nodes} / ${p.total_nodes} 在线` : '未接入节点' }}</span>
              </div>
              <template v-if="p.total_nodes">
                <div class="track"><div :style="{ width: `${100*p.online_nodes/p.total_nodes}%`, background: p.online_nodes === p.total_nodes ? 'var(--ok)' : 'var(--warn)' }" /></div>
                <div class="flex justify-between gap-1 flex-wrap text-(--text-secondary)">
                  <span>在线率 {{ +(100*p.online_nodes/p.total_nodes).toFixed(1) }}%</span>
                </div>
              </template>
            </article>
          </div>
        </div>
      </section>
      <DistributionPanel :data="data" :range="range" :show-nodes="isSuperAdmin" />
      <section class="panels">
        <div class="deck-panel overflow-hidden">
          <header class="px-5 pt-5"><h2>应用访问排行 <small>当前网关 · {{ range }}</small></h2><RouterLink to="/apps">全部应用 <ArrowRight class="size-4" /></RouterLink></header>
          <EmptyState v-if="!data.traffic.top_apps?.length" title="暂无访问记录" description="应用收到网关请求后，这里会按请求量排序。" />
          <div v-else class="deck-table-wrap">
            <table class="deck-table">
              <thead><tr><th>应用 / 空间</th><th>请求数</th><th>错误数</th><th>平均耗时</th></tr></thead>
              <tbody>
                <tr v-for="item in data.traffic.top_apps" :key="`${item.workspace}/${item.app}`">
                  <td>
                    <RouterLink :to="appLegacyDetailPath(item.workspace, item.app)">{{ item.app }}</RouterLink>
                    <small class="block">{{ item.workspace }}</small>
                  </td>
                  <td>{{ item.requests.toLocaleString('zh-CN') }}<div class="track"><div :style="{ width: `${100*item.requests/Math.max(1,data.traffic.top_apps[0].requests)}%` }" /></div></td>
                  <td :class="{ 'text-(--danger)': item.errors }">{{ item.errors.toLocaleString('zh-CN') }}</td>
                  <td>{{ item.avg_ms }} ms</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
        <div class="deck-panel min-w-0 p-5">
          <header><h2>最近部署记录</h2></header>
          <EmptyState v-if="!data.recent_events?.length" title="暂无部署记录" description="发布代码或镜像后，这里会显示部署结果。" />
          <article v-for="(ev, i) in data.recent_events" :key="i" class="event">
            <div class="flex items-center gap-2">
              <RouterLink
                v-if="ev.app_id || (ev.app && (ev.workspace || currentWorkspace))"
                class="truncate"
                :to="ev.app_id ? appDetailPath(ev.app_id) : appLegacyDetailPath(ev.workspace || currentWorkspace, ev.app || '')"
              >{{ ev.title }}</RouterLink>
              <span v-else class="truncate">{{ ev.title }}</span>
              <StatusBadge :value="ev.status" />
            </div>
            <div class="mt-1 flex justify-between gap-2 text-xs text-(--text-muted)">
              <span class="truncate" :title="ev.detail">{{ ev.detail }}</span>
              <time class="shrink-0" :title="ev.time">{{ ev.time?.slice(5,16).replace('T',' ') }}</time>
            </div>
          </article>
        </div>
      </section>
      <footer class="flex flex-wrap items-center gap-3 text-sm text-(--text-secondary)">
        <strong>平台配置</strong>
        <span>{{ data.hub_mode === 'cluster' ? '集群模式' : data.hub_mode === 'standalone' ? '单机模式' : data.hub_mode }}</span>
        <span>键值存储：{{ data.kv_backend }}</span>
        <span>{{ data.artifact_backend === 'local' ? '本地存储' : `对象存储：${data.artifact_backend}` }}</span>
        <StatusBadge :value="data.otlp_enabled ? 'enabled' : 'inactive'" :label="data.otlp_enabled ? 'OTLP 已启用' : 'OTLP 未启用'" />
      </footer>
    </template>
  </div>
</template>

<style scoped>
.overview { font-variant-numeric: tabular-nums; }
.period { display: flex; padding: 3px; background: var(--bg-subtle); border: 1px solid var(--border-line); border-radius: 9px; }
.period button { padding: 5px 12px; font-size: 13px; color: var(--text-secondary); cursor: pointer; border-radius: 6px; }
.period [aria-pressed=true] { background: var(--bg-surface); color: var(--accent); font-weight: 600; box-shadow: 0 1px 3px #10244820; }
.panels { display: grid; gap: 16px; grid-template-columns: minmax(0, 1fr); }
@media (min-width: 1100px) { .panels { grid-template-columns: minmax(0, 1.8fr) minmax(320px, 1fr); } }
.panels.panels-single { grid-template-columns: minmax(0, 1fr); }
header { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 8px; margin-bottom: 16px; }
h2 { font-size: 16px; font-weight: 650; }
small { color: var(--text-muted); font-size: 12px; font-weight: 400; }
h2 small { margin-left: 6px; }
a:not(.deck-btn) { color: var(--accent); font-weight: 500; }
a:hover:not(.deck-btn) { text-decoration: underline; }
header a { display: inline-flex; align-items: center; gap: 4px; font-size: 13px; }
article { font-size: 13px; }
article + article { border-top: 1px solid var(--border-line); margin-top: 12px; padding-top: 12px; }
.track { overflow: hidden; margin: 10px 0 8px; height: 6px; border-radius: 6px; background: var(--border-line); }
.track div { height: 100%; border-radius: inherit; background: var(--accent); }
td .track { height: 3px; margin: 4px 0 0; }
</style>
