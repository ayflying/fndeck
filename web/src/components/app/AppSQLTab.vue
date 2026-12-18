<script setup lang="ts">
import { onMounted, ref } from 'vue';
import { Database, Play, RefreshCw } from 'lucide-vue-next';
import type { AppItem, SQLQueryRes } from '@/types/api';
import { queryAppSQLApi, updateAppApi } from '@/api/apps';
import { useToast } from '@/composables/useToast';
import EmptyState from '@/components/ui/EmptyState.vue';

const props = defineProps<{
  workspace: string;
  app: AppItem;
}>();

const emit = defineEmits<{
  (e: 'updated'): void;
}>();

const toast = useToast();
const tables = ref<string[]>([]);
const sqlText = ref('SELECT current_schema() AS schema, now() AS server_time;');
const paramsText = ref('[]');
const running = ref(false);
const enabling = ref(false);
const viewMode = ref<'table' | 'json'>('table');
const result = ref<SQLQueryRes | null>(null);
const elapsedMs = ref(0);

async function loadTables() {
  if (!props.app.enable_postgres) return;
  try {
    const res = await queryAppSQLApi(
      props.workspace,
      props.app.slug,
      `SELECT tablename FROM pg_tables WHERE schemaname = current_schema() ORDER BY tablename`,
    );
    tables.value = (res.rows || []).map((r) => String(r.tablename || ''));
  } catch {
    // 忽略首次空表错误
  }
}

async function runSQL() {
  let params: unknown[] = [];
  if (paramsText.value.trim()) {
    try {
      const parsed = JSON.parse(paramsText.value);
      if (!Array.isArray(parsed)) throw new Error('must be array');
      params = parsed;
    } catch {
      toast.error('参数必须是合法 JSON 数组，如 ["alice", 20]');
      return;
    }
  }

  running.value = true;
  const t0 = performance.now();
  try {
    result.value = await queryAppSQLApi(props.workspace, props.app.slug, sqlText.value, params);
    elapsedMs.value = Math.round(performance.now() - t0);
    void loadTables();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : 'SQL 执行失败');
  } finally {
    running.value = false;
  }
}

function selectTable(tbl: string) {
  sqlText.value = `SELECT * FROM "${tbl}" LIMIT 50;`;
  paramsText.value = '[]';
  void runSQL();
}

async function enablePG() {
  enabling.value = true;
  try {
    await updateAppApi(props.workspace, props.app.slug, { enable_postgres: true });
    toast.success('已开通独立 PostgreSQL Schema');
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '开通失败');
  } finally {
    enabling.value = false;
  }
}

onMounted(() => void loadTables());
</script>

<template>
  <div v-if="!app.enable_postgres" class="w-full deck-panel p-8">
    <EmptyState
      title="该应用尚未开通云关系数据库（PostgreSQL）"
      description="开通后自动创建独立隔离 Schema 与低权限角色，可在此直接建表、查数据并供云函数通过 /data/v1/sql 调用"
    >
      <button type="button" class="deck-btn deck-btn-primary" :disabled="enabling" @click="enablePG">
        <Database class="w-3.5 h-3.5" />
        {{ enabling ? '开通中...' : '一键开通独立 PostgreSQL' }}
      </button>
    </EmptyState>
  </div>

  <div v-else class="w-full grid grid-cols-1 lg:grid-cols-12 gap-4">
    <!-- 左侧表清单 -->
    <div class="deck-panel lg:col-span-3 overflow-hidden flex flex-col">
      <div
        class="px-3.5 py-2.5 border-b flex items-center justify-between"
        style="border-color: var(--border-line)"
      >
        <div class="text-xs font-semibold font-mono-num truncate">{{ app.pg_schema_name }}</div>
        <button type="button" class="deck-btn deck-btn-sm !px-2" @click="loadTables">
          <RefreshCw class="w-3 h-3" />
        </button>
      </div>
      <div class="p-2 flex flex-col gap-1">
        <div v-if="tables.length === 0" class="text-xs p-3 text-center" style="color: var(--text-muted)">
          暂无数据表，可在右侧执行 CREATE TABLE 建表
        </div>
        <button
          v-for="tbl in tables"
          :key="tbl"
          type="button"
          class="w-full text-left px-2.5 py-1.5 rounded text-xs font-mono-num hover:opacity-90 cursor-pointer flex items-center gap-2"
          style="background: var(--bg-subtle); color: var(--text-primary)"
          @click="selectTable(tbl)"
        >
          <Database class="w-3 h-3 shrink-0" style="color: var(--accent)" />
          <span class="truncate">{{ tbl }}</span>
        </button>
      </div>
    </div>

    <!-- 右侧 SQL 编辑器与结果表 -->
    <div class="lg:col-span-9 flex flex-col gap-4">
      <div class="deck-panel p-4 flex flex-col gap-3">
        <div class="flex items-center justify-between gap-2">
          <span class="text-xs font-semibold">参数化 SQL 查询台（租户角色强隔离 · 5 秒超时保护）</span>
          <button type="button" class="deck-btn deck-btn-primary deck-btn-sm" :disabled="running" @click="runSQL">
            <Play class="w-3.5 h-3.5" />
            {{ running ? '执行中...' : '执行 SQL' }}
          </button>
        </div>
        <textarea v-model="sqlText" class="deck-textarea min-h-[120px]" placeholder="输入单条 PostgreSQL SQL..." />
        <div class="flex items-center gap-2">
          <span class="text-xs shrink-0" style="color: var(--text-muted)">位置参数 ($1, $2...)</span>
          <input v-model="paramsText" class="deck-input font-mono-num !py-1.5" placeholder='[]' />
        </div>
      </div>

      <div v-if="result" class="deck-panel overflow-hidden">
        <div
          class="px-4 py-2.5 border-b flex items-center justify-between text-xs"
          style="border-color: var(--border-line)"
        >
          <div class="flex items-center gap-3 font-mono-num" style="color: var(--text-secondary)">
            <span>影响/返回行：{{ result.rows_affected }}</span>
            <span>耗时：{{ elapsedMs }} ms</span>
            <span v-if="result.truncated" style="color: var(--warn)">（已截断至最大上限行）</span>
          </div>
          <div class="inline-flex rounded border overflow-hidden" style="border-color: var(--border-strong)">
            <button
              type="button"
              class="px-2.5 py-1 cursor-pointer"
              :style="viewMode === 'table' ? { background: 'var(--accent)', color: '#fff' } : {}"
              @click="viewMode = 'table'"
            >
              表格
            </button>
            <button
              type="button"
              class="px-2.5 py-1 cursor-pointer"
              :style="viewMode === 'json' ? { background: 'var(--accent)', color: '#fff' } : {}"
              @click="viewMode = 'json'"
            >
              JSON
            </button>
          </div>
        </div>

        <pre
          v-if="viewMode === 'json' || result.columns.length === 0"
          class="p-4 m-0 text-xs font-mono-num overflow-x-auto max-h-[420px]"
          style="background: var(--bg-subtle)"
        >{{ JSON.stringify(result, null, 2) }}</pre>

        <div v-else class="deck-table-wrap max-h-[420px]">
          <table class="deck-table">
            <thead>
              <tr>
                <th v-for="col in result.columns" :key="col" class="font-mono-num">{{ col }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="(row, rIdx) in result.rows" :key="rIdx">
                <td v-for="col in result.columns" :key="col" class="font-mono-num text-xs">
                  {{ typeof row[col] === 'object' && row[col] !== null ? JSON.stringify(row[col]) : row[col] ?? 'NULL' }}
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </div>
  </div>
</template>
