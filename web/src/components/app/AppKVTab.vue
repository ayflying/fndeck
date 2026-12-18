<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue';
import { Plus, RefreshCw, Search, Trash2 } from 'lucide-vue-next';
import type { KVItem } from '@/types/api';
import { deleteAppKVApi, listAppKVApi, putAppKVApi } from '@/api/apps';
import { useToast } from '@/composables/useToast';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';

const props = defineProps<{
  workspace: string;
  appSlug: string;
}>();

const toast = useToast();
const backend = ref('');
const items = ref<KVItem[]>([]);
const prefix = ref('');
const loading = ref(false);

const modalOpen = ref(false);
const saving = ref(false);
const form = reactive({ key: '', valueText: '{}', ttlSeconds: 0 });

async function loadKV() {
  loading.value = true;
  try {
    const res = await listAppKVApi(props.workspace, props.appSlug, prefix.value.trim(), 200);
    backend.value = res.backend;
    items.value = res.items || [];
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '读取 KV 列表失败');
  } finally {
    loading.value = false;
  }
}

function openEdit(item?: KVItem) {
  if (item) {
    form.key = item.key;
    form.valueText = JSON.stringify(item.value, null, 2);
    form.ttlSeconds = 0;
  } else {
    form.key = '';
    form.valueText = '{\n  "ok": true\n}';
    form.ttlSeconds = 0;
  }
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
        <button type="button" class="deck-btn deck-btn-sm" :disabled="loading" @click="loadKV">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          查询
        </button>
      </div>

      <button type="button" class="deck-btn deck-btn-primary deck-btn-sm" @click="openEdit()">
        <Plus class="w-3.5 h-3.5" />
        写入 KV 键
      </button>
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
              {{ JSON.stringify(item.value) }}
            </td>
            <td class="font-mono-num text-xs" style="color: var(--text-muted)">
              {{ item.expires_at ? item.expires_at.slice(0, 19).replace('T', ' ') : '永不过期' }}
            </td>
            <td class="font-mono-num text-xs" style="color: var(--text-muted)">
              {{ item.updated_at ? item.updated_at.slice(0, 19).replace('T', ' ') : '-' }}
            </td>
            <td>
              <div class="flex items-center gap-2">
                <button type="button" class="deck-btn deck-btn-sm" @click="openEdit(item)">编辑</button>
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
