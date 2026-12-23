<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue';
import { ExternalLink, FolderArchive, Globe, Trash2, Upload } from 'lucide-vue-next';
import {
  activateStaticVersionApi,
  clearStaticSiteApi,
  deployStaticZipApi,
  listStaticVersionsApi,
  patchStaticFilesApi,
  readStaticFileApi,
} from '@/api/cloud';
import type { AppItem } from '@/types/api';
import type { StaticSiteVersion } from '@/types/cloud';
import { formatBytes } from '@/types/billing';
import { CHUNK_UPLOAD_THRESHOLD_BYTES, uploadFileViaTicket, type DroppedFileEntry } from '@/utils/chunkedUpload';
import { useToast } from '@/composables/useToast';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import FileExplorer, {
  isExplorerEditableText,
  isExplorerImage,
  type ExplorerFileItem,
} from '@/components/ui/FileExplorer.vue';
import CodeEditorModal from '@/components/ui/CodeEditorModal.vue';

const props = defineProps<{
  workspace: string;
  app: AppItem;
}>();

const emit = defineEmits<{
  updated: [];
}>();

const toast = useToast();
const loading = ref(false);
const activeSite = ref<StaticSiteVersion | null>(null);

// 上传压缩包弹框（支持 .zip / .tar.gz 拖拽与大包自动分片上传）
const zipOpen = ref(false);
const deploying = ref(false);
const zipDragOver = ref(false);
const zipFileInputRef = ref<HTMLInputElement | null>(null);
const zipFile = ref<File | null>(null);
const zipProgressLabel = ref('');
const zipProgressPercent = ref(0);
const zipForm = reactive({
  spa_fallback: true,
});
const uploadProgress = ref<{ active: boolean; label: string; percent: number } | null>(null);

// 黑底代码编辑 / 图片预览弹框状态
const editorOpen = ref(false);
const editorLoading = ref(false);
const editorSaving = ref(false);
const editorFilePath = ref('');
const editorContent = ref('');
const editorImageUrl = ref('');

const explorerItems = computed<ExplorerFileItem[]>(() => {
  const site = activeSite.value;
  if (!site || !site.files) return [];
  return site.files.map((f) => ({
    path: f.path,
    size: f.size_bytes,
    updatedAt: site.created_at,
    contentType: f.content_type,
    raw: f,
  }));
});

async function loadSite() {
  if (!props.workspace || !props.app?.slug) return;
  loading.value = true;
  try {
    const res = await listStaticVersionsApi(props.workspace, props.app.slug);
    const list = res.versions || [];
    activeSite.value = list.find((v) => v.is_active) || list[0] || null;
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载前端网页目录失败');
  } finally {
    loading.value = false;
  }
}

function pickZipFile(f: File | undefined) {
  if (!f) return;
  const lower = f.name.toLowerCase();
  if (!lower.endsWith('.zip') && !lower.endsWith('.tar.gz') && !lower.endsWith('.tgz')) {
    toast.error('仅支持 .zip 或 .tar.gz / .tgz 前端构建压缩包');
    return;
  }
  zipFile.value = f;
}

function handleZipSelect(ev: Event) {
  const input = ev.target as HTMLInputElement;
  pickZipFile(input.files?.[0]);
  input.value = '';
}

function handleZipDrop(ev: DragEvent) {
  ev.preventDefault();
  zipDragOver.value = false;
  pickZipFile(ev.dataTransfer?.files?.[0]);
}

async function submitZip() {
  if (!zipFile.value) {
    toast.error('请先选择或拖入前端构建产物压缩包（.zip / .tar.gz）');
    return;
  }
  deploying.value = true;
  zipProgressPercent.value = 5;
  zipProgressLabel.value = `准备上传 ${zipFile.value.name}...`;
  try {
    const { uploadId } = await uploadFileViaTicket(
      props.workspace,
      props.app.slug,
      'static',
      zipFile.value,
      (p) => {
        zipProgressPercent.value = Math.round(p.percent * 0.88);
        zipProgressLabel.value =
          p.totalParts > 1
            ? `分片上传中 ${p.part}/${p.totalParts}（${p.percent}%）`
            : `上传压缩包中（${p.percent}%）`;
      },
    );
    zipProgressPercent.value = 94;
    zipProgressLabel.value = '正在解压构建包并更新线上目录...';
    await deployStaticZipApi(props.workspace, props.app.slug, {
      upload_id: uploadId,
      spa_fallback: zipForm.spa_fallback,
      note: `上传 ${zipFile.value.name}`,
    });
    zipOpen.value = false;
    zipFile.value = null;
    zipProgressLabel.value = '';
    zipProgressPercent.value = 0;
    toast.success('前端构建包已解压覆盖并上线');
    await loadSite();
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '部署前端压缩包失败');
  } finally {
    deploying.value = false;
  }
}

async function handleOpenFile(entry: ExplorerFileItem) {
  if (!isExplorerEditableText(entry) && !isExplorerImage(entry)) {
    toast.error('该文件为二进制产物，不支持在线文本编辑');
    return;
  }
  editorFilePath.value = entry.path;
  editorContent.value = '';
  editorImageUrl.value = '';
  editorOpen.value = true;
  editorLoading.value = true;
  try {
    const res = await readStaticFileApi(props.workspace, props.app.slug, entry.path);
    if (res.file.binary || isExplorerImage(entry)) {
      if (res.file.binary) {
        editorImageUrl.value = `data:${res.file.content_type || 'application/octet-stream'};base64,${res.file.content}`;
      } else if (entry.path.toLowerCase().endsWith('.svg')) {
        // SVG 文本既支持直接黑底源码编辑
        editorContent.value = res.file.content;
      } else {
        editorImageUrl.value = `data:${res.file.content_type || 'image/png'};base64,${btoa(res.file.content)}`;
      }
    } else {
      editorContent.value = res.file.content;
    }
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '读取静态文件失败');
    editorOpen.value = false;
  } finally {
    editorLoading.value = false;
  }
}

async function handleSaveEditor(nextContent: string) {
  if (!editorFilePath.value) return;
  editorSaving.value = true;
  try {
    await patchStaticFilesApi(props.workspace, props.app.slug, {
      upsert: { [editorFilePath.value]: nextContent },
      note: `在线编辑 ${editorFilePath.value}`,
    });
    toast.success(`已保存并更新网页文件 ${editorFilePath.value}`);
    editorOpen.value = false;
    await loadSite();
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存网页文件失败');
  } finally {
    editorSaving.value = false;
  }
}

async function handleCreateFile(fullPath: string) {
  const defaultHtml =
    fullPath.toLowerCase().endsWith('.html')
      ? '<!doctype html>\n<html lang="zh-CN">\n<head><meta charset="utf-8"><title>fndeck 前端网页</title></head>\n<body>\n  <h1>Hello fndeck</h1>\n</body>\n</html>\n'
      : '';
  try {
    await patchStaticFilesApi(props.workspace, props.app.slug, {
      upsert: { [fullPath]: defaultHtml },
      note: `新建文件 ${fullPath}`,
    });
    toast.success(`已新建网页文件 ${fullPath}`);
    await loadSite();
    emit('updated');
    editorFilePath.value = fullPath;
    editorContent.value = defaultHtml;
    editorImageUrl.value = '';
    editorOpen.value = true;
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '新建网页文件失败');
  }
}

function readFileAsBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const str = String(reader.result || '');
      const idx = str.indexOf(',');
      resolve(idx >= 0 ? str.slice(idx + 1) : str);
    };
    reader.onerror = () => reject(new Error(`读取 ${file.name} 失败`));
    reader.readAsDataURL(file);
  });
}

async function handleUploadFiles(payload: { dir: string; files: File[]; entries?: DroppedFileEntry[] }) {
  const list: DroppedFileEntry[] =
    payload.entries && payload.entries.length > 0
      ? payload.entries
      : payload.files.map((file) => ({ file, relativePath: file.name }));
  const upsert: Record<string, string> = {};
  const upsertUploads: Record<string, string> = {};
  uploadProgress.value = { active: true, label: `准备上传 ${list.length} 个网页文件...`, percent: 5 };
  try {
    for (let i = 0; i < list.length; i++) {
      const { file, relativePath } = list[i];
      const cleanRel = relativePath.replace(/\\/g, '/').replace(/^\/+/, '');
      const targetPath = payload.dir ? `${payload.dir}/${cleanRel}` : cleanRel;
      if (file.size > CHUNK_UPLOAD_THRESHOLD_BYTES) {
        const { uploadId } = await uploadFileViaTicket(props.workspace, props.app.slug, 'file', file, (p) => {
          const pct = Math.round(((i + p.percent / 100) / list.length) * 90);
          uploadProgress.value = {
            active: true,
            label: `分片上传 (${i + 1}/${list.length}) ${cleanRel} · 分片 ${p.part}/${p.totalParts}`,
            percent: pct,
          };
        });
        upsertUploads[targetPath] = uploadId;
      } else {
        uploadProgress.value = {
          active: true,
          label: `读取 (${i + 1}/${list.length}) ${cleanRel}`,
          percent: Math.max(10, Math.round(((i + 0.5) / list.length) * 90)),
        };
        const isText =
          file.type.startsWith('text/') ||
          /json|javascript|typescript|xml|yaml|css|html|svg/.test(file.type) ||
          /\.(txt|md|json|js|jsx|mjs|cjs|ts|tsx|vue|html|htm|css|scss|less|xml|svg|yaml|yml)$/i.test(file.name);
        if (isText) {
          upsert[targetPath] = await file.text();
        } else {
          upsert[targetPath] = `base64:${await readFileAsBase64(file)}`;
        }
      }
    }
    uploadProgress.value = { active: true, label: '正在更新线上网页目录...', percent: 95 };
    await patchStaticFilesApi(props.workspace, props.app.slug, {
      upsert: Object.keys(upsert).length > 0 ? upsert : undefined,
      upsert_uploads: Object.keys(upsertUploads).length > 0 ? upsertUploads : undefined,
      note: `上传 ${list.length} 个网页文件`,
    });
    toast.success(`已上传并更新 ${list.length} 个网页文件`);
    await loadSite();
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '上传网页文件失败');
  } finally {
    uploadProgress.value = null;
  }
}

async function handleRename(payload: { kind: 'dir' | 'file'; from: string; to: string }) {
  try {
    await patchStaticFilesApi(props.workspace, props.app.slug, {
      rename: [{ from: payload.from, to: payload.to }],
      note: `重命名 ${payload.from} -> ${payload.to}`,
    });
    toast.success('已重命名并更新网页目录');
    await loadSite();
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '重命名失败');
  }
}

async function handleDelete(payload: { kind: 'dir' | 'file'; path: string }) {
  try {
    await patchStaticFilesApi(props.workspace, props.app.slug, {
      delete: [payload.path],
      note: `删除 ${payload.path}`,
    });
    toast.success(`已删除 ${payload.path}`);
    await loadSite();
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '删除网页文件失败');
  }
}

async function toggleSpaFallback(nextSpa: boolean) {
  const site = activeSite.value;
  if (!site) return;
  try {
    await activateStaticVersionApi(props.workspace, props.app.slug, site.id, nextSpa);
    toast.success(nextSpa ? '已开启 SPA 路由回退（未命中路由自动返回 index.html）' : '已关闭 SPA 路由回退');
    await loadSite();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '更新 SPA 回退配置失败');
  }
}

async function handleClear() {
  if (!window.confirm('确定清空当前应用的全部前端网页文件吗？清空后将释放存储占用。')) return;
  try {
    await clearStaticSiteApi(props.workspace, props.app.slug);
    toast.success('已清空当前应用的前端网页目录');
    await loadSite();
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '清空前端网页失败');
  }
}

watch(() => [props.workspace, props.app.slug], () => void loadSite());
onMounted(() => void loadSite());
</script>

<template>
  <div class="space-y-4">
    <!-- 顶部前端网页定位与快捷操作条 -->
    <div class="deck-card p-4 flex flex-wrap items-center justify-between gap-3">
      <div class="space-y-1.5 min-w-0">
        <div class="flex flex-wrap items-center gap-2 text-sm font-semibold">
          <Globe class="size-4 shrink-0" style="color: var(--accent)" />
          <span>前端网页（静态托管）</span>
          <span
            class="px-2 py-0.5 rounded text-[11px] font-medium"
            style="background: var(--bg-soft); color: var(--text-secondary)"
          >
            {{ app.active_release_id > 0 ? '与云函数同域混合' : '纯静态直出 · 零容器' }}
          </span>
          <template v-if="activeSite">
            <StatusBadge value="active" label="已上线" />
            <span class="text-xs font-normal font-mono-num" style="color: var(--text-muted)">
              {{ activeSite.file_count }} 个文件 · {{ formatBytes(activeSite.total_bytes) }}
            </span>
          </template>
        </div>
        <div class="flex flex-wrap items-center gap-2 text-xs" style="color: var(--text-muted)">
          <span>
            {{
              app.active_release_id > 0
                ? '存放前端网站产物（index.html / dist.zip），直接通过应用域名打开网页，/api/* 自动透传后端云函数；业务图片与私有附件请放到「云存储 · 文件」。'
                : '存放前端网站产物（index.html / dist.zip），全部文件公开可访问，直接通过应用域名打开网页；业务图片与私有附件请放到「云存储 · 文件」。'
            }}
          </span>
        </div>
        <div v-if="app.url" class="flex items-center gap-1.5 text-xs">
          <span style="color: var(--text-muted)">网站入口：</span>
          <a
            :href="app.url"
            target="_blank"
            rel="noopener noreferrer"
            class="inline-flex items-center gap-1 font-mono hover:underline"
            style="color: var(--accent)"
          >
            {{ app.url }}
            <ExternalLink class="size-3" />
          </a>
        </div>
      </div>

      <div class="flex flex-wrap items-center gap-3">
        <label v-if="activeSite" class="flex items-center gap-1.5 text-xs cursor-pointer">
          <input
            type="checkbox"
            :checked="activeSite.spa_fallback"
            @change="toggleSpaFallback(!activeSite.spa_fallback)"
          />
          <span>SPA 路由回退</span>
        </label>
        <button type="button" class="deck-btn deck-btn-sm deck-btn-primary" @click="zipOpen = true">
          <FolderArchive class="size-3.5" />
          上传 dist.zip
        </button>
        <button
          v-if="activeSite"
          type="button"
          class="deck-btn deck-btn-sm deck-btn-danger"
          @click="handleClear"
        >
          <Trash2 class="size-3.5" />
          清空网页
        </button>
      </div>
    </div>

    <!-- 统一多级目录前端网页文件管理器（实时单目录，不保留历史版本） -->
    <FileExplorer
      :root-label="`${app.slug} / 网站根目录`"
      :items="explorerItems"
      :loading="loading"
      :show-refresh="true"
      :upload-progress="uploadProgress"
      extra-column-label="MIME 类型"
      empty-text="网站根目录为空，可拖拽本地文件/文件夹到此处，或点击上方「上传 dist.zip」即可上线网页"
      @open-file="handleOpenFile"
      @create-file="handleCreateFile"
      @upload-files="handleUploadFiles"
      @rename-entry="handleRename"
      @delete-entry="handleDelete"
      @refresh="loadSite"
    >
      <template #extra-cell="{ item }">
        <span class="font-mono-num text-[11px]" style="color: var(--text-muted)">
          {{ item.contentType || '-' }}
        </span>
      </template>
    </FileExplorer>

    <!-- 上传前端构建压缩包弹框（支持拖拽与自动分片上传） -->
    <BaseModal :open="zipOpen" title="上传前端网页构建包（.zip / .tar.gz）" @close="!deploying && (zipOpen = false)">
      <div class="space-y-3.5">
        <div
          class="rounded-lg border-2 border-dashed p-5 text-center cursor-pointer transition-colors"
          :style="
            zipDragOver
              ? { borderColor: 'var(--accent)', background: 'var(--accent-soft)' }
              : { borderColor: 'var(--border-line)', background: 'var(--bg-subtle)' }
          "
          @click="zipFileInputRef?.click()"
          @dragenter.prevent="zipDragOver = true"
          @dragover.prevent="zipDragOver = true"
          @dragleave.prevent="zipDragOver = false"
          @drop="handleZipDrop"
        >
          <input
            ref="zipFileInputRef"
            type="file"
            accept=".zip,.tar.gz,.tgz,application/zip,application/gzip"
            hidden
            @change="handleZipSelect"
          />
          <div class="flex flex-col items-center gap-1.5">
            <FolderArchive v-if="zipFile" class="size-6" style="color: var(--accent)" />
            <Upload v-else class="size-6" style="color: var(--text-muted)" />
            <div v-if="zipFile" class="text-xs font-semibold font-mono-num">
              {{ zipFile.name }}（{{ formatBytes(zipFile.size) }}）
            </div>
            <div v-else class="text-xs font-medium">
              拖拽 dist.zip / .tar.gz 构建包到此处，或点击选择文件
            </div>
            <div class="text-[11px]" style="color: var(--text-muted)">
              自动剥离单层 dist 顶层目录并覆盖线上网页，大包自动分片上传（最大 64 MB）
            </div>
          </div>
        </div>
        <label class="flex items-center gap-2 text-xs cursor-pointer">
          <input v-model="zipForm.spa_fallback" type="checkbox" />
          <span>未命中文件时自动回退至 index.html（Vue / React 等单页应用推荐开启）</span>
        </label>
        <div v-if="deploying" class="space-y-1.5 text-xs">
          <div class="flex items-center justify-between gap-2">
            <span class="truncate">{{ zipProgressLabel }}</span>
            <span class="font-mono-num shrink-0">{{ zipProgressPercent }}%</span>
          </div>
          <div class="w-full h-1.5 rounded-full overflow-hidden" style="background: rgba(148, 163, 184, 0.25)">
            <div
              class="h-full rounded-full transition-all duration-200"
              :style="{ width: `${Math.max(5, zipProgressPercent)}%`, background: 'var(--accent)' }"
            />
          </div>
        </div>
      </div>
      <template #footer>
        <button type="button" class="deck-btn" :disabled="deploying" @click="zipOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="deploying || !zipFile" @click="submitZip">
          {{ deploying ? '上传覆盖中...' : '覆盖上线' }}
        </button>
      </template>
    </BaseModal>

    <!-- 黑底代码高亮编辑 / 图片预览弹框 -->
    <CodeEditorModal
      :open="editorOpen"
      :file-path="editorFilePath"
      :model-value="editorContent"
      :image-url="editorImageUrl"
      :loading="editorLoading"
      :saving="editorSaving"
      save-label="保存并上线"
      @close="editorOpen = false"
      @save="handleSaveEditor"
    />
  </div>
</template>
