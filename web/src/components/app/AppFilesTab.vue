<script setup lang="ts">
import { onMounted, reactive, ref, watch } from 'vue';
import { Globe, Link2, Lock, RefreshCw, Trash2, Upload } from 'lucide-vue-next';
import {
  deleteAppFileApi,
  listAppFilesApi,
  signAppFileApi,
  updateAppFileVisibilityApi,
  uploadAppFileApi,
} from '@/api/cloud';
import type { AppFileItem } from '@/types/cloud';
import { formatBytes } from '@/types/billing';
import { useToast } from '@/composables/useToast';
import EmptyState from '@/components/ui/EmptyState.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';
import FileWorkbench from '@/components/app/FileWorkbench.vue';

const props = defineProps<{
  workspace: string;
  appSlug: string;
}>();

const toast = useToast();
const loading = ref(false);
const prefix = ref('');
const files = ref<AppFileItem[]>([]);
const totalBytes = ref(0);

const uploadOpen = ref(false);
const uploading = ref(false);
const uploadForm = reactive({
  file_path: '',
  content_base64: '',
  content_text: '',
  content_type: '',
  is_public: false,
  selectedFileName: '',
});

async function loadFiles() {
  if (!props.workspace || !props.appSlug) return;
  loading.value = true;
  try {
    const res = await listAppFilesApi(props.workspace, props.appSlug, prefix.value);
    files.value = res.items || [];
    totalBytes.value = res.total_bytes || 0;
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载云存储文件失败');
  } finally {
    loading.value = false;
  }
}

function openUpload() {
  uploadForm.file_path = '';
  uploadForm.content_base64 = '';
  uploadForm.content_text = '';
  uploadForm.content_type = '';
  uploadForm.is_public = false;
  uploadForm.selectedFileName = '';
  uploadOpen.value = true;
}

function handleFileSelect(ev: Event) {
  const input = ev.target as HTMLInputElement;
  const f = input.files?.[0];
  if (!f) return;
  uploadForm.selectedFileName = f.name;
  if (!uploadForm.file_path.trim()) {
    uploadForm.file_path = f.name;
  }
  uploadForm.content_type = f.type || '';
  const reader = new FileReader();
  reader.onload = () => {
    uploadForm.content_base64 = String(reader.result || '');
  };
  reader.readAsDataURL(f);
}

async function submitUpload() {
  if (!uploadForm.file_path.trim()) {
    toast.error('请填写目标文件路径');
    return;
  }
  uploading.value = true;
  try {
    await uploadAppFileApi(props.workspace, props.appSlug, {
      file_path: uploadForm.file_path.trim(),
      content_base64: uploadForm.content_base64 || undefined,
      content_text: uploadForm.content_base64 ? undefined : uploadForm.content_text,
      content_type: uploadForm.content_type.trim() || undefined,
      is_public: uploadForm.is_public,
    });
    uploadOpen.value = false;
    toast.success('文件已上传至应用云存储');
    await loadFiles();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '上传文件失败');
  } finally {
    uploading.value = false;
  }
}

async function toggleVisibility(item: AppFileItem) {
  try {
    await updateAppFileVisibilityApi(props.workspace, props.appSlug, item.file_path, !item.is_public);
    toast.success(item.is_public ? '已切换为私有文件' : '已开启免鉴权公开直链');
    await loadFiles();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '切换文件可见性失败');
  }
}

async function copySignedLink(item: AppFileItem) {
  try {
    let targetPath = item.public_url || '';
    if (!item.is_public) {
      const res = await signAppFileApi(props.workspace, props.appSlug, item.file_path, 3600);
      targetPath = res.signed_url;
    }
    const fullUrl = `${window.location.origin}${targetPath}`;
    await navigator.clipboard.writeText(fullUrl);
    toast.success(item.is_public ? '已复制公开直链地址' : '已复制 1 小时有效签名直链');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '生成访问链接失败');
  }
}

async function removeFile(item: AppFileItem) {
  try {
    await deleteAppFileApi(props.workspace, props.appSlug, item.file_path);
    toast.success(`已删除文件 ${item.file_path}`);
    await loadFiles();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '删除文件失败');
  }
}

watch(() => [props.workspace, props.appSlug], () => void loadFiles());
onMounted(() => void loadFiles());
</script>

<template>
  <div class="deck-card p-4 space-y-4">
    <FileWorkbench :workspace="workspace" :app-slug="appSlug" />
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex items-center gap-2">
        <input
          v-model="prefix"
          type="text"
          class="deck-input !w-56 text-xs"
          placeholder="按路径前缀筛选，如 images/"
          @keyup.enter="loadFiles"
        />
        <button type="button" class="deck-btn deck-btn-sm" :disabled="loading" @click="loadFiles">
          <RefreshCw class="size-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
        <span class="text-xs" style="color: var(--text-muted)">
          共 {{ files.length }} 个文件 · 已占 {{ formatBytes(totalBytes) }}
        </span>
      </div>

      <button type="button" class="deck-btn deck-btn-sm deck-btn-primary" @click="openUpload">
        <Upload class="size-3.5" />
        上传文件
      </button>
    </div>

    <div v-if="files.length > 0" class="overflow-x-auto">
      <table class="deck-table w-full text-xs">
        <thead>
          <tr>
            <th>文件路径</th>
            <th>类型</th>
            <th class="text-right">大小</th>
            <th>访问权限</th>
            <th>更新时间</th>
            <th class="text-right">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="item in files" :key="item.id">
            <td class="font-mono font-medium">{{ item.file_path }}</td>
            <td style="color: var(--text-muted)">{{ item.content_type }}</td>
            <td class="text-right font-mono">{{ formatBytes(item.size_bytes) }}</td>
            <td>
              <button
                type="button"
                class="inline-flex items-center gap-1 px-2 py-0.5 rounded text-[11px] border cursor-pointer"
                style="border-color: var(--border-line)"
                @click="toggleVisibility(item)"
              >
                <Globe v-if="item.is_public" class="size-3" />
                <Lock v-else class="size-3" />
                {{ item.is_public ? '公开直链' : '私有签名' }}
              </button>
            </td>
            <td class="font-mono">{{ item.updated_at }}</td>
            <td class="text-right space-x-1.5">
              <button type="button" class="deck-btn deck-btn-sm" @click="copySignedLink(item)">
                <Link2 class="size-3.5" />
                {{ item.is_public ? '复制直链' : '签发链接' }}
              </button>
              <button type="button" class="deck-btn deck-btn-sm deck-btn-danger" @click="removeFile(item)">
                <Trash2 class="size-3.5" />
              </button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <EmptyState
      v-else
      title="应用云存储为空"
      description="支持直接上传图片、文档或通过运行期 /data/v1/files 接口读写文件。"
    />

    <BaseModal :open="uploadOpen" title="上传文件到应用云存储" @close="uploadOpen = false">
      <div class="space-y-3">
        <FormField label="选择本地文件（可选，自动转 Base64 上传）">
          <input type="file" class="deck-input text-xs" @change="handleFileSelect" />
        </FormField>

        <FormField label="应用内保存路径（例如 images/banner.png）">
          <input v-model="uploadForm.file_path" type="text" class="deck-input" placeholder="images/demo.txt" />
        </FormField>

        <FormField v-if="!uploadForm.content_base64" label="或直接输入纯文本内容">
          <textarea v-model="uploadForm.content_text" rows="5" class="deck-input font-mono text-xs" />
        </FormField>
        <div v-else class="text-xs px-3 py-2 rounded border" style="border-color: var(--border-line); color: var(--text-muted)">
          已选中本地文件：{{ uploadForm.selectedFileName }}（将以二进制原样写入）
        </div>

        <label class="flex items-center gap-2 text-xs cursor-pointer">
          <input v-model="uploadForm.is_public" type="checkbox" />
          <span>允许免鉴权公开直链访问（适合头像、图片与静态附件）</span>
        </label>
      </div>

      <template #footer>
        <button type="button" class="deck-btn" @click="uploadOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="uploading" @click="submitUpload">
          {{ uploading ? '上传中...' : '确认上传' }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>
