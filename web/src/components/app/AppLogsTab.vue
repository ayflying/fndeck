<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue';
import { ExternalLink, RefreshCw } from 'lucide-vue-next';
import { getAppLogsApi } from '@/api/apps';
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

watch(logType, () => void loadLogs());
onMounted(() => void loadLogs());
</script>

<template>
  <div class="w-full deck-panel overflow-hidden flex flex-col">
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
