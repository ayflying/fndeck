<script setup lang="ts">
import { onMounted, reactive, ref, watch } from 'vue';
import { Clock, Play, Plus, RefreshCw, Trash2 } from 'lucide-vue-next';
import type { AppCronItem, AppItem, RunCronRes } from '@/types/api';
import {
  createAppCronApi,
  deleteAppCronApi,
  listAppCronsApi,
  runAppCronApi,
  updateAppCronApi,
} from '@/api/apps';
import { useToast } from '@/composables/useToast';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import ConfirmModal from '@/components/ui/ConfirmModal.vue';
import FormField from '@/components/ui/FormField.vue';

const props = defineProps<{
  workspace: string;
  app: AppItem;
}>();

const toast = useToast();
const crons = ref<AppCronItem[]>([]);
const loading = ref(false);
const runningId = ref<number | null>(null);

// 新建/编辑小弹框
const modalOpen = ref(false);
const editingId = ref<number | null>(null);
const saving = ref(false);
const form = reactive({
  name: '',
  schedule: '*/5 * * * *',
  timezone: 'Asia/Shanghai',
  http_method: 'POST',
  target_path: '/cron',
  payload_json: '',
  enabled: true,
});

// 手动执行结果预览弹框
const runResult = ref<{ name: string; res: RunCronRes } | null>(null);

// 删除确认弹框
const deleteTarget = ref<AppCronItem | null>(null);
const deleting = ref(false);

const schedulePresets = [
  { label: '每分钟', value: '* * * * *' },
  { label: '每 5 分钟', value: '*/5 * * * *' },
  { label: '每小时整点', value: '0 * * * *' },
  { label: '每天 02:00', value: '0 2 * * *' },
  { label: '每周一 09:00', value: '0 9 * * 1' },
];

async function loadCrons() {
  loading.value = true;
  try {
    const res = await listAppCronsApi(props.workspace, props.app.slug);
    crons.value = res.items || [];
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载定时任务失败');
  } finally {
    loading.value = false;
  }
}

function openCreate() {
  editingId.value = null;
  form.name = '';
  form.schedule = '*/5 * * * *';
  form.timezone = 'Asia/Shanghai';
  form.http_method = 'POST';
  form.target_path = '/cron';
  form.payload_json = '';
  form.enabled = true;
  modalOpen.value = true;
}

function openEdit(item: AppCronItem) {
  editingId.value = item.id;
  form.name = item.name;
  form.schedule = item.schedule;
  form.timezone = item.timezone || 'Asia/Shanghai';
  form.http_method = item.http_method || 'POST';
  form.target_path = item.target_path || '/';
  form.payload_json = item.payload_json || '';
  form.enabled = item.enabled;
  modalOpen.value = true;
}

async function handleSave() {
  saving.value = true;
  try {
    const payload = {
      name: form.name.trim(),
      schedule: form.schedule.trim(),
      timezone: form.timezone.trim() || 'Asia/Shanghai',
      http_method: form.http_method,
      target_path: form.target_path.trim() || '/',
      payload_json: form.payload_json.trim(),
      enabled: form.enabled,
    };
    if (editingId.value) {
      await updateAppCronApi(props.workspace, props.app.slug, editingId.value, payload);
      toast.success('定时任务已更新');
    } else {
      await createAppCronApi(props.workspace, props.app.slug, payload);
      toast.success('定时任务已创建');
    }
    modalOpen.value = false;
    await loadCrons();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存定时任务失败');
  } finally {
    saving.value = false;
  }
}

async function toggleEnabled(item: AppCronItem) {
  try {
    await updateAppCronApi(props.workspace, props.app.slug, item.id, { enabled: !item.enabled });
    toast.success(item.enabled ? `已暂停任务 ${item.name}` : `已启用任务 ${item.name}`);
    await loadCrons();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '切换任务状态失败');
  }
}

async function triggerNow(item: AppCronItem) {
  runningId.value = item.id;
  try {
    const res = await runAppCronApi(props.workspace, props.app.slug, item.id);
    runResult.value = { name: item.name, res };
    if (res.error) {
      toast.error(`触发返回异常：${res.error}`);
    } else {
      toast.success(`触发成功（HTTP ${res.status_code} · ${res.duration_ms}ms）`);
    }
    await loadCrons();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '手动触发失败');
  } finally {
    runningId.value = null;
  }
}

async function confirmDelete() {
  if (!deleteTarget.value) return;
  deleting.value = true;
  try {
    await deleteAppCronApi(props.workspace, props.app.slug, deleteTarget.value.id);
    toast.success(`已删除定时任务 ${deleteTarget.value.name}`);
    deleteTarget.value = null;
    await loadCrons();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '删除定时任务失败');
  } finally {
    deleting.value = false;
  }
}

watch(() => [props.workspace, props.app.slug], () => void loadCrons());
onMounted(() => void loadCrons());
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <div class="deck-panel p-4 flex flex-wrap items-center justify-between gap-4">
      <div class="flex flex-col gap-1">
        <div class="flex items-center gap-2 text-sm font-semibold">
          <Clock class="w-4 h-4" style="color: var(--accent)" />
          <span>分布式 Cron 定时任务触发器</span>
        </div>
        <p class="text-xs" style="color: var(--text-muted)">
          由 Hub 调度器按标准 5 段 Cron 表达式自动唤醒并经内部隧道调用本应用（集群模式下通过 Redis 锁防重，请求附带 X-Fndeck-Cron-ID / X-Fndeck-Cron-Name 头）。
        </p>
      </div>
      <div class="flex items-center gap-2">
        <button type="button" class="deck-btn" :disabled="loading" @click="loadCrons">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
        <button type="button" class="deck-btn deck-btn-primary" @click="openCreate">
          <Plus class="w-3.5 h-3.5" />
          新建定时任务
        </button>
      </div>
    </div>

    <div class="deck-panel overflow-hidden">
      <EmptyState
        v-if="!loading && crons.length === 0"
        title="暂无定时任务"
        description="适用于定时抓取数据、消息推送、定时汇总或缓存预热等无常驻后台进程场景"
      >
        <button type="button" class="deck-btn deck-btn-primary" @click="openCreate">
          <Plus class="w-3.5 h-3.5" />
          立即创建定时任务
        </button>
      </EmptyState>

      <div v-else class="deck-table-wrap">
        <table class="deck-table">
          <thead>
            <tr>
              <th>任务名称</th>
              <th>Cron 表达式 / 时区</th>
              <th>触发目标</th>
              <th>状态</th>
              <th>最近触发</th>
              <th>最近结果</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="c in crons" :key="c.id">
              <td class="font-semibold">{{ c.name }}</td>
              <td>
                <div class="font-mono-num text-xs font-medium">{{ c.schedule }}</div>
                <div class="text-[11px]" style="color: var(--text-muted)">{{ c.timezone }}</div>
              </td>
              <td class="font-mono-num text-xs">
                <span class="font-semibold">{{ c.http_method }}</span> {{ c.target_path }}
              </td>
              <td>
                <StatusBadge :value="c.enabled ? 'enabled' : 'disabled'" :label="c.enabled ? '调度中' : '已暂停'" />
              </td>
              <td class="font-mono-num text-xs" style="color: var(--text-muted)">
                {{ c.last_run_at ? c.last_run_at.slice(0, 19).replace('T', ' ') : '尚未触发' }}
              </td>
              <td class="text-xs">
                <template v-if="c.last_run_at">
                  <div class="flex items-center gap-2 font-mono-num">
                    <StatusBadge
                      :value="c.last_error || c.last_status_code >= 400 ? 'error' : 'running'"
                      :label="c.last_status_code > 0 ? `HTTP ${c.last_status_code}` : '失败'"
                    />
                    <span style="color: var(--text-muted)">{{ c.last_duration_ms }} ms</span>
                  </div>
                  <div v-if="c.last_error" class="text-[11px] mt-0.5 max-w-xs truncate" style="color: var(--danger)" :title="c.last_error">
                    {{ c.last_error }}
                  </div>
                </template>
                <span v-else style="color: var(--text-muted)">-</span>
              </td>
              <td>
                <div class="flex items-center gap-1.5">
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm"
                    :disabled="runningId === c.id"
                    title="立即手动触发一次"
                    @click="triggerNow(c)"
                  >
                    <Play class="w-3 h-3" />
                    {{ runningId === c.id ? '执行中' : '立即执行' }}
                  </button>
                  <button type="button" class="deck-btn deck-btn-sm" @click="openEdit(c)">编辑</button>
                  <button type="button" class="deck-btn deck-btn-sm" @click="toggleEnabled(c)">
                    {{ c.enabled ? '暂停' : '启用' }}
                  </button>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                    title="删除定时任务"
                    @click="deleteTarget = c"
                  >
                    <Trash2 class="w-3.5 h-3.5" />
                  </button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- 新建/编辑定时任务小弹框 -->
    <BaseModal
      :open="modalOpen"
      :title="editingId ? '编辑定时任务' : '新建定时任务'"
      subtitle="标准 5 段 Cron（分 时 日 月 周），支持 */n、范围与 @hourly/@daily 别名"
      width="md"
      @close="modalOpen = false"
    >
      <div class="flex flex-col gap-3.5">
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
          <FormField label="任务名称" required>
            <input v-model="form.name" class="deck-input" placeholder="如：每日数据同步" />
          </FormField>
          <FormField label="调度时区">
            <input v-model="form.timezone" class="deck-input font-mono-num" placeholder="Asia/Shanghai" />
          </FormField>
        </div>

        <FormField label="Cron 表达式" required>
          <input v-model="form.schedule" class="deck-input font-mono-num" placeholder="*/5 * * * *" />
          <div class="flex flex-wrap gap-1.5 mt-1.5">
            <button
              v-for="p in schedulePresets"
              :key="p.value"
              type="button"
              class="text-[11px] px-2 py-0.5 rounded border cursor-pointer"
              style="border-color: var(--border-line); color: var(--text-secondary)"
              @click="form.schedule = p.value"
            >
              {{ p.label }} ({{ p.value }})
            </button>
          </div>
        </FormField>

        <div class="grid grid-cols-1 sm:grid-cols-3 gap-3.5">
          <FormField label="HTTP 方法" required>
            <select v-model="form.http_method" class="deck-select">
              <option value="POST">POST</option>
              <option value="GET">GET</option>
              <option value="PUT">PUT</option>
              <option value="DELETE">DELETE</option>
            </select>
          </FormField>
          <FormField class="col-span-2" label="触发相对路径" required>
            <input v-model="form.target_path" class="deck-input font-mono-num" placeholder="/cron/sync" />
          </FormField>
        </div>

        <FormField v-if="form.http_method !== 'GET'" label="可选 JSON 请求体">
          <textarea
            v-model="form.payload_json"
            rows="3"
            class="deck-textarea font-mono-num"
            placeholder='{"source":"cron"}'
          />
        </FormField>

        <label class="flex items-center gap-2 text-xs cursor-pointer">
          <input v-model="form.enabled" type="checkbox" />
          <span>保存后立即开启自动调度</span>
        </label>
      </div>
      <template #footer>
        <button type="button" class="deck-btn" @click="modalOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="saving" @click="handleSave">
          {{ saving ? '保存中...' : '保存任务' }}
        </button>
      </template>
    </BaseModal>

    <!-- 手动触发结果弹框 -->
    <BaseModal
      :open="!!runResult"
      :title="`触发回执 · ${runResult?.name || ''}`"
      width="md"
      @close="runResult = null"
    >
      <div v-if="runResult" class="flex flex-col gap-3">
        <div class="flex items-center gap-3 text-xs font-mono-num">
          <StatusBadge
            :value="runResult.res.error ? 'error' : 'running'"
            :label="runResult.res.status_code > 0 ? `HTTP ${runResult.res.status_code}` : '执行失败'"
          />
          <span>耗时 {{ runResult.res.duration_ms }} ms</span>
        </div>
        <p
          v-if="runResult.res.error"
          class="text-xs p-2.5 rounded border"
          style="background: var(--danger-soft); border-color: var(--danger); color: var(--danger)"
        >
          {{ runResult.res.error }}
        </p>
        <div>
          <div class="text-xs font-medium mb-1" style="color: var(--text-muted)">响应体预览（最多 2KB）</div>
          <pre
            class="p-3 rounded border font-mono-num text-xs overflow-auto max-h-64 whitespace-pre-wrap break-all"
            style="background: var(--bg-subtle); border-color: var(--border-line)"
          >{{ runResult.res.body_sample || '(空响应体)' }}</pre>
        </div>
      </div>
      <template #footer>
        <button type="button" class="deck-btn deck-btn-primary" @click="runResult = null">关闭</button>
      </template>
    </BaseModal>

    <ConfirmModal
      :open="!!deleteTarget"
      title="确认删除定时任务"
      :message="`确定删除定时任务 ${deleteTarget?.name || ''} 吗？`"
      confirm-text="确认删除"
      :loading="deleting"
      @close="deleteTarget = null"
      @confirm="confirmDelete"
    />
  </div>
</template>
