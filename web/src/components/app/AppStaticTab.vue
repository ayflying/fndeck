<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue';
import { FolderArchive, Globe, RotateCcw, Trash2 } from 'lucide-vue-next';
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
import EmptyState from '@/components/ui/EmptyState.vue';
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
const versions = ref<StaticSiteVersion[]>([]);
const activeVersion = computed(() => versions.value.find((v) => v.is_active) || null);

// 上传 zip 弹框
const zipOpen = ref(false);
const deploying = ref(false);
const zipForm = reactive({
  zip_base64: '',
  fileName: '',
  spa_fallback: true,
  note: '',
});

// 黑底代码编辑 / 图片预览弹框状态
const editorOpen = ref(false);
const editorLoading = ref(false);
const editorSaving = ref(false);
const editorFilePath = ref('');
const editorContent = ref('');
const editorImageUrl = ref('');

const explorerItems = computed<ExplorerFileItem[]>(() => {
  const ver = activeVersion.value;
  if (!ver || !ver.files) return [];
  return ver.files.map((f) => ({
    path: f.path,
    size: f.size_bytes,
    updatedAt: ver.created_at,
    contentType: f.content_type,
    raw: f,
  }));
});

async function loadVersions() {
  if (!props.workspace || !props.app?.slug) return;
  loading.value = true;
  try {
    const res = await listStaticVersionsApi(props.workspace, props.app.slug);
    versions.value = res.versions || [];
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载静态托管版本失败');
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
      note: zipForm.note.trim() || `上传 ${zipForm.fileName}`,
    });
    zipOpen.value = false;
    zipForm.zip_base64 = '';
    zipForm.fileName = '';
    toast.success('静态站点 zip 包已解压发布并生效');
    await loadVersions();
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '部署静态 zip 失败');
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
    toast.success(`已保存并发布静态文件 ${editorFilePath.value}`);
    editorOpen.value = false;
    await loadVersions();
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存静态文件失败');
  } finally {
    editorSaving.value = false;
  }
}

async function handleCreateFile(fullPath: string) {
  const defaultHtml =
    fullPath.toLowerCase().endsWith('.html')
      ? '<!doctype html>\n<html lang="zh-CN">\n<head><meta charset="utf-8"><title>fndeck 静态托管</title></head>\n<body>\n  <h1>Hello fndeck</h1>\n</body>\n</html>\n'
      : '';
  try {
    await patchStaticFilesApi(props.workspace, props.app.slug, {
      upsert: { [fullPath]: defaultHtml },
      note: `新建静态文件 ${fullPath}`,
    });
    toast.success(`已新建静态文件 ${fullPath}`);
    await loadVersions();
    emit('updated');
    editorFilePath.value = fullPath;
    editorContent.value = defaultHtml;
    editorImageUrl.value = '';
    editorOpen.value = true;
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '新建静态文件失败');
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
      note: `上传 ${payload.files.length} 个静态文件`,
    });
    toast.success(`已上传并发布 ${payload.files.length} 个静态文件`);
    await loadVersions();
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '上传静态文件失败');
  }
}

async function handleRename(payload: { kind: 'dir' | 'file'; from: string; to: string }) {
  try {
    await patchStaticFilesApi(props.workspace, props.app.slug, {
      rename: [{ from: payload.from, to: payload.to }],
      note: `重命名 ${payload.from} -> ${payload.to}`,
    });
    toast.success('已重命名并发布新静态版本');
    await loadVersions();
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
    await loadVersions();
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '删除静态文件失败');
  }
}

async function activateVer(v: StaticSiteVersion, spa?: boolean) {
  try {
    await activateStaticVersionApi(props.workspace, props.app.slug, v.id, spa);
    toast.success(`已切换生效至静态版本 v${v.version_no}`);
    await loadVersions();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '切换静态版本失败');
  }
}

async function handleClear() {
  if (!window.confirm('确定清空当前应用的全部静态托管版本吗？')) return;
  try {
    await clearStaticSiteApi(props.workspace, props.app.slug);
    toast.success('已清空当前应用的静态托管站点');
    await loadVersions();
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '清空静态托管失败');
  }
}

watch(() => [props.workspace, props.app.slug], () => void loadVersions());
onMounted(() => void loadVersions());
</script>

<template>
  <div class="space-y-4">
    <!-- 顶部模式与配置条 -->
    <div class="deck-card p-4 flex flex-wrap items-center justify-between gap-3">
      <div class="space-y-1">
        <div class="flex flex-wrap items-center gap-2 text-sm font-semibold">
          <Globe class="size-4" />
          <span>前端静态网页托管（{{ app.active_release_id > 0 ? '与云函数同域混合模式' : '纯静态直出模式 · 零容器占用' }}）</span>
          <template v-if="activeVersion">
            <StatusBadge value="active" :label="`v${activeVersion.version_no} 生效中`" />
            <span class="text-xs font-normal" style="color: var(--text-muted)">
              {{ activeVersion.file_count }} 个文件 · {{ formatBytes(activeVersion.total_bytes) }}
            </span>
          </template>
        </div>
        <div class="text-xs" style="color: var(--text-muted)">
          {{
            app.active_release_id > 0
              ? '/api/* 路径无缝透传后端云函数；非 /api/* 路径优先直出静态文件，支持多级目录在线管理与黑底代码高亮编辑。'
              : '所有公网访问由网关零容器直出静态文件，支持上传 dist.zip、多级目录浏览与黑底代码在线编辑。'
          }}
        </div>
      </div>

      <div class="flex flex-wrap items-center gap-3">
        <label v-if="activeVersion" class="flex items-center gap-1.5 text-xs cursor-pointer">
          <input
            type="checkbox"
            :checked="activeVersion.spa_fallback"
            @change="activateVer(activeVersion, !activeVersion.spa_fallback)"
          />
          <span>SPA 路由回退</span>
        </label>
        <button type="button" class="deck-btn deck-btn-sm deck-btn-primary" @click="zipOpen = true">
          <FolderArchive class="size-3.5" />
          上传 dist.zip
        </button>
        <button
          v-if="versions.length > 0"
          type="button"
          class="deck-btn deck-btn-sm deck-btn-danger"
          @click="handleClear"
        >
          <Trash2 class="size-3.5" />
          清空站点
        </button>
      </div>
    </div>

    <!-- 统一多级目录静态文件管理器 -->
    <FileExplorer
      :root-label="`${app.slug} 静态托管`"
      :items="explorerItems"
      :loading="loading"
      :show-refresh="true"
      extra-column-label="MIME 类型"
      empty-text="尚未发布静态文件，点击「新建文件」「上传文件」或上方「上传 dist.zip」即可上线"
      @open-file="handleOpenFile"
      @create-file="handleCreateFile"
      @upload-files="handleUploadFiles"
      @rename-entry="handleRename"
      @delete-entry="handleDelete"
      @refresh="loadVersions"
    >
      <template #extra-cell="{ item }">
        <span class="font-mono-num text-[11px]" style="color: var(--text-muted)">
          {{ item.contentType || '-' }}
        </span>
      </template>
    </FileExplorer>

    <!-- 版本历史与一键回滚 -->
    <div class="deck-card p-4">
      <div class="flex items-center justify-between gap-2 mb-3">
        <h3 class="text-sm font-semibold">静态托管版本历史</h3>
        <span class="text-xs" style="color: var(--text-muted)">最多保留最近 5 个版本，支持随时一键回滚</span>
      </div>
      <div v-if="versions.length > 0" class="overflow-x-auto">
        <table class="deck-table w-full text-xs">
          <thead>
            <tr>
              <th>版本</th>
              <th>状态</th>
              <th>文件数</th>
              <th>总大小</th>
              <th>SPA 回退</th>
              <th>备注</th>
              <th>发布时间</th>
              <th class="text-right">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="v in versions" :key="v.id">
              <td class="font-mono font-semibold">v{{ v.version_no }}</td>
              <td>
                <StatusBadge :value="v.is_active ? 'active' : 'superseded'" :label="v.is_active ? '生效中' : '历史版本'" />
              </td>
              <td>{{ v.file_count }}</td>
              <td class="font-mono">{{ formatBytes(v.total_bytes) }}</td>
              <td>{{ v.spa_fallback ? '开启' : '关闭' }}</td>
              <td>{{ v.note || '-' }}</td>
              <td class="font-mono">{{ v.created_at }}</td>
              <td class="text-right">
                <button
                  v-if="!v.is_active"
                  type="button"
                  class="deck-btn deck-btn-sm"
                  @click="activateVer(v)"
                >
                  <RotateCcw class="size-3.5" />
                  回滚至此版本
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <EmptyState
        v-else
        title="尚未发布任何前端静态站点"
        description="上传前端构建产物 zip 包或直接通过上方文件管理器新建/上传文件即可秒级上线。"
      />
    </div>

    <!-- 上传 zip 弹框 -->
    <BaseModal :open="zipOpen" title="上传前端静态构建包（zip）" @close="zipOpen = false">
      <div class="space-y-3">
        <FormField label="选择 zip 压缩包（支持直接打包 dist 目录，自动剥离顶层目录）">
          <input type="file" accept=".zip,application/zip" class="deck-input text-xs" @change="handleZipSelect" />
        </FormField>
        <FormField label="发布备注">
          <input v-model="zipForm.note" type="text" class="deck-input" placeholder="例如：v1.0 首版上线" />
        </FormField>
        <label class="flex items-center gap-2 text-xs cursor-pointer">
          <input v-model="zipForm.spa_fallback" type="checkbox" />
          <span>未命中文件时自动回退至 index.html（单页应用推荐开启）</span>
        </label>
      </div>
      <template #footer>
        <button type="button" class="deck-btn" @click="zipOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="deploying" @click="submitZip">
          {{ deploying ? '解压发布中...' : '发布上线' }}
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
      save-label="保存并发布"
      @close="editorOpen = false"
      @save="handleSaveEditor"
    />
  </div>
</template>
