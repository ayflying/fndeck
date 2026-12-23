<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue';
import { ExternalLink, FolderArchive, Globe, Trash2 } from 'lucide-vue-next';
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
import { useToast } from '@/composables/useToast';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';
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

// 上传 zip 弹框
const zipOpen = ref(false);
const deploying = ref(false);
const zipForm = reactive({
  zip_base64: '',
  fileName: '',
  spa_fallback: true,
});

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

function handleZipSelect(ev: Event) {
  const input = ev.target as HTMLInputElement;
  const f = input.files?.[0];
  if (!f) return;
  zipForm.fileName = f.name;
  const reader = new FileReader();
  reader.onload = () => {
    zipForm.zip_base64 = String(reader.result || '');
  };
  reader.readAsDataURL(f);
}

async function submitZip() {
  if (!zipForm.zip_base64) {
    toast.error('请先选择前端构建产物 zip 压缩包');
    return;
  }
  deploying.value = true;
  try {
    await deployStaticZipApi(props.workspace, props.app.slug, {
      zip_base64: zipForm.zip_base64,
      spa_fallback: zipForm.spa_fallback,
      note: zipForm.fileName ? `上传 ${zipForm.fileName}` : '上传 dist.zip',
    });
    zipOpen.value = false;
    zipForm.zip_base64 = '';
    zipForm.fileName = '';
    toast.success('前端构建包已解压覆盖并上线');
    await loadSite();
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '部署前端 zip 失败');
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

async function handleUploadFiles(payload: { dir: string; files: File[] }) {
  const upsert: Record<string, string> = {};
  for (const file of payload.files) {
    const targetPath = payload.dir ? `${payload.dir}/${file.name}` : file.name;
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
  try {
    await patchStaticFilesApi(props.workspace, props.app.slug, {
      upsert,
      note: `上传 ${payload.files.length} 个网页文件`,
    });
    toast.success(`已上传并更新 ${payload.files.length} 个网页文件`);
    await loadSite();
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '上传网页文件失败');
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
      extra-column-label="MIME 类型"
      empty-text="网站根目录为空，点击上方「上传 dist.zip」或右上角「上传文件 / 新建文件（如 index.html）」即可上线网页"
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

    <!-- 上传 zip 弹框 -->
    <BaseModal :open="zipOpen" title="上传前端网页构建包（dist.zip）" @close="zipOpen = false">
      <div class="space-y-3">
        <FormField label="选择 zip 压缩包（支持直接打包 dist 目录，自动剥离顶层目录并覆盖当前线上网页）">
          <input type="file" accept=".zip,application/zip" class="deck-input text-xs" @change="handleZipSelect" />
        </FormField>
        <label class="flex items-center gap-2 text-xs cursor-pointer">
          <input v-model="zipForm.spa_fallback" type="checkbox" />
          <span>未命中文件时自动回退至 index.html（Vue / React 等单页应用推荐开启）</span>
        </label>
      </div>
      <template #footer>
        <button type="button" class="deck-btn" @click="zipOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="deploying" @click="submitZip">
          {{ deploying ? '解压覆盖中...' : '覆盖上线' }}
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
