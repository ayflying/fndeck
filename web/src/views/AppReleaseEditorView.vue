<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { ArrowLeft, FolderArchive, Rocket } from 'lucide-vue-next';
import { deployCodeApi, getAppDetailApi, getAppDetailByIdApi } from '@/api/apps';
import { requestApi } from '@/api/http';
import type { DroppedFileEntry } from '@/utils/chunkedUpload';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';
import { appDetailPath } from '@/router';
import FileExplorer, {
  isExplorerImage,
  type ExplorerFileItem,
} from '@/components/ui/FileExplorer.vue';
import CodeEditorModal from '@/components/ui/CodeEditorModal.vue';
import CodeArchiveModal from '@/components/app/CodeArchiveModal.vue';

interface ReleaseWorkFile {
  path: string;
  content: string;
  binary: boolean;
  size: number;
}

const route = useRoute();
const router = useRouter();
const { currentWorkspace } = useSession();
const toast = useToast();

const routeAppId = computed(() => {
  const n = Number(route.params.id || 0);
  return Number.isInteger(n) && n > 0 ? n : 0;
});
const resolvedAppId = ref(0);
const resolvedWorkspace = ref('');
const resolvedSlug = ref('');
const resolvedRuntime = ref('');

const workspace = computed(
  () => resolvedWorkspace.value || String(route.params.workspace || route.query.workspace || currentWorkspace.value || ''),
);
const appSlug = computed(() => resolvedSlug.value || String(route.params.slug || route.query.app || ''));
const runtime = computed(() => resolvedRuntime.value || String(route.query.runtime || 'node'));

const files = ref<ReleaseWorkFile[]>([]);
const entry = ref('index.mjs');
const dependencies = ref('');
const note = ref('');
const loading = ref(false);
const publishing = ref(false);
const archiveOpen = ref(false);
const changedCount = ref(0);

// 黑底代码编辑 / 图片预览弹框状态
const editorOpen = ref(false);
const editorFilePath = ref('');
const editorContent = ref('');
const editorImageUrl = ref('');

const explorerItems = computed<ExplorerFileItem[]>(() =>
  files.value.map((f) => ({
    path: f.path,
    size: f.size,
    binary: f.binary,
    updatedAt: '待发布草稿',
    raw: f,
  })),
);

const editorWarning = computed(() =>
  editorContent.value.trim() === 'base64:'
    ? '该历史版本归档内原文件为空的 base64: 占位内容（上传时未携带有效正文），请重新填入真实源码或重新上传文件后发布。'
    : '',
);

function utf8Size(s: string): number {
  return new TextEncoder().encode(s).length;
}

function guessImageMime(path: string): string {
  const ext = path.toLowerCase().split('.').pop() || '';
  if (ext === 'png') return 'image/png';
  if (ext === 'jpg' || ext === 'jpeg') return 'image/jpeg';
  if (ext === 'webp') return 'image/webp';
  if (ext === 'gif') return 'image/gif';
  if (ext === 'svg') return 'image/svg+xml';
  return 'application/octet-stream';
}

function defaultFile() {
  if (runtime.value === 'python') {
    entry.value = 'main.py';
    const text = 'def handler(event, context):\n    return {"statusCode": 200, "body": {"ok": True}}\n';
    files.value = [{ path: entry.value, content: text, binary: false, size: utf8Size(text) }];
  } else if (runtime.value === 'bun') {
    entry.value = 'index.ts';
    const text = 'export default {\n  async fetch(request: Request): Promise<Response> {\n    return Response.json({ ok: true, runtime: "bun", url: request.url });\n  },\n};\n';
    files.value = [{ path: entry.value, content: text, binary: false, size: utf8Size(text) }];
  } else {
    entry.value = 'index.mjs';
    const text = 'export default {\n  async fetch() { return Response.json({ ok: true }); }\n};\n';
    files.value = [{ path: entry.value, content: text, binary: false, size: utf8Size(text) }];
  }
}

async function loadRelease() {
  loading.value = true;
  try {
    // 优先通过应用唯一 ID 解析所属空间、应用标识与运行时，兼容旧版 /apps/:workspace/:slug/releases/editor
    if (routeAppId.value > 0) {
      const det = await getAppDetailByIdApi(routeAppId.value);
      resolvedAppId.value = det.app.id;
      resolvedWorkspace.value = det.app.workspace_slug;
      resolvedSlug.value = det.app.slug;
      resolvedRuntime.value = det.app.runtime || 'node';
    } else if (workspace.value && appSlug.value) {
      const det = await getAppDetailApi(workspace.value, appSlug.value);
      resolvedAppId.value = det.app.id;
      resolvedWorkspace.value = det.app.workspace_slug;
      resolvedSlug.value = det.app.slug;
      resolvedRuntime.value = det.app.runtime || 'node';
      void router.replace({ path: `/apps/${det.app.id}/releases/editor`, query: route.query });
    }

    const releaseId = String(route.query.releaseId || '');
    if (!releaseId || !workspace.value || !appSlug.value) {
      defaultFile();
      return;
    }
    const res = await requestApi<{
      release?: { entry_point?: string; note?: string };
      files?: Array<{ path: string; size?: number; content: string; binary?: boolean }>;
    }>(
      `/api/v1/workspaces/${encodeURIComponent(workspace.value)}/apps/${encodeURIComponent(appSlug.value)}/releases/${encodeURIComponent(releaseId)}/files`,
    );
    const loaded = (res.files || []).map((f) => ({
      path: f.path,
      content: f.content || '',
      binary: Boolean(f.binary),
      size: typeof f.size === 'number' ? f.size : utf8Size(f.content || ''),
    }));
    files.value = loaded;
    entry.value = res.release?.entry_point || loaded.find((f) => !f.binary)?.path || entry.value;
    note.value = res.release?.note || '';
    changedCount.value = 0;
    if (!files.value.length) defaultFile();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '历史版本加载失败');
    defaultFile();
  } finally {
    loading.value = false;
  }
}

function handleOpenFile(item: ExplorerFileItem) {
  const target = files.value.find((f) => f.path === item.path);
  if (!target) return;
  if (target.binary) {
    if (isExplorerImage(item) && target.content) {
      editorFilePath.value = target.path;
      editorContent.value = '';
      editorImageUrl.value = `data:${guessImageMime(target.path)};base64,${target.content}`;
      editorOpen.value = true;
      return;
    }
    toast.error('该文件为二进制资源，暂不支持文本编辑（发布时会自动保留）');
    return;
  }
  editorFilePath.value = target.path;
  editorContent.value = target.content;
  editorImageUrl.value = '';
  editorOpen.value = true;
}

function handleSaveEditor(nextContent: string) {
  const target = files.value.find((f) => f.path === editorFilePath.value);
  if (target) {
    target.content = nextContent;
    target.size = utf8Size(nextContent);
    changedCount.value += 1;
  }
  editorOpen.value = false;
  toast.success(`已暂存修改：${editorFilePath.value}（点击右上角「发布上线」生效）`);
}

function handleCreateFile(fullPath: string) {
  const exists = files.value.find((f) => f.path === fullPath);
  if (exists) {
    handleOpenFile({ path: exists.path, size: exists.size, binary: exists.binary });
    return;
  }
  const created: ReleaseWorkFile = { path: fullPath, content: '', binary: false, size: 0 };
  files.value.push(created);
  changedCount.value += 1;
  handleOpenFile({ path: created.path, size: 0, binary: false });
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
  for (const { file, relativePath } of list) {
    const cleanRel = relativePath.replace(/\\/g, '/').replace(/^\/+/, '');
    const fullPath = payload.dir ? `${payload.dir}/${cleanRel}` : cleanRel;
    const isText =
      file.type.startsWith('text/') ||
      /json|javascript|typescript|xml|yaml|css|html|svg/.test(file.type) ||
      /\.(txt|md|json|js|jsx|mjs|cjs|ts|tsx|vue|html|htm|css|scss|less|xml|svg|yaml|yml|py|sh|sql|csv)$/i.test(file.name);
    try {
      let content = '';
      let binary = false;
      if (isText) {
        content = await file.text();
      } else {
        content = await readFileAsBase64(file);
        binary = true;
      }
      const idx = files.value.findIndex((f) => f.path === fullPath);
      const next: ReleaseWorkFile = { path: fullPath, content, binary, size: file.size };
      if (idx >= 0) files.value[idx] = next;
      else files.value.push(next);
      changedCount.value += 1;
    } catch (err) {
      toast.error(err instanceof Error ? err.message : `读取 ${cleanRel} 失败`);
    }
  }
  toast.success(`已添加 ${list.length} 个文件至工作区草稿`);
}

function handleArchiveDeployed() {
  const targetId = resolvedAppId.value || routeAppId.value;
  if (targetId > 0) {
    void router.push(appDetailPath(targetId, 'releases'));
  } else {
    void router.push('/apps');
  }
}

function handleRename(payload: { kind: 'dir' | 'file'; from: string; to: string }) {
  if (payload.kind === 'file') {
    const hit = files.value.find((f) => f.path === payload.from);
    if (hit) {
      hit.path = payload.to;
      if (entry.value === payload.from) entry.value = payload.to;
      changedCount.value += 1;
    }
    return;
  }
  const oldPrefix = `${payload.from}/`;
  const newPrefix = `${payload.to}/`;
  for (const f of files.value) {
    if (f.path.startsWith(oldPrefix)) {
      f.path = newPrefix + f.path.slice(oldPrefix.length);
    }
  }
  if (entry.value.startsWith(oldPrefix)) {
    entry.value = newPrefix + entry.value.slice(oldPrefix.length);
  }
  changedCount.value += 1;
}

function handleDelete(payload: { kind: 'dir' | 'file'; path: string }) {
  if (payload.kind === 'file') {
    files.value = files.value.filter((f) => f.path !== payload.path);
  } else {
    const prefix = `${payload.path}/`;
    files.value = files.value.filter((f) => !f.path.startsWith(prefix));
  }
  changedCount.value += 1;
}

async function publish() {
  if (!workspace.value || !appSlug.value) return toast.error('缺少工作区或应用信息');
  if (files.value.length === 0) return toast.error('工作区至少需要包含一个文件');
  const cleanEntry = entry.value.trim() || files.value.find((f) => !f.binary)?.path || files.value[0].path;
  const payload: Record<string, string> = {};
  for (const f of files.value) {
    const p = f.path.trim();
    if (!p) continue;
    payload[p] = f.binary ? `base64:${f.content}` : f.content;
  }
  publishing.value = true;
  try {
    const res = await deployCodeApi(workspace.value, appSlug.value, {
      files: payload,
      entry: cleanEntry,
      dependencies: dependencies.value.trim() || undefined,
      note: note.value.trim() || undefined,
    });
    toast.success(`v${res.release.version_no} 发布成功`);
    const targetId = resolvedAppId.value || routeAppId.value;
    if (targetId > 0) {
      void router.push(appDetailPath(targetId, 'releases'));
    } else {
      void router.push('/apps');
    }
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '发布失败');
  } finally {
    publishing.value = false;
  }
}

onMounted(() => void loadRelease());
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <!-- 顶部标题与发布按钮 -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div class="flex items-center gap-3">
        <button
          type="button"
          class="deck-btn deck-btn-sm"
          @click="(resolvedAppId || routeAppId) > 0 ? router.push(appDetailPath(resolvedAppId || routeAppId, 'releases')) : router.back()"
        >
          <ArrowLeft class="size-3.5" />
          返回
        </button>
        <div>
          <h1 class="text-lg font-semibold leading-tight">代码发版工作区</h1>
          <p class="text-xs mt-0.5" style="color: var(--text-muted)">
            {{ workspace }} / {{ appSlug }} · 多级目录文件管理，点击文件弹出黑底高亮编辑器，完成后点击「发布上线」一次提交
          </p>
        </div>
      </div>

      <div class="flex items-center gap-2">
        <span
          v-if="changedCount > 0"
          class="text-xs px-2.5 py-1 rounded border"
          style="border-color: var(--warn); background: var(--warn-soft); color: var(--warn)"
        >
          有 {{ changedCount }} 处未发布改动
        </span>
        <button
          type="button"
          class="deck-btn"
          :disabled="publishing || loading"
          @click="archiveOpen = true"
        >
          <FolderArchive class="size-3.5" />
          上传压缩包发版
        </button>
        <button
          type="button"
          class="deck-btn deck-btn-primary"
          :disabled="publishing || loading"
          @click="publish"
        >
          <Rocket class="size-3.5" />
          {{ publishing ? '发布中...' : '发布上线' }}
        </button>
      </div>
    </div>

    <!-- 发布元信息栏 -->
    <div class="deck-panel p-4 grid grid-cols-1 md:grid-cols-3 gap-3">
      <label class="text-xs flex flex-col gap-1">
        <span style="color: var(--text-muted)">入口文件</span>
        <input v-model="entry" class="deck-input font-mono-num" placeholder="如 index.mjs / server/src/index.ts" />
      </label>
      <label class="text-xs flex flex-col gap-1">
        <span style="color: var(--text-muted)">依赖清单（可选，留空自动识别根目录 package.json）</span>
        <input v-model="dependencies" class="deck-input font-mono-num" placeholder="package.json / requirements.txt" />
      </label>
      <label class="text-xs flex flex-col gap-1">
        <span style="color: var(--text-muted)">发布备注</span>
        <input v-model="note" class="deck-input" placeholder="简述本次修改内容" />
      </label>
    </div>

    <!-- 统一多级目录文件管理器 -->
    <FileExplorer
      :root-label="appSlug || '代码工作区'"
      :items="explorerItems"
      :loading="loading"
      extra-column-label="类型"
      empty-text="当前目录暂无代码文件，点击右上角「新建文件」或「上传文件」添加"
      @open-file="handleOpenFile"
      @create-file="handleCreateFile"
      @upload-files="handleUploadFiles"
      @rename-entry="handleRename"
      @delete-entry="handleDelete"
    >
      <template #extra-cell="{ item }">
        <span class="text-[11px]" style="color: var(--text-muted)">
          {{ item.binary ? '二进制资源' : '源码文件' }}
        </span>
      </template>
    </FileExplorer>

    <!-- 黑底语法高亮代码编辑 / 图片预览弹框 -->
    <CodeEditorModal
      :open="editorOpen"
      :file-path="editorFilePath"
      :model-value="editorContent"
      :image-url="editorImageUrl"
      :warning-text="editorWarning"
      save-label="暂存修改"
      @close="editorOpen = false"
      @save="handleSaveEditor"
    />

    <!-- 上传代码压缩包发版弹框（支持 .zip / .tar.gz 拖拽与大包分片） -->
    <CodeArchiveModal
      :open="archiveOpen"
      :workspace="workspace"
      :app-slug="appSlug"
      :runtime="runtime"
      @close="archiveOpen = false"
      @deployed="handleArchiveDeployed"
    />
  </div>
</template>
