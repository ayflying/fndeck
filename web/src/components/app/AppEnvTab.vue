<script setup lang="ts">
import { reactive, ref } from 'vue';
import { Plus, Trash2 } from 'lucide-vue-next';
import { setAppEnvApi } from '@/api/apps';
import { useToast } from '@/composables/useToast';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';
import EmptyState from '@/components/ui/EmptyState.vue';

const props = defineProps<{
  workspace: string;
  appSlug: string;
  envKeys: string[];
}>();

const emit = defineEmits<{
  (e: 'updated'): void;
}>();

const toast = useToast();
const modalOpen = ref(false);
const saving = ref(false);
const form = reactive({ key: '', value: '' });

function openEdit(existingKey = '') {
  form.key = existingKey;
  form.value = '';
  modalOpen.value = true;
}

async function saveEnv() {
  const k = form.key.trim();
  if (!k) return;
  saving.value = true;
  try {
    await setAppEnvApi(props.workspace, props.appSlug, { [k]: form.value });
    toast.success(`环境变量 ${k} 已加密保存`);
    modalOpen.value = false;
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存环境变量失败');
  } finally {
    saving.value = false;
  }
}

async function removeEnv(k: string) {
  try {
    await setAppEnvApi(props.workspace, props.appSlug, { [k]: null });
    toast.success(`已删除环境变量 ${k}`);
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '删除环境变量失败');
  }
}
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <div class="deck-panel overflow-hidden">
      <div
        class="px-4 py-3 border-b flex items-center justify-between gap-2"
        style="border-color: var(--border-line)"
      >
        <div>
          <h2 class="text-sm font-semibold">加密环境变量</h2>
          <p class="text-xs" style="color: var(--text-muted)">
            全部使用 AES-256-GCM 密文落盘，界面与日志均永不回显明文
          </p>
        </div>
        <button type="button" class="deck-btn deck-btn-primary" @click="openEdit()">
          <Plus class="w-3.5 h-3.5" />
          新增环境变量
        </button>
      </div>

      <EmptyState
        v-if="envKeys.length === 0"
        title="暂未配置自定义环境变量"
        description="点击「新增环境变量」注入 API Key 或业务配置，下次发版生效"
      />

      <div v-else class="deck-table-wrap">
        <table class="deck-table">
          <thead>
            <tr>
              <th>变量键名</th>
              <th>密文值</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="k in envKeys" :key="k">
              <td class="font-mono-num font-medium">{{ k }}</td>
              <td class="font-mono-num text-xs" style="color: var(--text-muted)">••••••••（已加密存储）</td>
              <td>
                <div class="flex items-center gap-2">
                  <button type="button" class="deck-btn deck-btn-sm" @click="openEdit(k)">覆盖更新</button>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                    @click="removeEnv(k)"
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

    <div class="deck-panel p-4 text-xs" style="color: var(--text-muted)">
      <strong style="color: var(--text-secondary)">系统自动注入变量（只读参考）：</strong>
      <code class="font-mono-num ml-2">FNDECK_DATA_URL</code>、
      <code class="font-mono-num">FNDECK_DATA_TOKEN</code>、
      <code class="font-mono-num">DATABASE_URL</code>（开启独立 PG 且套餐允许直连时自动注入）、
      <code class="font-mono-num">PORT</code>
    </div>

    <BaseModal
      :open="modalOpen"
      title="设置加密环境变量"
      subtitle="保存后密文落盘，不可修改系统保留键 FNDECK_DATA_TOKEN / PORT"
      width="sm"
      @close="modalOpen = false"
    >
      <div class="flex flex-col gap-3.5">
        <FormField label="变量键名" required>
          <input v-model="form.key" class="deck-input font-mono-num" placeholder="OPENAI_API_KEY" />
        </FormField>
        <FormField label="变量明文值" required>
          <input v-model="form.value" type="password" class="deck-input font-mono-num" placeholder="请输入值" />
        </FormField>
      </div>
      <template #footer>
        <button type="button" class="deck-btn" @click="modalOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="saving" @click="saveEnv">
          {{ saving ? '保存中...' : '加密保存' }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>
