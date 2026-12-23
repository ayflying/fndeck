<script lang="ts">
export interface ExplorerFileItem {
  path: string;
  size: number;
  updatedAt?: string;
  contentType?: string;
  binary?: boolean;
  raw?: unknown;
}

const TEXT_EXT_RE = /\.(txt|md|markdown|json|jsonc|js|jsx|mjs|cjs|ts|tsx|vue|html|htm|css|scss|less|xml|svg|yaml|yml|py|sh|env|ini|toml|conf|sql|csv|log|gitignore|dockerfile)$/i;
const IMAGE_EXT_RE = /\.(png|jpe?g|webp|gif|svg|ico|bmp|avif)$/i;

export function isExplorerImage(item: ExplorerFileItem): boolean {
  if (item.contentType?.toLowerCase().startsWith('image/')) return true;
  return IMAGE_EXT_RE.test(item.path);
}

export function isExplorerEditableText(item: ExplorerFileItem): boolean {
  if (item.binary) return false;
  const ct = (item.contentType || '').toLowerCase();
  if (ct.startsWith('text/') || /json|javascript|typescript|xml|yaml|css|html|csv|markdown|svg/.test(ct)) {
    return true;
  }
  if (IMAGE_EXT_RE.test(item.path) && !item.path.toLowerCase().endsWith('.svg')) return false;
  if (!item.contentType && !item.binary) return true;
  return TEXT_EXT_RE.test(item.path);
}
</script>

<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import {
  ChevronRight,
  CornerLeftUp,
  Eye,
  File,
  FileCode2,
  FileImage,
  Folder,
  FolderPlus,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  Trash2,
  Upload,
} from 'lucide-vue-next';
import { formatBytes } from '@/types/billing';
import { extractDroppedEntries, type DroppedFileEntry } from '@/utils/chunkedUpload';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';

interface DirEntry {
  kind: 'dir';
  name: string;
  fullPath: string;
  childCount: number;
}

interface FileEntry {
  kind: 'file';
  name: string;
  fullPath: string;
  item: ExplorerFileItem;
}

type ListEntry = DirEntry | FileEntry;

const props = withDefaults(defineProps<{
  rootLabel: string;
  items: ExplorerFileItem[];
  loading?: boolean;
  canCreate?: boolean;
  canUpload?: boolean;
  canRename?: boolean;
  canDelete?: boolean;
  canEdit?: boolean;
  showRefresh?: boolean;
  extraColumnLabel?: string;
  emptyText?: string;
  uploadProgress?: { active: boolean; label: string; percent: number } | null;
}>(), {
  loading: false,
  canCreate: true,
  canUpload: true,
  canRename: true,
  canDelete: true,
  canEdit: true,
  showRefresh: false,
  extraColumnLabel: '',
  emptyText: '当前目录为空',
  uploadProgress: null,
});

const emit = defineEmits<{
  openFile: [item: ExplorerFileItem];
  createFile: [fullPath: string];
  uploadFiles: [payload: { dir: string; files: File[]; entries: DroppedFileEntry[] }];
  renameEntry: [payload: { kind: 'dir' | 'file'; from: string; to: string; item?: ExplorerFileItem }];
  deleteEntry: [payload: { kind: 'dir' | 'file'; path: string; item?: ExplorerFileItem }];
  refresh: [];
}>();

const currentDir = ref('');
const keyword = ref('');
const virtualDirs = ref<string[]>([]);
const uploadInputRef = ref<HTMLInputElement | null>(null);
const dragDepth = ref(0);
const isDragging = computed(() => props.canUpload && dragDepth.value > 0);

// 新建文件 / 文件夹弹框
const createModalKind = ref<'file' | 'dir' | null>(null);
const createName = ref('');

// 重命名弹框
const renameTarget = ref<ListEntry | null>(null);
const renameName = ref('');

function normalizePath(p: string): string {
  return p.replace(/\\/g, '/').replace(/^\/+|\/+$/g, '');
}

const normalizedItems = computed(() =>
  props.items
    .map((item) => ({ ...item, path: normalizePath(item.path) }))
    .filter((item) => item.path !== ''),
);

const breadcrumbs = computed(() => {
  if (!currentDir.value) return [] as Array<{ label: string; path: string }>;
  const parts = currentDir.value.split('/').filter(Boolean);
  const out: Array<{ label: string; path: string }> = [];
  parts.forEach((seg, idx) => {
    out.push({ label: seg, path: parts.slice(0, idx + 1).join('/') });
  });
  return out;
});

// 如果当前目录没有任何实际文件且也不在虚拟目录里，自动回退到最近的父级存在目录
watch(normalizedItems, () => {
  if (!currentDir.value) return;
  const prefix = `${currentDir.value}/`;
  const hasReal = normalizedItems.value.some((it) => it.path.startsWith(prefix));
  const hasVirtual = virtualDirs.value.some((d) => d === currentDir.value || d.startsWith(prefix));
  if (!hasReal && !hasVirtual) {
    const parts = currentDir.value.split('/');
    parts.pop();
    currentDir.value = parts.join('/');
  }
});

const entries = computed<ListEntry[]>(() => {
  const kw = keyword.value.trim().toLowerCase();
  // 搜索模式下扁平匹配并保留完整相对路径，方便快速定位深层文件
  if (kw) {
    return normalizedItems.value
      .filter((it) => it.path.toLowerCase().includes(kw))
      .sort((a, b) => a.path.localeCompare(b.path))
      .map((item) => ({
        kind: 'file' as const,
        name: item.path,
        fullPath: item.path,
        item,
      }));
  }

  const prefix = currentDir.value ? `${currentDir.value}/` : '';
  const dirCounts = new Map<string, number>();
  const directFiles: FileEntry[] = [];

  for (const item of normalizedItems.value) {
    if (prefix && !item.path.startsWith(prefix)) continue;
    const rel = prefix ? item.path.slice(prefix.length) : item.path;
    if (!rel) continue;
    const slashIdx = rel.indexOf('/');
    if (slashIdx >= 0) {
      const dirName = rel.slice(0, slashIdx);
      dirCounts.set(dirName, (dirCounts.get(dirName) || 0) + 1);
    } else {
      directFiles.push({
        kind: 'file',
        name: rel,
        fullPath: item.path,
        item,
      });
    }
  }

  // 合并用户刚新建的空虚拟目录
  for (const vdir of virtualDirs.value) {
    const clean = normalizePath(vdir);
    if (!clean) continue;
    if (prefix && !clean.startsWith(prefix)) continue;
    const rel = prefix ? clean.slice(prefix.length) : clean;
    if (!rel) continue;
    const dirName = rel.includes('/') ? rel.slice(0, rel.indexOf('/')) : rel;
    if (!dirCounts.has(dirName)) {
      dirCounts.set(dirName, 0);
    }
  }

  const dirs: DirEntry[] = Array.from(dirCounts.entries())
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([name, childCount]) => ({
      kind: 'dir',
      name,
      fullPath: prefix ? `${prefix}${name}` : name,
      childCount,
    }));

  directFiles.sort((a, b) => a.name.localeCompare(b.name));
  return [...dirs, ...directFiles];
});

function enterDir(dirPath: string) {
  keyword.value = '';
  currentDir.value = normalizePath(dirPath);
}

function goParent() {
  if (!currentDir.value) return;
  const parts = currentDir.value.split('/');
  parts.pop();
  currentDir.value = parts.join('/');
}

function openCreate(kind: 'file' | 'dir') {
  createName.value = '';
  createModalKind.value = kind;
}

function confirmCreate() {
  const clean = normalizePath(createName.value);
  if (!clean) return;
  const fullPath = currentDir.value ? `${currentDir.value}/${clean}` : clean;
  if (createModalKind.value === 'dir') {
    if (!virtualDirs.value.includes(fullPath)) {
      virtualDirs.value.push(fullPath);
    }
    createModalKind.value = null;
    enterDir(fullPath);
    return;
  }
  createModalKind.value = null;
  emit('createFile', fullPath);
}

function triggerUpload() {
  uploadInputRef.value?.click();
}

function handleUploadSelect(ev: Event) {
  const input = ev.target as HTMLInputElement;
  const files = Array.from(input.files || []);
  input.value = '';
  if (files.length === 0) return;
  const entries: DroppedFileEntry[] = files.map((file) => ({
    file,
    relativePath: (file as File & { webkitRelativePath?: string }).webkitRelativePath || file.name,
  }));
  emit('uploadFiles', { dir: currentDir.value, files, entries });
}

function handleDragEnter(ev: DragEvent) {
  if (!props.canUpload) return;
  if (!ev.dataTransfer?.types?.includes('Files')) return;
  ev.preventDefault();
  dragDepth.value += 1;
}

function handleDragOver(ev: DragEvent) {
  if (!props.canUpload) return;
  if (!ev.dataTransfer?.types?.includes('Files')) return;
  ev.preventDefault();
  if (ev.dataTransfer) {
    ev.dataTransfer.dropEffect = 'copy';
  }
}

function handleDragLeave(ev: DragEvent) {
  if (!props.canUpload) return;
  ev.preventDefault();
  dragDepth.value = Math.max(0, dragDepth.value - 1);
}

async function handleDrop(ev: DragEvent) {
  if (!props.canUpload) return;
  ev.preventDefault();
  dragDepth.value = 0;
  if (!ev.dataTransfer) return;
  const entries = await extractDroppedEntries(ev.dataTransfer);
  if (entries.length === 0) return;
  emit('uploadFiles', {
    dir: currentDir.value,
    files: entries.map((e) => e.file),
    entries,
  });
}

function openRename(entry: ListEntry) {
  renameTarget.value = entry;
  renameName.value = entry.kind === 'dir' ? entry.name : entry.name.split('/').pop() || entry.name;
}

function confirmRename() {
  if (!renameTarget.value) return;
  const target = renameTarget.value;
  const nextSeg = normalizePath(renameName.value);
  if (!nextSeg) return;
  const parentDir = target.fullPath.includes('/')
    ? target.fullPath.slice(0, target.fullPath.lastIndexOf('/'))
    : '';
  const nextFull = parentDir ? `${parentDir}/${nextSeg}` : nextSeg;
  renameTarget.value = null;
  if (nextFull === target.fullPath) return;
  if (target.kind === 'dir') {
    // 同步更新虚拟目录记录
    const oldPrefix = `${target.fullPath}/`;
    virtualDirs.value = virtualDirs.value.map((d) => {
      if (d === target.fullPath) return nextFull;
      if (d.startsWith(oldPrefix)) return `${nextFull}/${d.slice(oldPrefix.length)}`;
      return d;
    });
  }
  emit('renameEntry', {
    kind: target.kind,
    from: target.fullPath,
    to: nextFull,
    item: target.kind === 'file' ? target.item : undefined,
  });
}

function handleDelete(entry: ListEntry) {
  const msg =
    entry.kind === 'dir'
      ? `确定删除文件夹「${entry.fullPath}」及其下全部文件吗？`
      : `确定删除文件「${entry.fullPath}」吗？`;
  if (!window.confirm(msg)) return;
  if (entry.kind === 'dir') {
    const oldPrefix = `${entry.fullPath}/`;
    virtualDirs.value = virtualDirs.value.filter((d) => d !== entry.fullPath && !d.startsWith(oldPrefix));
  }
  emit('deleteEntry', {
    kind: entry.kind,
    path: entry.fullPath,
    item: entry.kind === 'file' ? entry.item : undefined,
  });
}

function handleNameClick(entry: ListEntry) {
  if (entry.kind === 'dir') {
    enterDir(entry.fullPath);
    return;
  }
  emit('openFile', entry.item);
}
</script>

<template>
  <div
    class="deck-panel overflow-hidden relative"
    @dragenter="handleDragEnter"
    @dragover="handleDragOver"
    @dragleave="handleDragLeave"
    @drop="handleDrop"
  >
    <!-- 拖拽上传高亮浮层 -->
    <div
      v-if="isDragging"
      class="absolute inset-0 z-20 flex flex-col items-center justify-center gap-2 border-2 border-dashed rounded-lg pointer-events-none"
      style="border-color: var(--accent); background: rgba(15, 23, 42, 0.72); color: #fff"
    >
      <Upload class="size-7" />
      <div class="text-sm font-semibold">
        松开鼠标即可上传文件或文件夹到「{{ currentDir ? currentDir : '根目录' }}」
      </div>
      <div class="text-xs opacity-85">支持多文件、嵌套文件夹拖入，大文件自动分片上传</div>
    </div>

    <!-- 顶部面包屑路径栏 + 操作按钮 -->
    <div
      class="px-4 py-3 border-b flex flex-wrap items-center justify-between gap-3"
      style="border-color: var(--border-line)"
    >
      <!-- 路径面包屑 -->
      <div class="flex flex-wrap items-center gap-1 text-xs min-w-0">
        <button
          type="button"
          class="font-semibold hover:underline cursor-pointer"
          style="color: var(--text-primary)"
          @click="enterDir('')"
        >
          {{ rootLabel }} / 根目录
        </button>
        <template v-for="bc in breadcrumbs" :key="bc.path">
          <ChevronRight class="size-3.5 shrink-0" style="color: var(--text-muted)" />
          <button
            type="button"
            class="font-mono-num hover:underline cursor-pointer"
            style="color: var(--text-primary)"
            @click="enterDir(bc.path)"
          >
            {{ bc.label }}
          </button>
        </template>
        <span class="ml-2 text-[11px]" style="color: var(--text-muted)">
          （共 {{ normalizedItems.length }} 个文件）
        </span>
      </div>

      <!-- 工具栏动作 -->
      <div class="flex flex-wrap items-center gap-2">
        <div class="relative">
          <Search class="size-3.5 absolute left-2.5 top-1/2 -translate-y-1/2" style="color: var(--text-muted)" />
          <input
            v-model="keyword"
            class="deck-input !pl-8 !py-1 !w-44 text-xs"
            placeholder="搜索文件名..."
          />
        </div>

        <input ref="uploadInputRef" type="file" multiple hidden @change="handleUploadSelect" />
        <button v-if="canUpload" type="button" class="deck-btn deck-btn-sm" @click="triggerUpload">
          <Upload class="size-3.5" />
          上传文件
        </button>
        <button v-if="canCreate" type="button" class="deck-btn deck-btn-sm" @click="openCreate('dir')">
          <FolderPlus class="size-3.5" />
          新建文件夹
        </button>
        <button v-if="canCreate" type="button" class="deck-btn deck-btn-sm deck-btn-primary" @click="openCreate('file')">
          <Plus class="size-3.5" />
          新建文件
        </button>
        <slot name="toolbar" :current-dir="currentDir" />
        <button
          v-if="showRefresh"
          type="button"
          class="deck-btn deck-btn-sm"
          :disabled="loading"
          @click="emit('refresh')"
        >
          <RefreshCw class="size-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
      </div>
    </div>

    <!-- 分片/批量上传实时进度条 -->
    <div
      v-if="uploadProgress?.active"
      class="px-4 py-2 border-b flex items-center gap-3 text-xs"
      style="border-color: var(--border-line); background: var(--bg-subtle)"
    >
      <span class="truncate flex-1 font-mono-num">{{ uploadProgress.label }}</span>
      <div class="w-40 h-1.5 rounded-full overflow-hidden shrink-0" style="background: rgba(148, 163, 184, 0.25)">
        <div
          class="h-full rounded-full transition-all duration-200"
          :style="{ width: `${Math.max(3, Math.min(100, uploadProgress.percent))}%`, background: 'var(--accent)' }"
        />
      </div>
      <span class="font-mono-num w-10 text-right shrink-0">{{ Math.round(uploadProgress.percent) }}%</span>
    </div>

    <!-- 拖拽提示轻文案 -->
    <div
      v-else-if="canUpload"
      class="px-4 py-1.5 border-b text-[11px] flex items-center justify-between gap-2"
      style="border-color: var(--border-line); color: var(--text-muted); background: var(--bg-subtle)"
    >
      <span>支持直接将本地文件或文件夹拖拽到下方列表上传，大文件自动切分分片上传</span>
    </div>

    <!-- 标准多级文件管理列表 -->
    <div class="deck-table-wrap">
      <table class="deck-table w-full text-xs">
        <thead>
          <tr>
            <th>名称</th>
            <th v-if="extraColumnLabel">{{ extraColumnLabel }}</th>
            <th class="w-28">大小</th>
            <th class="w-44">修改时间</th>
            <th class="text-right w-56">操作</th>
          </tr>
        </thead>
        <tbody>
          <!-- 返回上级目录 -->
          <tr v-if="currentDir && !keyword" class="cursor-pointer" @click="goParent">
            <td :colspan="extraColumnLabel ? 5 : 4">
              <span class="inline-flex items-center gap-2 font-mono-num" style="color: var(--accent)">
                <CornerLeftUp class="size-3.5" />
                .. 返回上级目录
              </span>
            </td>
          </tr>

          <!-- 目录与文件行 -->
          <tr v-for="entry in entries" :key="`${entry.kind}:${entry.fullPath}`">
            <td>
              <button
                type="button"
                class="inline-flex items-center gap-2 text-left hover:underline cursor-pointer max-w-full"
                style="color: var(--accent)"
                @click="handleNameClick(entry)"
              >
                <Folder v-if="entry.kind === 'dir'" class="size-4 text-amber-500 shrink-0" />
                <FileImage v-else-if="isExplorerImage(entry.item)" class="size-4 text-sky-500 shrink-0" />
                <FileCode2 v-else-if="isExplorerEditableText(entry.item)" class="size-4 text-emerald-500 shrink-0" />
                <File v-else class="size-4 shrink-0" style="color: var(--text-muted)" />
                <span class="font-mono-num truncate">{{ entry.name }}</span>
              </button>
            </td>

            <td v-if="extraColumnLabel">
              <slot v-if="entry.kind === 'file'" name="extra-cell" :item="entry.item" />
              <span v-else style="color: var(--text-muted)">文件夹</span>
            </td>

            <td class="font-mono-num" style="color: var(--text-secondary)">
              {{ entry.kind === 'dir' ? `${entry.childCount} 项` : formatBytes(entry.item.size) }}
            </td>

            <td class="font-mono-num" style="color: var(--text-muted)">
              {{ entry.kind === 'dir' ? '-' : entry.item.updatedAt || '-' }}
            </td>

            <td class="text-right">
              <div class="inline-flex items-center justify-end gap-1.5">
                <template v-if="entry.kind === 'dir'">
                  <button type="button" class="deck-btn deck-btn-sm" @click="enterDir(entry.fullPath)">
                    打开
                  </button>
                  <button
                    v-if="canRename"
                    type="button"
                    class="deck-btn deck-btn-sm !px-2"
                    title="重命名文件夹"
                    @click="openRename(entry)"
                  >
                    <Pencil class="size-3.5" />
                  </button>
                  <button
                    v-if="canDelete"
                    type="button"
                    class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                    title="删除文件夹"
                    @click="handleDelete(entry)"
                  >
                    <Trash2 class="size-3.5" />
                  </button>
                </template>
                <template v-else>
                  <button
                    v-if="canEdit && (isExplorerEditableText(entry.item) || isExplorerImage(entry.item))"
                    type="button"
                    class="deck-btn deck-btn-sm"
                    @click="emit('openFile', entry.item)"
                  >
                    <Eye v-if="isExplorerImage(entry.item)" class="size-3.5" />
                    <Pencil v-else class="size-3.5" />
                    {{ isExplorerImage(entry.item) ? '预览' : '编辑' }}
                  </button>
                  <slot name="row-actions" :item="entry.item" />
                  <button
                    v-if="canRename"
                    type="button"
                    class="deck-btn deck-btn-sm !px-2"
                    title="重命名"
                    @click="openRename(entry)"
                  >
                    <Pencil class="size-3.5" />
                  </button>
                  <button
                    v-if="canDelete"
                    type="button"
                    class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                    title="删除"
                    @click="handleDelete(entry)"
                  >
                    <Trash2 class="size-3.5" />
                  </button>
                </template>
              </div>
            </td>
          </tr>

          <!-- 空目录占位 -->
          <tr v-if="!loading && entries.length === 0">
            <td :colspan="extraColumnLabel ? 5 : 4" class="py-10 text-center text-xs" style="color: var(--text-muted)">
              {{ keyword ? `未找到包含「${keyword}」的文件` : emptyText }}
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <!-- 新建文件 / 文件夹弹框 -->
    <BaseModal
      :open="!!createModalKind"
      :title="createModalKind === 'dir' ? '新建文件夹' : '新建文件'"
      :subtitle="currentDir ? `所在目录：/${currentDir}` : '所在目录：根目录'"
      width="sm"
      @close="createModalKind = null"
    >
      <FormField :label="createModalKind === 'dir' ? '文件夹名称' : '文件名称（支持多级路径如 src/util.ts）'" required>
        <input
          v-model="createName"
          class="deck-input font-mono-num"
          :placeholder="createModalKind === 'dir' ? '例如 assets' : '例如 index.ts'"
          @keyup.enter="confirmCreate"
        />
      </FormField>
      <template #footer>
        <button type="button" class="deck-btn" @click="createModalKind = null">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" @click="confirmCreate">确定</button>
      </template>
    </BaseModal>

    <!-- 重命名弹框 -->
    <BaseModal
      :open="!!renameTarget"
      :title="renameTarget?.kind === 'dir' ? '重命名文件夹' : '重命名文件'"
      :subtitle="renameTarget ? `原路径：${renameTarget.fullPath}` : ''"
      width="sm"
      @close="renameTarget = null"
    >
      <FormField label="新名称" required>
        <input
          v-model="renameName"
          class="deck-input font-mono-num"
          @keyup.enter="confirmRename"
        />
      </FormField>
      <template #footer>
        <button type="button" class="deck-btn" @click="renameTarget = null">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" @click="confirmRename">确认修改</button>
      </template>
    </BaseModal>
  </div>
</template>
