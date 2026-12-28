<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import { Database, Play, RefreshCw } from 'lucide-vue-next';
import type { AppItem, SQLQueryRes } from '@/types/api';
import { queryAppSQLApi, updateAppApi } from '@/api/apps';
import { useToast } from '@/composables/useToast';
import EmptyState from '@/components/ui/EmptyState.vue';

const SQL_PREVIEW_MAX_LIMIT = 50;
const CELL_PREVIEW_MAX_CHARS = 240;
const JSON_PREVIEW_MAX_CHARS = 120_000;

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

/**
 * 扫描最外层 SQL（跳过字符串、注释与子查询括号），
 * 若用户显式书写 LIMIT > 50 / LIMIT ALL 或 FETCH FIRST > 50，在提交前同步改写为 50。
 * 后端同样会强制改写并硬截断至 50 行，实现前后端双重防卡死保护。
 */
function clampTopLevelSQLLimit(raw: string): { sql: string; clamped: boolean } {
  type Tok = { kind: 'word' | 'num' | 'other'; upper: string; start: number; end: number; depth: number };
  const tokens: Tok[] = [];
  const n = raw.length;
  let i = 0;
  let depth = 0;

  while (i < n) {
    const ch = raw[i]!;
    if (/\s/.test(ch)) {
      i++;
      continue;
    }
    if (ch === '-' && raw[i + 1] === '-') {
      i += 2;
      while (i < n && raw[i] !== '\n') i++;
      continue;
    }
    if (ch === '/' && raw[i + 1] === '*') {
      i += 2;
      let nested = 1;
      while (i < n && nested > 0) {
        if (raw[i] === '/' && raw[i + 1] === '*') {
          nested++;
          i += 2;
        } else if (raw[i] === '*' && raw[i + 1] === '/') {
          nested--;
          i += 2;
        } else {
          i++;
        }
      }
      continue;
    }
    if (ch === "'" || ch === '"') {
      const q = ch;
      i++;
      while (i < n) {
        if (raw[i] === q) {
          i++;
          if (raw[i] === q) {
            i++;
            continue;
          }
          break;
        }
        i++;
      }
      continue;
    }
    if (ch === '(') {
      depth++;
      i++;
      continue;
    }
    if (ch === ')') {
      if (depth > 0) depth--;
      i++;
      continue;
    }
    if (/[0-9]/.test(ch)) {
      const start = i;
      while (i < n && /[0-9]/.test(raw[i]!)) i++;
      tokens.push({ kind: 'num', upper: raw.slice(start, i), start, end: i, depth });
      continue;
    }
    if (/[a-zA-Z_]/.test(ch)) {
      const start = i;
      while (i < n && /[a-zA-Z0-9_]/.test(raw[i]!)) i++;
      tokens.push({ kind: 'word', upper: raw.slice(start, i).toUpperCase(), start, end: i, depth });
      continue;
    }
    tokens.push({ kind: 'other', upper: ch, start: i, end: i + 1, depth });
    i++;
  }

  for (let idx = tokens.length - 1; idx >= 0; idx--) {
    const t = tokens[idx]!;
    if (t.depth !== 0) continue;
    if (t.kind === 'word' && t.upper === 'LIMIT' && idx + 1 < tokens.length) {
      const next = tokens[idx + 1]!;
      if (next.depth === 0) {
        if (next.kind === 'word' && next.upper === 'ALL') {
          return {
            sql: `${raw.slice(0, next.start)}${SQL_PREVIEW_MAX_LIMIT}${raw.slice(next.end)}`,
            clamped: true,
          };
        }
        if (next.kind === 'num') {
          const v = Number(next.upper);
          if (!Number.isFinite(v) || v > SQL_PREVIEW_MAX_LIMIT) {
            return {
              sql: `${raw.slice(0, next.start)}${SQL_PREVIEW_MAX_LIMIT}${raw.slice(next.end)}`,
              clamped: true,
            };
          }
        }
      }
      break;
    }
    if (t.kind === 'word' && t.upper === 'FETCH' && idx + 2 < tokens.length) {
      const kw = tokens[idx + 1]!;
      const cnt = tokens[idx + 2]!;
      if (
        kw.depth === 0 &&
        cnt.depth === 0 &&
        kw.kind === 'word' &&
        (kw.upper === 'FIRST' || kw.upper === 'NEXT') &&
        cnt.kind === 'num'
      ) {
        const v = Number(cnt.upper);
        if (!Number.isFinite(v) || v > SQL_PREVIEW_MAX_LIMIT) {
          return {
            sql: `${raw.slice(0, cnt.start)}${SQL_PREVIEW_MAX_LIMIT}${raw.slice(cnt.end)}`,
            clamped: true,
          };
        }
      }
      break;
    }
  }
  return { sql: raw, clamped: false };
}

function formatCellRaw(val: unknown): string {
  if (val === null || val === undefined) return 'NULL';
  if (typeof val === 'object') {
    try {
      return JSON.stringify(val);
    } catch {
      return String(val);
    }
  }
  return String(val);
}

function formatCellPreview(val: unknown): string {
  const s = formatCellRaw(val);
  if (s.length <= CELL_PREVIEW_MAX_CHARS) return s;
  return `${s.slice(0, CELL_PREVIEW_MAX_CHARS)}…（共 ${s.length} 字符）`;
}

const formattedResultJson = computed(() => {
  if (!result.value) return '';
  const text = JSON.stringify(result.value, null, 2);
  if (text.length <= JSON_PREVIEW_MAX_CHARS) return text;
  return `${text.slice(0, JSON_PREVIEW_MAX_CHARS)}\n...（结果 JSON 共 ${Math.round(text.length / 1024)} KB，已截断防页面卡顿）`;
});

async function loadTables() {
  if (!props.app.enable_postgres) return;
  try {
    const res = await queryAppSQLApi(
      props.workspace,
      props.app.slug,
      `SELECT tablename FROM pg_tables WHERE schemaname = current_schema() ORDER BY tablename LIMIT 50`,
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

  const clampedRes = clampTopLevelSQLLimit(sqlText.value);
  if (clampedRes.clamped) {
    sqlText.value = clampedRes.sql;
    toast.info(`网页查询预览最多只允许 LIMIT ${SQL_PREVIEW_MAX_LIMIT}，已自动强制改为 ${SQL_PREVIEW_MAX_LIMIT}`);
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
  sqlText.value = `SELECT * FROM "${tbl}" LIMIT ${SQL_PREVIEW_MAX_LIMIT};`;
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
        <div class="flex items-center justify-between gap-2 flex-wrap">
          <span class="text-xs font-semibold">
            参数化 SQL 查询台（租户角色强隔离 · 5 秒超时 · 预览上限 LIMIT {{ SQL_PREVIEW_MAX_LIMIT }}）
          </span>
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
          class="px-4 py-2.5 border-b flex items-center justify-between text-xs gap-2 flex-wrap"
          style="border-color: var(--border-line)"
        >
          <div class="flex items-center gap-3 font-mono-num flex-wrap" style="color: var(--text-secondary)">
            <span>影响/返回行：{{ result.rows_affected }}</span>
            <span>耗时：{{ elapsedMs }} ms</span>
            <span v-if="result.truncated" style="color: var(--warn)">
              （已截断：网页预览最多返回 {{ SQL_PREVIEW_MAX_LIMIT }} 行）
            </span>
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
        >{{ formattedResultJson }}</pre>

        <div v-else class="deck-table-wrap max-h-[420px]">
          <table class="deck-table">
            <thead>
              <tr>
                <th v-for="col in result.columns" :key="col" class="font-mono-num">{{ col }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="(row, rIdx) in result.rows" :key="rIdx">
                <td
                  v-for="col in result.columns"
                  :key="col"
                  class="font-mono-num text-xs max-w-[360px] truncate"
                  :title="formatCellRaw(row[col]).slice(0, 2000)"
                >
                  {{ formatCellPreview(row[col]) }}
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </div>
  </div>
</template>
