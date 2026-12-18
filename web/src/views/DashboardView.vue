<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue';
import { RefreshCw, Plus, ExternalLink } from 'lucide-vue-next';
import type { DashboardData } from '@/types/api';
import { fetchDashboardApi } from '@/api/dashboard';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';
import PageHeader from '@/components/ui/PageHeader.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import MiniTrendChart from '@/components/ui/MiniTrendChart.vue';
import EmptyState from '@/components/ui/EmptyState.vue';

const { currentWorkspace, refreshHealth } = useSession();
const toast = useToast();

const data = ref<DashboardData | null>(null);
const loading = ref(false);
const minutes = ref<15 | 60>(60);
let timer: number | null = null;

async function loadDashboard() {
  loading.value = true;
  try {
    data.value = await fetchDashboardApi(currentWorkspace.value, minutes.value);
    void refreshHealth();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载仪表盘数据失败');
  } finally {
    loading.value = false;
  }
}

watch([currentWorkspace, minutes], () => {
  void loadDashboard();
});

onMounted(() => {
  void loadDashboard();
  timer = window.setInterval(() => {
    void loadDashboard();
  }, 15000);
});

onUnmounted(() => {
  if (timer) window.clearInterval(timer);
});
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <PageHeader
      title="运行仪表盘"
      :subtitle="`空间 ${currentWorkspace || '全部'} · 实时流量、异构节点水位与发版态势`"
    >
      <template #actions>
        <div
          class="inline-flex rounded-md border overflow-hidden text-xs"
          style="border-color: var(--border-strong)"
        >
          <button
            type="button"
            class="px-3 py-1.5 cursor-pointer"
            :style="
              minutes === 15
                ? { background: 'var(--accent)', color: '#fff' }
                : { background: 'var(--bg-surface)', color: 'var(--text-secondary)' }
            "
            @click="minutes = 15"
          >
            近 15 分钟
          </button>
          <button
            type="button"
            class="px-3 py-1.5 cursor-pointer"
            :style="
              minutes === 60
                ? { background: 'var(--accent)', color: '#fff' }
                : { background: 'var(--bg-surface)', color: 'var(--text-secondary)' }
            "
            @click="minutes = 60"
          >
            近 1 小时
          </button>
        </div>
        <button type="button" class="deck-btn" :disabled="loading" @click="loadDashboard">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
        <RouterLink to="/apps" class="deck-btn deck-btn-primary">
          <Plus class="w-3.5 h-3.5" />
          管理应用
        </RouterLink>
      </template>
    </PageHeader>

    <!-- 第一行：4 格实时态势指标带（全宽均分） -->
    <section class="w-full grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-3.5">
      <div class="deck-panel p-4">
        <div class="text-xs" style="color: var(--text-muted)">在线节点</div>
        <div class="mt-1.5 flex items-baseline gap-2">
          <span class="text-2xl font-semibold font-mono-num">{{ data?.online_nodes ?? 0 }}</span>
          <span class="text-xs font-mono-num" style="color: var(--text-muted)">
            / {{ data?.total_nodes ?? 0 }}
          </span>
        </div>
        <div class="mt-2 text-xs font-mono-num" style="color: var(--text-secondary)">
          K3s 在线 {{ data?.k3s_online_nodes ?? 0 }} · Docker 在线 {{ data?.docker_online_nodes ?? 0 }}
        </div>
      </div>

      <div class="deck-panel p-4">
        <div class="text-xs" style="color: var(--text-muted)">活跃应用与副本</div>
        <div class="mt-1.5 flex items-baseline gap-2">
          <span class="text-2xl font-semibold font-mono-num">{{ data?.running_apps ?? 0 }}</span>
          <span class="text-xs font-mono-num" style="color: var(--text-muted)">
            / {{ data?.total_apps ?? 0 }} 个应用
          </span>
        </div>
        <div class="mt-2 text-xs font-mono-num" style="color: var(--text-secondary)">
          当前运行副本总数：{{ data?.total_replicas ?? 0 }}
        </div>
      </div>

      <div class="deck-panel p-4">
        <div class="text-xs" style="color: var(--text-muted)">近期网关请求（{{ minutes }}m）</div>
        <div class="mt-1.5 flex items-baseline gap-2">
          <span class="text-2xl font-semibold font-mono-num">
            {{ data?.traffic.total_requests ?? 0 }}
          </span>
          <span class="text-xs font-mono-num" style="color: var(--text-muted)">
            P95 {{ data?.traffic.p95_ms ?? 0 }} ms
          </span>
        </div>
        <div class="mt-2 text-xs font-mono-num" style="color: var(--text-secondary)">
          错误 {{ data?.traffic.total_errors ?? 0 }}（错误率 {{ data?.traffic.error_rate ?? 0 }}%）
        </div>
      </div>

      <div class="deck-panel p-4">
        <div class="text-xs" style="color: var(--text-muted)">底座与观测后端</div>
        <div class="mt-2 flex flex-wrap gap-1.5">
          <StatusBadge :value="data?.hub_mode || 'standalone'" :label="`模式: ${data?.hub_mode || '-'}`" />
          <StatusBadge :value="data?.kv_backend || 'postgres'" :label="`KV: ${data?.kv_backend || '-'}`" />
          <StatusBadge
            :value="data?.artifact_backend || 'local'"
            :label="`存储: ${data?.artifact_backend || '-'}`"
          />
          <StatusBadge
            :value="data?.otlp_enabled ? 'enabled' : 'disabled'"
            :label="`OTLP: ${data?.otlp_enabled ? '已启用' : '未启用'}`"
          />
        </div>
      </div>
    </section>

    <!-- 第二行：请求趋势图 + 异构节点池资源水位 -->
    <section class="w-full grid grid-cols-1 xl:grid-cols-12 gap-4">
      <div class="deck-panel p-4 xl:col-span-8">
        <div class="flex items-center justify-between gap-2 mb-3">
          <div>
            <h2 class="text-sm font-semibold">请求量与 P95 响应耗时趋势</h2>
            <p class="text-xs" style="color: var(--text-muted)">
              由网关滑动窗口实时采集；配置 OTLP 后同步导出至外部观测平台
            </p>
          </div>
          <a
            v-if="data?.otlp_enabled && data?.otlp_external_url_tpl"
            :href="data.otlp_external_url_tpl.replace('{app}', '')"
            target="_blank"
            rel="noreferrer"
            class="deck-btn deck-btn-sm"
          >
            <ExternalLink class="w-3.5 h-3.5" />
            打开外部观测台
          </a>
        </div>
        <MiniTrendChart :series="data?.traffic.series || []" />
      </div>

      <div class="deck-panel p-4 xl:col-span-4 flex flex-col">
        <div class="flex items-center justify-between mb-3">
          <h2 class="text-sm font-semibold">异构节点池水位</h2>
          <RouterLink to="/nodes" class="text-xs" style="color: var(--accent)">管理节点</RouterLink>
        </div>

        <div v-if="!data?.pools?.length" class="flex-1 flex items-center justify-center">
          <EmptyState title="暂无可用节点池" description="请在节点与池页面配置并接入节点" />
        </div>
        <div v-else class="flex flex-col gap-3">
          <div
            v-for="p in data.pools"
            :key="p.id"
            class="p-3 rounded-md border"
            style="border-color: var(--border-line); background: var(--bg-subtle)"
          >
            <div class="flex items-center justify-between gap-2">
              <div class="font-medium text-xs">{{ p.name }} <span class="font-mono-num opacity-60">({{ p.slug }})</span></div>
              <StatusBadge :value="p.driver_type" />
            </div>
            <div class="mt-2 flex items-center justify-between text-xs font-mono-num" style="color: var(--text-secondary)">
              <span>在线 {{ p.online_nodes }} / {{ p.total_nodes }}</span>
              <span>CPU {{ p.avg_cpu_pct }}% · MEM {{ p.avg_mem_pct }}%</span>
            </div>
            <div class="mt-1.5 h-1.5 w-full rounded-full overflow-hidden" style="background: var(--border-line)">
              <div
                class="h-full rounded-full"
                :style="{ width: `${Math.min(100, Math.max(4, p.avg_cpu_pct))}%`, background: 'var(--accent)' }"
              />
            </div>
          </div>
        </div>
      </div>
    </section>

    <!-- 第三行：活跃应用 TOP 与近期发版事件 -->
    <section class="w-full grid grid-cols-1 xl:grid-cols-12 gap-4">
      <div class="deck-panel xl:col-span-7 overflow-hidden">
        <div
          class="px-4 py-3 border-b flex items-center justify-between"
          style="border-color: var(--border-line)"
        >
          <h2 class="text-sm font-semibold">近期流量应用排行</h2>
          <RouterLink to="/apps" class="text-xs" style="color: var(--accent)">全部应用</RouterLink>
        </div>
        <div v-if="!data?.traffic.top_apps?.length">
          <EmptyState title="该时间窗内暂无网关流量" description="请求任意已部署应用的泛域名后此处将实时更新" />
        </div>
        <div v-else class="deck-table-wrap">
          <table class="deck-table">
            <thead>
              <tr>
                <th>应用</th>
                <th>空间</th>
                <th>请求数</th>
                <th>错误数</th>
                <th>平均延迟</th>
                <th>操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="item in data.traffic.top_apps" :key="`${item.workspace}/${item.app}`">
                <td class="font-mono-num font-medium">{{ item.app }}</td>
                <td class="font-mono-num" style="color: var(--text-muted)">{{ item.workspace }}</td>
                <td class="font-mono-num">{{ item.requests }}</td>
                <td class="font-mono-num" :style="item.errors > 0 ? { color: 'var(--danger)' } : {}">
                  {{ item.errors }}
                </td>
                <td class="font-mono-num">{{ item.avg_ms }} ms</td>
                <td>
                  <RouterLink :to="`/apps/${item.app}`" class="text-xs font-medium" style="color: var(--accent)">
                    进入工作区
                  </RouterLink>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <div class="deck-panel xl:col-span-5 overflow-hidden">
        <div class="px-4 py-3 border-b" style="border-color: var(--border-line)">
          <h2 class="text-sm font-semibold">近期发版动态</h2>
        </div>
        <div v-if="!data?.recent_events?.length">
          <EmptyState title="暂无发版记录" description="创建应用并发布代码或镜像后将显示在此处" />
        </div>
        <div v-else class="divide-y" style="border-color: var(--border-line)">
          <div
            v-for="(ev, idx) in data.recent_events"
            :key="idx"
            class="px-4 py-2.5 flex items-center justify-between gap-3"
          >
            <div class="min-w-0">
              <div class="flex items-center gap-2">
                <RouterLink
                  v-if="ev.app"
                  :to="`/apps/${ev.app}`"
                  class="text-xs font-medium hover:underline truncate"
                >
                  {{ ev.title }}
                </RouterLink>
                <span v-else class="text-xs font-medium truncate">{{ ev.title }}</span>
                <StatusBadge :value="ev.status" />
              </div>
              <div class="text-[11px] truncate mt-0.5" style="color: var(--text-muted)">
                {{ ev.detail }}
              </div>
            </div>
            <span class="text-[11px] font-mono-num shrink-0" style="color: var(--text-muted)">
              {{ ev.time ? ev.time.slice(11, 19) : '-' }}
            </span>
          </div>
        </div>
      </div>
    </section>
  </div>
</template>
