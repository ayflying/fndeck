<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { Code2, Image as ImageIcon, Save, Search, X } from 'lucide-vue-next';
import CodeMirrorEditor from '@/components/ui/CodeMirrorEditor.vue';

const props = withDefaults(defineProps<{
  open: boolean;
  filePath: string;
  modelValue?: string;
  imageUrl?: string;
  loading?: boolean;
  saving?: boolean;
  readonly?: boolean;
  warningText?: string;
  saveLabel?: string;
}>(), {
  modelValue: '',
  imageUrl: '',
  loading: false,
  saving: false,
  readonly: false,
  warningText: '',
  saveLabel: '保存',
});

const emit = defineEmits<{
  close: [];
  'update:modelValue': [value: string];
  save: [value: string];
}>();

const editorRef = ref<InstanceType<typeof CodeMirrorEditor> | null>(null);
const draft = ref(props.modelValue);
const dirty = ref(false);

watch(
  () => [props.open, props.filePath, props.modelValue] as const,
  ([isOpen, , val]) => {
    if (isOpen) {
      draft.value = val;
      dirty.value = false;
    }
  },
  { immediate: true },
);

const fileExt = computed(() => {
  const name = props.filePath.split('/').pop() || '';
  const idx = name.lastIndexOf('.');
  return idx >= 0 ? name.slice(idx + 1).toUpperCase() : 'TEXT';
});

function onEdit(nextVal: string) {
  draft.value = nextVal;
  dirty.value = true;
  emit('update:modelValue', nextVal);
}

function handleSave() {
  if (props.readonly || props.saving || props.loading || props.imageUrl) return;
  emit('save', draft.value);
}

function handleClose() {
  if (dirty.value && !props.readonly && !props.imageUrl) {
    if (!window.confirm('当前文件有未保存修改，确定关闭弹框吗？')) return;
  }
  emit('close');
}
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-50 flex items-center justify-center p-3 sm:p-5 bg-slate-950/70 backdrop-blur-[2px]"
      @click.self="handleClose"
    >
      <div
        class="w-full max-w-5xl rounded-xl border shadow-2xl flex flex-col max-h-[90vh] overflow-hidden"
        style="background: #14171f; border-color: #2c323c; color: #e2e8f0"
      >
        <!-- 顶部标题栏 -->
        <div
          class="flex items-center justify-between gap-3 px-4 py-3 border-b shrink-0"
          style="border-color: #2c323c; background: #181b22"
        >
          <div class="flex items-center gap-2.5 min-w-0">
            <ImageIcon v-if="imageUrl" class="size-4 text-sky-400 shrink-0" />
            <Code2 v-else class="size-4 text-emerald-400 shrink-0" />
            <span class="font-mono-num text-sm font-medium truncate text-slate-100">{{ filePath }}</span>
            <span
              class="text-[10px] font-mono-num px-1.5 py-0.5 rounded shrink-0"
              style="background: #252b37; color: #94a3b8"
            >
              {{ imageUrl ? 'IMAGE' : fileExt }}
            </span>
            <span
              v-if="dirty && !readonly && !imageUrl"
              class="text-[11px] px-1.5 py-0.5 rounded shrink-0"
              style="background: rgba(245, 158, 11, 0.18); color: #fbbf24"
            >
              未保存
            </span>
          </div>

          <div class="flex items-center gap-2 shrink-0">
            <button
              v-if="!imageUrl && !loading"
              type="button"
              class="inline-flex items-center gap-1.5 px-2.5 py-1 rounded text-xs cursor-pointer transition-colors"
              style="background: #252b37; color: #cbd5e1"
              title="查找（Ctrl+F）"
              @click="editorRef?.showSearch()"
            >
              <Search class="size-3.5" />
              查找
            </button>
            <button
              type="button"
              class="p-1.5 rounded text-slate-400 hover:text-white hover:bg-slate-800 cursor-pointer"
              title="关闭"
              @click="handleClose"
            >
              <X class="size-4" />
            </button>
          </div>
        </div>

        <!-- 警告提示条（可选） -->
        <div
          v-if="warningText"
          class="px-4 py-2 text-xs border-b shrink-0"
          style="background: rgba(245, 158, 11, 0.12); border-color: #2c323c; color: #fbbf24"
        >
          {{ warningText }}
        </div>

        <!-- 主体区：黑底代码编辑器或图片预览 -->
        <div class="flex-1 min-h-0 overflow-hidden p-3" style="background: #14171f">
          <div v-if="loading" class="h-[60vh] grid place-items-center text-xs text-slate-400">
            正在加载文件内容...
          </div>
          <div
            v-else-if="imageUrl"
            class="h-[60vh] grid place-items-center overflow-auto rounded-lg border p-4"
            style="border-color: #2c323c; background: #1a1e26"
          >
            <img :src="imageUrl" :alt="filePath" class="max-w-full max-h-full object-contain rounded" />
          </div>
          <CodeMirrorEditor
            v-else
            ref="editorRef"
            :model-value="draft"
            :file-name="filePath"
            :readonly="readonly"
            height="62vh"
            @update:model-value="onEdit"
            @save="handleSave"
          />
        </div>

        <!-- 底部操作栏 -->
        <div
          class="flex items-center justify-between gap-3 px-4 py-3 border-t shrink-0"
          style="border-color: #2c323c; background: #181b22"
        >
          <span class="text-[11px] text-slate-400">
            {{ imageUrl ? '图片只读预览' : readonly ? '只读查看模式 · Ctrl+F 搜索' : '黑底代码高亮编辑器 · Ctrl+S 快捷保存 · Ctrl+F 搜索' }}
          </span>
          <div class="flex items-center gap-2">
            <button
              type="button"
              class="px-3 py-1.5 rounded-md text-xs font-medium cursor-pointer border"
              style="border-color: #363e4f; background: #232834; color: #cbd5e1"
              @click="handleClose"
            >
              {{ readonly || imageUrl ? '关闭' : '取消' }}
            </button>
            <button
              v-if="!readonly && !imageUrl"
              type="button"
              class="inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded-md text-xs font-medium cursor-pointer bg-blue-600 hover:bg-blue-500 text-white disabled:opacity-50"
              :disabled="saving || loading"
              @click="handleSave"
            >
              <Save class="size-3.5" />
              {{ saving ? '保存中...' : saveLabel }}
            </button>
          </div>
        </div>
      </div>
    </div>
  </Teleport>
</template>
