<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue';
import { Download, Globe, HardDrive, Link2, Lock } from 'lucide-vue-next';
import {
  createAppTextFileApi,
  deleteAppFileApi,
  listAppFilesApi,
  readAppTextFileApi,
  renameAppFileApi,
  saveAppTextFileApi,
  signAppFileApi,
  updateAppFileVisibilityApi,
  uploadAppFileApi,
} from '@/api/cloud';
import type { AppFileItem } from '@/types/cloud';
import { formatBytes } from '@/types/billing';
import { CHUNK_UPLOAD_THRESHOLD_BYTES, uploadFileViaTicket, type DroppedFileEntry } from '@/utils/chunkedUpload';
import { useToast } from '@/composables/useToast';
import FileExplorer, {
  isExplorerEditableText,
  isExplorerImage,
  type ExplorerFileItem,
} from '@/components/ui/FileExplorer.vue';
import CodeEditorModal from '@/components/ui/CodeEditorModal.vue';

const props = defineProps<{
  workspace: string;
  appSlug: string;
}>();

const toast = useToast();
const loading = ref(false);
const files = ref<AppFileItem[]>([]);
const totalBytes = ref(0);
const uploadProgress = ref<{ active: boolean; label: string; percent: number } | null>(null);

// 黑底代码编辑 / 图片预览弹框状态
const editorOpen = ref(false);
const editorLoading = ref(false);
const editorSaving = ref(false);
const editorTarget = ref<AppFileItem | null>(null);
const editorContent = ref('');
const editorImageUrl = ref('');

const explorerItems = computed<ExplorerFileItem[]>(() =>
  files.value.map((f) => ({
    path: f.file_path,
    size: f.size_bytes,
    updatedAt: f.updated_at,
    contentType: f.content_type,
    raw: f,
  })),
);

function clearPreviewUrl() {
  if (editorImageUrl.value.startsWith('blob:')) {
    URL.revokeObjectURL(editorImageUrl.value);
  }
  editorImageUrl.value = '';
}

async function loadFiles() {
  if (!props.workspace || !props.appSlug) return;
  loading.value = true;
  try {
    const res = await listAppFilesApi(props.workspace, props.appSlug);
    files.value = res.items || [];
    totalBytes.value = res.total_bytes || 0;
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载云存储文件失败');
  } finally {
    loading.value = false;
  }
}

async function resolveAccessUrl(item: AppFileItem): Promise<string> {
  let targetPath = item.public_url || '';
  if (!item.is_public || !targetPath) {
    const res = await signAppFileApi(props.workspace, props.appSlug, item.file_path, 3600);
    targetPath = res.signed_url;
  }
  return targetPath.startsWith('http') ? targetPath : `${window.location.origin}${targetPath}`;
}

async function handleOpenFile(entry: ExplorerFileItem) {
  const item = entry.raw as AppFileItem | undefined;
  if (!item) return;

  clearPreviewUrl();
  editorTarget.value = item;
  editorContent.value = '';

  if (isExplorerImage(entry)) {
    editorOpen.value = true;
    editorLoading.value = true;
    try {
      const url = await resolveAccessUrl(item);
      const resp = await fetch(url);
      if (!resp.ok) throw new Error(`图片读取失败（${resp.status}）`);
      editorImageUrl.value = URL.createObjectURL(await resp.blob());
    } catch (err) {
      toast.error(err instanceof Error ? err.message : '预览图片失败');
      editorOpen.value = false;
    } finally {
      editorLoading.value = false;
    }
    return;
  }

  if (!isExplorerEditableText(entry)) {
    void downloadFile(item);
    return;
  }

  editorOpen.value = true;
  editorLoading.value = true;
  try {
    const res = await readAppTextFileApi(props.workspace, props.appSlug, item.file_path);
    editorContent.value = res.content || '';
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '读取文本文件失败');
    editorOpen.value = false;
  } finally {
    editorLoading.value = false;
  }
}

async function handleSaveEditor(nextContent: string) {
  if (!editorTarget.value) return;
  editorSaving.value = true;
  try {
    await saveAppTextFileApi(props.workspace, props.appSlug, {
      file_path: editorTarget.value.file_path,
      content: nextContent,
      content_type: editorTarget.value.content_type,
      is_public: editorTarget.value.is_public,
    });
    toast.success(`文件 ${editorTarget.value.file_path} 已保存`);
    editorOpen.value = false;
    await loadFiles();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存文件失败');
  } finally {
    editorSaving.value = false;
  }
}

async function handleCreateFile(fullPath: string) {
  try {
    const res = await createAppTextFileApi(props.workspace, props.appSlug, {
      file_path: fullPath,
      content_type: 'text/plain',
      is_public: false,
    });
    toast.success(`已创建文件 ${fullPath}`);
    await loadFiles();
    const created = files.value.find((f) => f.file_path === res.file.file_path) || res.file;
    void handleOpenFile({
      path: created.file_path,
      size: created.size_bytes,
      contentType: created.content_type,
      raw: created,
    });
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '创建文件失败');
  }
}

function readFileDataURL(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result || ''));
    reader.onerror = () => reject(new Error(`读取 ${file.name} 失败`));
    reader.readAsDataURL(file);
  });
}

async function handleUploadFiles(payload: { dir: string; files: File[]; entries?: DroppedFileEntry[] }) {
  const list: DroppedFileEntry[] =
    payload.entries && payload.entries.length > 0
      ? payload.entries
      : payload.files.map((file) => ({ file, relativePath: file.name }));
  let okCount = 0;
  uploadProgress.value = { active: true, label: `准备上传 ${list.length} 个文件...`, percent: 5 };
  try {
    for (let i = 0; i < list.length; i++) {
      const { file, relativePath } = list[i];
      const cleanRel = relativePath.replace(/\\/g, '/').replace(/^\/+/, '');
      const targetPath = payload.dir ? `${payload.dir}/${cleanRel}` : cleanRel;
      const basePct = Math.round((i / list.length) * 100);
      try {
        if (file.size > CHUNK_UPLOAD_THRESHOLD_BYTES) {
          const { uploadId } = await uploadFileViaTicket(props.workspace, props.appSlug, 'file', file, (p) => {
            const filePct = Math.round(((i + p.percent / 100) / list.length) * 100);
            uploadProgress.value = {
              active: true,
              label: `分片上传 (${i + 1}/${list.length}) ${cleanRel} · 分片 ${p.part}/${p.totalParts}`,
              percent: filePct,
            };
          });
          await uploadAppFileApi(props.workspace, props.appSlug, {
            file_path: targetPath,
            upload_id: uploadId,
            content_type: file.type || 'application/octet-stream',
            is_public: false,
          });
        } else {
          uploadProgress.value = {
            active: true,
            label: `上传 (${i + 1}/${list.length}) ${cleanRel}`,
            percent: Math.max(10, basePct),
          };
          const dataUrl = await readFileDataURL(file);
          await uploadAppFileApi(props.workspace, props.appSlug, {
            file_path: targetPath,
            content_base64: dataUrl,
            content_type: file.type || 'application/octet-stream',
            is_public: false,
          });
        }
        okCount += 1;
      } catch (err) {
        toast.error(err instanceof Error ? err.message : `上传 ${cleanRel} 失败`);
      }
    }
  } finally {
    uploadProgress.value = null;
  }
  if (okCount > 0) {
    toast.success(`成功上传 ${okCount} 个文件`);
    await loadFiles();
  }
}

async function handleRename(payload: { kind: 'dir' | 'file'; from: string; to: string }) {
  try {
    if (payload.kind === 'file') {
      await renameAppFileApi(props.workspace, props.appSlug, payload.from, payload.to);
    } else {
      const oldPrefix = `${payload.from}/`;
      const newPrefix = `${payload.to}/`;
      const targets = files.value.filter((f) => f.file_path.startsWith(oldPrefix));
      for (const f of targets) {
        await renameAppFileApi(
          props.workspace,
          props.appSlug,
          f.file_path,
          newPrefix + f.file_path.slice(oldPrefix.length),
        );
      }
    }
    toast.success('重命名成功');
    await loadFiles();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '重命名失败');
  }
}

async function handleDelete(payload: { kind: 'dir' | 'file'; path: string }) {
  try {
    if (payload.kind === 'file') {
      await deleteAppFileApi(props.workspace, props.appSlug, payload.path);
    } else {
      const prefix = `${payload.path}/`;
      const targets = files.value.filter((f) => f.file_path.startsWith(prefix));
      for (const f of targets) {
        await deleteAppFileApi(props.workspace, props.appSlug, f.file_path);
      }
    }
    toast.success('删除成功');
    await loadFiles();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '删除失败');
  }
}

async function toggleVisibility(item: AppFileItem) {
  try {
    await updateAppFileVisibilityApi(props.workspace, props.appSlug, item.file_path, !item.is_public);
    toast.success(item.is_public ? '已切换为私有签名访问' : '已开启免鉴权公开直链');
    await loadFiles();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '切换文件可见性失败');
  }
}

async function copyLink(item: AppFileItem) {
  try {
    const fullUrl = await resolveAccessUrl(item);
    await navigator.clipboard.writeText(fullUrl);
    toast.success(item.is_public ? '已复制公开直链地址' : '已复制 1 小时有效签名直链');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '生成访问链接失败');
  }
}

async function downloadFile(item: AppFileItem) {
  try {
    const fullUrl = await resolveAccessUrl(item);
    const a = document.createElement('a');
    a.href = fullUrl;
    a.download = item.file_path.split('/').pop() || 'download';
    a.target = '_blank';
    a.click();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '下载文件失败');
  }
}

watch(() => [props.workspace, props.appSlug], () => void loadFiles());
onMounted(() => void loadFiles());
</script>

<template>
  <div class="space-y-4">
    <!-- 顶部云存储定位与统计条 -->
    <div class="deck-card p-4 flex flex-wrap items-center justify-between gap-3">
      <div class="space-y-1.5 min-w-0">
        <div class="flex flex-wrap items-center gap-2 text-sm font-semibold">
          <HardDrive class="size-4 shrink-0" style="color: var(--accent)" />
          <span>云存储 · 文件（对象存储）</span>
          <span class="text-xs font-normal font-mono-num" style="color: var(--text-muted)">
            共 {{ files.length }} 个文件 · 已占 {{ formatBytes(totalBytes) }}
          </span>
        </div>
        <div class="text-xs" style="color: var(--text-muted)">
          用于存放业务图片、附件、素材和运行期动态读写文件（支持私有签名直链、单文件公开直链及代码 <code class="font-mono">/data/v1/files</code> 接口读写）；如需部署域名直开的网站页面，请使用「前端网页」。
        </div>
      </div>
    </div>

    <FileExplorer
      :root-label="`${appSlug} / 云存储根目录`"
      :items="explorerItems"
      :loading="loading"
      :show-refresh="true"
      :upload-progress="uploadProgress"
      extra-column-label="访问权限"
      empty-text="当前云存储目录为空，可点击右上角「上传文件」或「新建文件」添加业务文件"
      @open-file="handleOpenFile"
      @create-file="handleCreateFile"
      @upload-files="handleUploadFiles"
      @rename-entry="handleRename"
      @delete-entry="handleDelete"
      @refresh="loadFiles"
    >
      <template #extra-cell="{ item }">
        <button
          v-if="item.raw"
          type="button"
          class="inline-flex items-center gap-1 px-2 py-0.5 rounded text-[11px] border cursor-pointer"
          style="border-color: var(--border-line)"
          @click="toggleVisibility(item.raw as AppFileItem)"
        >
          <Globe v-if="(item.raw as AppFileItem).is_public" class="size-3 text-emerald-500" />
          <Lock v-else class="size-3" />
          {{ (item.raw as AppFileItem).is_public ? '公开直链' : '私有签名' }}
        </button>
      </template>

      <template #row-actions="{ item }">
        <button
          v-if="item.raw"
          type="button"
          class="deck-btn deck-btn-sm !px-2"
          :title="(item.raw as AppFileItem).is_public ? '复制公开直链' : '签发 1 小时签名直链'"
          @click="copyLink(item.raw as AppFileItem)"
        >
          <Link2 class="size-3.5" />
        </button>
        <button
          v-if="item.raw"
          type="button"
          class="deck-btn deck-btn-sm !px-2"
          title="下载原文件"
          @click="downloadFile(item.raw as AppFileItem)"
        >
          <Download class="size-3.5" />
        </button>
      </template>
    </FileExplorer>

    <CodeEditorModal
      :open="editorOpen"
      :file-path="editorTarget?.file_path || ''"
      :model-value="editorContent"
      :image-url="editorImageUrl"
      :loading="editorLoading"
      :saving="editorSaving"
      save-label="保存文件"
      @close="editorOpen = false; clearPreviewUrl()"
      @save="handleSaveEditor"
    />
  </div>
</template>
