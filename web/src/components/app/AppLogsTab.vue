<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue';
import { ExternalLink, RefreshCw } from 'lucide-vue-next';
import { getAppAccessLogsApi, getAppAccessStatsApi, getAppLogsApi } from '@/api/apps';
import type { AppAccessStats } from '@/types/api';
import { useToast } from '@/composables/useToast';

const props = defineProps<{
  workspace: string;
  appSlug: string;
  otlpExternalUrlTpl?: string;
}>();

const toast = useToast();
const logType = ref<'runtime' | 'build'>('runtime');
const lines = ref<string[]>([]);
const loading = ref(false);
const keyword = ref('');
const stats = ref<AppAccessStats | null>(null);
const statsLoading = ref(false);
const accessLogs = ref<Array<Record<string, unknown>>>([]);
const accessLogsLoading = ref(false);

const filteredLines = computed(() => {
  const kw = keyword.value.trim().toLowerCase();
  if (!kw) return lines.value;
  return lines.value.filter((l) => l.toLowerCase().includes(kw));
});

const externalObserveUrl = computed(() => {
  if (!props.otlpExternalUrlTpl) return '';
  return props.otlpExternalUrlTpl
    .replace('{app}', encodeURIComponent(props.appSlug))
    .replace('{workspace}', encodeURIComponent(props.workspace));
});

async function loadLogs() {
  loading.value = true;
  try {
    const res = await getAppLogsApi(props.workspace, props.appSlug, logType.value, 200);
    lines.value = res.lines || [];
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '拉取日志失败');
  } finally {
    loading.value = false;
  }
}

async function loadStats() {
  statsLoading.value = true;
  try {
    stats.value = (await getAppAccessStatsApi(props.workspace, props.appSlug, 60)).stats;
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '拉取访问统计失败');
  } finally {
    statsLoading.value = false;
  }
}

async function loadAccessLogs() {
  accessLogsLoading.value = true;
  try {
    accessLogs.value = (await getAppAccessLogsApi(props.workspace, props.appSlug, keyword.value)).items || [];
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '查询历史访问日志失败');
  } finally {
    accessLogsLoading.value = false;
  }
}

watch(logType, () => void loadLogs());
onMounted(() => { void loadLogs(); void loadStats(); void loadAccessLogs(); });
</script>

<template>
  <div class="w-full deck-panel overflow-hidden flex flex-col">
    <section class="p-4 border-b" style="border-color: var(--border-line)">
      <div class="flex items-center justify-between mb-3">
        <div>
          <h3 class="font-semibold">访问与性能</h3>
          <p class="text-xs" style="color: var(--text-secondary)">当前应用近 60 分钟的网关访问统计</p>
        </div>
        <button type="button" class="deck-btn deck-btn-sm" :disabled="statsLoading" @click="loadStats">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': statsLoading }" />刷新统计
        </button>
      </div>
      <div v-if="stats" class="grid grid-cols-2 md:grid-cols-5 gap-2 text-sm">
        <div class="rounded-md p-3" style="background: var(--bg-surface)"><span class="block text-xs">请求数</span><strong>{{ stats.requests }}</strong></div>
        <div class="rounded-md p-3" style="background: var(--bg-surface)"><span class="block text-xs">错误数</span><strong>{{ stats.errors }}</strong></div>
        <div class="rounded-md p-3" style="background: var(--bg-surface)"><span class="block text-xs">错误率</span><strong>{{ stats.error_rate }}%</strong></div>
        <div class="rounded-md p-3" style="background: var(--bg-surface)"><span class="block text-xs">平均耗时</span><strong>{{ stats.avg_ms }} ms</strong></div>
        <div class="rounded-md p-3" style="background: var(--bg-surface)"><span class="block text-xs">P95 耗时</span><strong>{{ stats.p95_ms }} ms</strong></div>
      </div>
      <div v-if="stats" class="mt-3 flex flex-wrap gap-2 text-xs">
        <span v-for="(count, code) in stats.status_codes" :key="code" class="px-2 py-1 rounded" style="background: var(--bg-surface)">{{ code }}：{{ count }}</span>
      </div>
      <div v-if="stats && !stats.requests" class="text-xs" style="color: var(--text-secondary)">当前窗口暂无访问记录</div>
    </section>
    <section class="p-4 border-b" style="border-color: var(--border-line)">
      <div class="flex items-center justify-between gap-3 mb-3">
        <div>
          <h3 class="font-semibold">历史访问明细</h3>
          <p class="text-xs" style="color: var(--text-secondary)">仅查询当前应用，服务端会强制校验工作空间权限</p>
        </div>
        <button type="button" class="deck-btn deck-btn-sm" :disabled="accessLogsLoading" @click="loadAccessLogs">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': accessLogsLoading }" />查询
        </button>
      </div>
      <div v-if="accessLogs.length" class="overflow-auto max-h-72">
        <table class="deck-table text-xs">
          <thead><tr><th>时间</th><th>请求</th><th>状态</th><th>耗时</th></tr></thead>
          <tbody>
            <tr v-for="(item, idx) in accessLogs" :key="idx">
              <td>{{ String(item._timestamp || item.timestamp || '-') }}</td>
              <td class="font-mono">{{ String(item.body || '-') }}</td>
              <td>{{ String(item.http_response_status_code || item.status || '-') }}</td>
              <td>{{ String(item.fndeck_latency_ms || item.duration_ms || '-') }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-else-if="!accessLogsLoading" class="text-xs" style="color: var(--text-secondary)">暂无历史访问明细，或尚未配置日志观测查询。</div>
    </section>
    <div
      class="px-4 py-3 border-b flex flex-wrap items-center justify-between gap-3"
      style="border-color: var(--border-line)"
    >
      <div class="flex items-center gap-2">
        <div class="inline-flex rounded-md border overflow-hidden text-xs" style="border-color: var(--border-strong)">
          <button
            type="button"
            class="px-3 py-1.5 cursor-pointer"
            :style="
              logType === 'runtime'
                ? { background: 'var(--accent)', color: '#fff' }
                : { background: 'var(--bg-surface)', color: 'var(--text-secondary)' }
            "
            @click="logType = 'runtime'"
          >
            运行日志
          </button>
          <button
            type="button"
            class="px-3 py-1.5 cursor-pointer"
            :style="
              logType === 'build'
                ? { background: 'var(--accent)', color: '#fff' }
                : { background: 'var(--bg-surface)', color: 'var(--text-secondary)' }
            "
            @click="logType = 'build'"
          >
            构建装包日志
          </button>
        </div>
        <input v-model="keyword" class="deck-input !w-56 !py-1.5" placeholder="关键词过滤日志..." />
      </div>

      <div class="flex items-center gap-2">
        <a
          v-if="externalObserveUrl"
          :href="externalObserveUrl"
          target="_blank"
          rel="noreferrer"
          class="deck-btn deck-btn-sm"
        >
          <ExternalLink class="w-3.5 h-3.5" />
          在 OTLP 观测台查看历史日志与指标
        </a>
        <button type="button" class="deck-btn deck-btn-sm" :disabled="loading" @click="loadLogs">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新日志
        </button>
      </div>
    </div>

    <div
      class="p-4 font-mono-num text-xs leading-relaxed overflow-auto min-h-[380px] max-h-[65vh]"
      style="background: #0b1221; color: #e2e8f0"
    >
      <div v-if="filteredLines.length === 0" class="text-slate-400">
        {{ loading ? '正在拉取日志...' : '暂无匹配日志（所有敏感环境变量已自动脱敏）' }}
      </div>
      <div v-for="(line, idx) in filteredLines" :key="idx" class="whitespace-pre-wrap break-all py-0.5">
        <span class="text-slate-500 select-none mr-3">{{ String(idx + 1).padStart(3, ' ') }}</span>{{ line }}
      </div>
    </div>
  </div>
</template>
