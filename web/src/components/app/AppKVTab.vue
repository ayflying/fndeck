<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue';
import { Plus, RefreshCw, Search, Trash2 } from 'lucide-vue-next';
import type { KVItem } from '@/types/api';
import { deleteAppKVApi, getAppKVApi, listAppKVApi, putAppKVApi } from '@/api/apps';
import { useToast } from '@/composables/useToast';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';

const KV_PREVIEW_MAX_LIMIT = 50;
const KV_VALUE_PREVIEW_CHARS = 180;

const props = defineProps<{
  workspace: string;
  appSlug: string;
}>();

const toast = useToast();
const backend = ref('');
const items = ref<KVItem[]>([]);
const prefix = ref('');
const limit = ref(50);
const truncated = ref(false);
const truncatedKeys = ref<Set<string>>(new Set());
const loading = ref(false);
const loadingKey = ref('');

const modalOpen = ref(false);
const saving = ref(false);
const form = reactive({ key: '', valueText: '{}', ttlSeconds: 0 });

function formatValuePreview(val: unknown): string {
  const s = typeof val === 'string' ? val : JSON.stringify(val);
  if (!s) return '';
  if (s.length <= KV_VALUE_PREVIEW_CHARS) return s;
  return `${s.slice(0, KV_VALUE_PREVIEW_CHARS)}…`;
}

async function loadKV() {
  // 网页预览硬上限 50 条，防止海量键扫描或大值列表把后台与浏览器卡爆
  limit.value = Math.min(Math.max(1, Math.floor(Number(limit.value) || KV_PREVIEW_MAX_LIMIT)), KV_PREVIEW_MAX_LIMIT);
  loading.value = true;
  try {
    const res = await listAppKVApi(props.workspace, props.appSlug, prefix.value.trim(), limit.value);
    backend.value = res.backend;
    items.value = res.items || [];
    truncated.value = Boolean(res.truncated);
    truncatedKeys.value = new Set(res.truncated_keys || []);
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '读取 KV 列表失败');
  } finally {
    loading.value = false;
  }
}

async function openEdit(item?: KVItem) {
  if (!item) {
    form.key = '';
    form.valueText = '{\n  "ok": true\n}';
    form.ttlSeconds = 0;
    modalOpen.value = true;
    return;
  }

  let fullValue: unknown = item.value;
  // 若该键在列表阶段因体积过大被截断预览，编辑前必须按需拉取完整值，避免误用截断文本覆盖原数据
  if (truncatedKeys.value.has(item.key)) {
    loadingKey.value = item.key;
    try {
      const detail = await getAppKVApi(props.workspace, props.appSlug, item.key);
      fullValue = detail.item.value;
    } catch (err) {
      toast.error(err instanceof Error ? err.message : '加载完整 KV 值失败');
      return;
    } finally {
      loadingKey.value = '';
    }
  }

  form.key = item.key;
  form.valueText = JSON.stringify(fullValue, null, 2);
  form.ttlSeconds = 0;
  modalOpen.value = true;
}

async function saveKV() {
  let parsed: unknown;
  try {
    parsed = JSON.parse(form.valueText);
  } catch {
    toast.error('Value 必须是合法的 JSON 内容');
    return;
  }
  saving.value = true;
  try {
    await putAppKVApi(props.workspace, props.appSlug, form.key.trim(), parsed, Number(form.ttlSeconds) || 0);
    toast.success(`KV 键 ${form.key.trim()} 已保存`);
    modalOpen.value = false;
    await loadKV();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存 KV 失败');
  } finally {
    saving.value = false;
  }
}

async function removeKV(key: string) {
  try {
    await deleteAppKVApi(props.workspace, props.appSlug, key);
    toast.success(`已删除 KV 键 ${key}`);
    await loadKV();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '删除 KV 失败');
  }
}

onMounted(() => void loadKV());
</script>

<template>
  <div class="w-full deck-panel overflow-hidden">
    <div
      class="px-4 py-3 border-b flex flex-wrap items-center justify-between gap-3"
      style="border-color: var(--border-line)"
    >
      <div class="flex items-center gap-2.5 flex-wrap">
        <StatusBadge :value="backend || 'postgres'" :label="`当前后端: ${backend || '-'}`" />
        <div class="relative">
          <Search class="w-3.5 h-3.5 absolute left-2.5 top-1/2 -translate-y-1/2" style="color: var(--text-muted)" />
          <input
            v-model="prefix"
            class="deck-input !pl-8 !py-1.5 !w-56 font-mono-num"
            placeholder="按前缀搜索键名..."
            @keyup.enter="loadKV"
          />
        </div>
        <select v-model.number="limit" class="deck-input !py-1.5 !w-28 font-mono-num text-xs" @change="loadKV">
          <option :value="20">最多 20 条</option>
          <option :value="50">最多 50 条</option>
        </select>
        <button type="button" class="deck-btn deck-btn-sm" :disabled="loading" @click="loadKV">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          查询
        </button>
        <span class="text-xs" style="color: var(--text-muted)">
          预览上限 {{ KV_PREVIEW_MAX_LIMIT }} 条 · 大值自动截断（编辑时按需加载）
        </span>
      </div>

      <button type="button" class="deck-btn deck-btn-primary deck-btn-sm" @click="openEdit()">
        <Plus class="w-3.5 h-3.5" />
        写入 KV 键
      </button>
    </div>

    <div
      v-if="truncated"
      class="px-4 py-2 text-xs border-b"
      style="background: color-mix(in srgb, var(--warn) 10%, transparent); border-color: var(--border-line); color: var(--warn)"
    >
      当前前缀匹配超过 {{ limit }} 条，已自动限制仅预览前 {{ limit }} 条以防后台卡顿；请输入更精确的键名前缀缩小查询范围。
    </div>

    <EmptyState
      v-if="!loading && items.length === 0"
      title="当前无匹配的 KV 数据"
      description="点击「写入 KV 键」或在函数内调用 FNDECK_DATA_URL/kv/{key} 写入"
    />

    <div v-else class="deck-table-wrap">
      <table class="deck-table">
        <thead>
          <tr>
            <th>键名 (Key)</th>
            <th>JSON 值预览</th>
            <th>过期时间</th>
            <th>更新时间</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="item in items" :key="item.key">
            <td class="font-mono-num font-medium">{{ item.key }}</td>
            <td class="font-mono-num text-xs max-w-[420px] truncate" style="color: var(--text-secondary)">
              <span
                v-if="truncatedKeys.has(item.key)"
                class="inline-block mr-1.5 px-1.5 py-0.5 rounded text-[10px] font-semibold"
                style="background: color-mix(in srgb, var(--warn) 16%, transparent); color: var(--warn)"
              >
                大值已截断
              </span>
              {{ formatValuePreview(item.value) }}
            </td>
            <td class="font-mono-num text-xs" style="color: var(--text-muted)">
              {{ item.expires_at ? item.expires_at.slice(0, 19).replace('T', ' ') : '永不过期' }}
            </td>
            <td class="font-mono-num text-xs" style="color: var(--text-muted)">
              {{ item.updated_at ? item.updated_at.slice(0, 19).replace('T', ' ') : '-' }}
            </td>
            <td>
              <div class="flex items-center gap-2">
                <button
                  type="button"
                  class="deck-btn deck-btn-sm"
                  :disabled="loadingKey === item.key"
                  @click="openEdit(item)"
                >
                  {{ loadingKey === item.key ? '加载中...' : '编辑' }}
                </button>
                <button
                  type="button"
                  class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                  @click="removeKV(item.key)"
                >
                  <Trash2 class="w-3.5 h-3.5" />
                </button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <BaseModal :open="modalOpen" title="写入 / 编辑 KV 键" width="md" @close="modalOpen = false">
      <div class="flex flex-col gap-3.5">
        <div class="grid grid-cols-1 sm:grid-cols-3 gap-3.5">
          <div class="sm:col-span-2">
            <FormField label="键名 (Key)" required>
              <input v-model="form.key" class="deck-input font-mono-num" placeholder="config:theme" />
            </FormField>
          </div>
          <FormField label="TTL 过期秒数 (0 永不过期)">
            <input v-model.number="form.ttlSeconds" type="number" min="0" class="deck-input font-mono-num" />
          </FormField>
        </div>
        <FormField label="JSON 值" required>
          <textarea v-model="form.valueText" class="deck-textarea min-h-[160px]" />
        </FormField>
      </div>
      <template #footer>
        <button type="button" class="deck-btn" @click="modalOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="saving" @click="saveKV">
          {{ saving ? '保存中...' : '保存 KV' }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>
