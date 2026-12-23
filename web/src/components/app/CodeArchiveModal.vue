<script setup lang="ts">
import { reactive, ref, watch } from 'vue';
import { FolderArchive, Upload } from 'lucide-vue-next';
import { deployCodeApi } from '@/api/apps';
import { formatBytes } from '@/types/billing';
import { uploadFileViaTicket } from '@/utils/chunkedUpload';
import { useToast } from '@/composables/useToast';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';

const props = defineProps<{
  open: boolean;
  workspace: string;
  appSlug: string;
  runtime?: string;
}>();

const emit = defineEmits<{
  close: [];
  deployed: [versionNo: number];
}>();

const toast = useToast();
const deploying = ref(false);
const dragOver = ref(false);
const fileInputRef = ref<HTMLInputElement | null>(null);
const selectedFile = ref<File | null>(null);
const progressLabel = ref('');
const progressPercent = ref(0);

const form = reactive({
  entry: '',
  dependencies: '',
  note: '',
});

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      selectedFile.value = null;
      progressLabel.value = '';
      progressPercent.value = 0;
      form.entry = '';
      form.dependencies = '';
      form.note = '';
    }
  },
);

function pickArchive(file: File | undefined) {
  if (!file) return;
  const lower = file.name.toLowerCase();
  if (!lower.endsWith('.zip') && !lower.endsWith('.tar.gz') && !lower.endsWith('.tgz')) {
    toast.error('仅支持 .zip 或 .tar.gz / .tgz 压缩包');
    return;
  }
  selectedFile.value = file;
}

function handleFileChange(ev: Event) {
  const input = ev.target as HTMLInputElement;
  pickArchive(input.files?.[0]);
  input.value = '';
}

function handleDrop(ev: DragEvent) {
  ev.preventDefault();
  dragOver.value = false;
  pickArchive(ev.dataTransfer?.files?.[0]);
}

async function submitArchive() {
  if (!selectedFile.value) {
    toast.error('请先选择或拖入 .zip / .tar.gz 代码压缩包');
    return;
  }
  deploying.value = true;
  progressPercent.value = 5;
  progressLabel.value = `准备上传 ${selectedFile.value.name}...`;
  try {
    const { uploadId } = await uploadFileViaTicket(
      props.workspace,
      props.appSlug,
      'code',
      selectedFile.value,
      (p) => {
        progressPercent.value = Math.round(p.percent * 0.85);
        progressLabel.value =
          p.totalParts > 1
            ? `分片上传中 ${p.part}/${p.totalParts}（${p.percent}%）`
            : `上传压缩包中（${p.percent}%）`;
      },
    );
    progressPercent.value = 92;
    progressLabel.value = '正在解压代码包、处理依赖并下发节点...';
    const res = await deployCodeApi(props.workspace, props.appSlug, {
      upload_id: uploadId,
      entry: form.entry.trim() || undefined,
      dependencies: form.dependencies.trim() || undefined,
      note: form.note.trim() || `压缩包发布 ${selectedFile.value.name}`,
    });
    progressPercent.value = 100;
    toast.success(`v${res.release.version_no} 压缩包发布成功${res.deps_cache_hit ? '（命中依赖缓存）' : ''}`);
    emit('deployed', res.release.version_no);
    emit('close');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '代码压缩包发布失败');
  } finally {
    deploying.value = false;
  }
}
</script>

<template>
  <BaseModal :open="open" title="上传代码压缩包发版（.zip / .tar.gz）" @close="!deploying && emit('close')">
    <div class="space-y-3.5">
      <!-- 拖拽 / 点击选择压缩包 -->
      <div
        class="rounded-lg border-2 border-dashed p-5 text-center cursor-pointer transition-colors"
        :style="
          dragOver
            ? { borderColor: 'var(--accent)', background: 'var(--accent-soft)' }
            : { borderColor: 'var(--border-line)', background: 'var(--bg-subtle)' }
        "
        @click="fileInputRef?.click()"
        @dragenter.prevent="dragOver = true"
        @dragover.prevent="dragOver = true"
        @dragleave.prevent="dragOver = false"
        @drop="handleDrop"
      >
        <input
          ref="fileInputRef"
          type="file"
          accept=".zip,.tar.gz,.tgz,application/zip,application/gzip"
          hidden
          @change="handleFileChange"
        />
        <div class="flex flex-col items-center gap-1.5">
          <FolderArchive v-if="selectedFile" class="size-6" style="color: var(--accent)" />
          <Upload v-else class="size-6" style="color: var(--text-muted)" />
          <div v-if="selectedFile" class="text-xs font-semibold font-mono-num">
            {{ selectedFile.name }}（{{ formatBytes(selectedFile.size) }}）
          </div>
          <div v-else class="text-xs font-medium">
            拖拽 .zip 或 .tar.gz 代码压缩包到此处，或点击选择文件
          </div>
          <div class="text-[11px]" style="color: var(--text-muted)">
            自动剥离单层顶层目录，大包自动分片上传（最大 64 MB）
          </div>
        </div>
      </div>

      <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
        <FormField
          label="入口文件（可选）"
          :hint="`留空自动识别（${runtime === 'python' ? 'main.py' : runtime === 'bun' ? 'index.ts' : 'index.mjs / index.js'}）`"
        >
          <input v-model="form.entry" type="text" class="deck-input font-mono-num" placeholder="如 src/index.ts" />
        </FormField>
        <FormField label="发布备注（可选）">
          <input v-model="form.note" type="text" class="deck-input" placeholder="简述本次发版内容" />
        </FormField>
      </div>

      <FormField label="依赖清单覆盖（可选，留空自动使用包内 package.json / requirements.txt）">
        <textarea
          v-model="form.dependencies"
          rows="2"
          class="deck-input font-mono text-xs"
          placeholder="留空则直接读取压缩包内的依赖文件"
        />
      </FormField>

      <!-- 上传与发版进度条 -->
      <div v-if="deploying" class="space-y-1.5 text-xs">
        <div class="flex items-center justify-between gap-2">
          <span class="truncate">{{ progressLabel }}</span>
          <span class="font-mono-num shrink-0">{{ progressPercent }}%</span>
        </div>
        <div class="w-full h-1.5 rounded-full overflow-hidden" style="background: rgba(148, 163, 184, 0.25)">
          <div
            class="h-full rounded-full transition-all duration-200"
            :style="{ width: `${Math.max(5, progressPercent)}%`, background: 'var(--accent)' }"
          />
        </div>
      </div>
    </div>

    <template #footer>
      <button type="button" class="deck-btn" :disabled="deploying" @click="emit('close')">取消</button>
      <button type="button" class="deck-btn deck-btn-primary" :disabled="deploying || !selectedFile" @click="submitArchive">
        {{ deploying ? '上传发布中...' : '上传并发布上线' }}
      </button>
    </template>
  </BaseModal>
</template>
