<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue';
import { Download, File, FileImage, FileText, Folder, RefreshCw, Save, Search } from 'lucide-vue-next';
import { listAppFilesApi, readAppTextFileApi, saveAppTextFileApi, signAppFileApi } from '@/api/cloud';
import type { AppFileItem } from '@/types/cloud';
import { formatBytes } from '@/types/billing';
import { useToast } from '@/composables/useToast';

const props = defineProps<{ workspace: string; appSlug: string }>();
const toast = useToast();
const loading = ref(false);
const files = ref<AppFileItem[]>([]);
const filter = ref('');
const selected = ref<AppFileItem | null>(null);
const content = ref('');
const previewUrl = ref('');
const contentLoading = ref(false);
const saving = ref(false);
const dirty = ref(false);
const isImage = computed(() => !!selected.value?.content_type?.startsWith('image/'));
const isText = computed(() => {
  const type = selected.value?.content_type || '';
  return type.startsWith('text/') || /json|javascript|typescript|xml|yaml|css|html|csv|markdown/.test(type) || /\.(md|txt|json|js|ts|vue|css|html|xml|yaml|yml|csv)$/i.test(selected.value?.file_path || '');
});
function isTextItem(item: AppFileItem) {
  const type = item.content_type || '';
  return type.startsWith('text/') || /json|javascript|typescript|xml|yaml|css|html|csv|markdown/.test(type) || /\.(md|txt|json|js|ts|vue|css|html|xml|yaml|yml|csv)$/i.test(item.file_path);
}
const visibleFiles = computed(() => files.value.filter((f) => f.file_path.toLowerCase().includes(filter.value.trim().toLowerCase())));
const tree = computed(() => {
  const roots: Array<{ name: string; path: string; folder: boolean; item?: AppFileItem }> = [];
  const seen = new Set<string>();
  for (const item of visibleFiles.value) {
    const parts = item.file_path.split('/').filter(Boolean);
    let prefix = '';
    parts.forEach((part, index) => {
      prefix += `${part}/`;
      const folder = index < parts.length - 1;
      const key = folder ? prefix : item.file_path;
      if (!seen.has(key)) {
        seen.add(key);
        roots.push({ name: part, path: key, folder, item: folder ? undefined : item });
      }
    });
  }
  return roots;
});

async function loadFiles() {
  if (!props.workspace || !props.appSlug) return;
  loading.value = true;
  try { files.value = (await listAppFilesApi(props.workspace, props.appSlug)).items || []; }
  catch (err) { toast.error(err instanceof Error ? err.message : '加载云存储文件失败'); }
  finally { loading.value = false; }
}
function clearPreview() { if (previewUrl.value) URL.revokeObjectURL(previewUrl.value); previewUrl.value = ''; }
async function openFile(item: AppFileItem) {
  selected.value = item; content.value = ''; dirty.value = false; clearPreview(); contentLoading.value = true;
  try {
    const signed = item.is_public && item.public_url ? item.public_url : (await signAppFileApi(props.workspace, props.appSlug, item.file_path)).signed_url;
    const url = signed.startsWith('http') ? signed : `${window.location.origin}${signed}`;
    const response = await fetch(url);
    if (!response.ok) throw new Error(`文件读取失败（${response.status}）`);
    if (isImage.value) previewUrl.value = URL.createObjectURL(await response.blob());
    else if (isText.value) content.value = (await readAppTextFileApi(props.workspace, props.appSlug, item.file_path)).content;
  } catch (err) { toast.error(err instanceof Error ? err.message : '读取文件失败'); }
  finally { contentLoading.value = false; }
}
async function downloadFile(item = selected.value) {
  if (!item) return;
  try {
    const signed = item.is_public && item.public_url ? item.public_url : (await signAppFileApi(props.workspace, props.appSlug, item.file_path)).signed_url;
    const url = signed.startsWith('http') ? signed : `${window.location.origin}${signed}`;
    const a = document.createElement('a'); a.href = url; a.download = item.file_path.split('/').pop() || 'download'; a.target = '_blank'; a.click();
  } catch (err) { toast.error(err instanceof Error ? err.message : '下载文件失败'); }
}
async function saveText() {
  if (!selected.value || !isText.value || !dirty.value) return;
  saving.value = true;
  try { await saveAppTextFileApi(props.workspace, props.appSlug, { file_path: selected.value.file_path, content: content.value, content_type: selected.value.content_type, is_public: selected.value.is_public }); dirty.value = false; toast.success('文件已保存'); await loadFiles(); }
  catch (err) { toast.error(err instanceof Error ? err.message : '保存文件失败'); }
  finally { saving.value = false; }
}
watch(() => [props.workspace, props.appSlug], () => void loadFiles());
onMounted(() => void loadFiles());
</script>

<template>
  <div class="deck-card file-workbench">
    <div class="file-workbench-toolbar"><div class="flex items-center gap-2"><Search class="size-3.5" /><input v-model="filter" class="deck-input !w-56 text-xs" placeholder="搜索文件路径" /><span class="text-xs" style="color:var(--text-muted)">{{ files.length }} 个文件</span></div><button class="deck-btn deck-btn-sm" :disabled="loading" @click="loadFiles"><RefreshCw class="size-3.5" :class="{ 'animate-spin': loading }" />刷新</button></div>
     <div class="file-workbench-body">
       <aside class="file-tree"><button v-for="node in tree" :key="node.path" class="file-tree-row" :class="{ active: selected?.file_path === node.path }" :style="{ paddingLeft: `${8 + node.path.split('/').length * 8}px` }" :disabled="node.folder" @click="node.item && openFile(node.item)"><Folder v-if="node.folder" class="size-3.5" /><FileImage v-else-if="node.item?.content_type.startsWith('image/')" class="size-3.5" /><FileText v-else-if="node.item && isTextItem(node.item)" class="size-3.5" /><File v-else class="size-3.5" /><span class="truncate">{{ node.name }}</span></button><div v-if="!tree.length" class="p-4 text-xs" style="color:var(--text-muted)">暂无文件</div></aside>
      <section class="file-preview"><div v-if="selected" class="file-preview-head"><div class="min-w-0"><div class="font-mono text-xs truncate">{{ selected.file_path }}</div><div class="text-[11px]" style="color:var(--text-muted)">{{ selected.content_type || '未知类型' }} · {{ formatBytes(selected.size_bytes) }} · SHA256 {{ selected.sha256.slice(0, 12) }}</div></div><div class="flex gap-2"><button class="deck-btn deck-btn-sm" @click="downloadFile()"><Download class="size-3.5" />下载</button><button v-if="isText" class="deck-btn deck-btn-sm deck-btn-primary" :disabled="!dirty || saving" @click="saveText"><Save class="size-3.5" />{{ saving ? '保存中' : '保存' }}</button></div></div><div v-if="contentLoading" class="p-6 text-xs" style="color:var(--text-muted)">读取中...</div><img v-else-if="previewUrl" :src="previewUrl" class="file-image-preview" alt="文件预览" /><textarea v-else-if="isText" v-model="content" class="file-editor" spellcheck="false" @input="dirty = true" /><div v-else-if="selected" class="file-binary-info"><File class="size-8" /><strong>二进制文件</strong><span>仅显示文件信息，点击右上角下载原始文件。</span></div><div v-else class="file-binary-info"><FileText class="size-8" /><span>从左侧文件树选择文件</span></div></section>
    </div>
  </div>
</template>

<style scoped>
.file-workbench { overflow: hidden; }
.file-workbench-toolbar { display:flex; justify-content:space-between; align-items:center; gap:12px; padding:12px 14px; border-bottom:1px solid var(--border-line); }
.file-workbench-body { display:grid; grid-template-columns:minmax(190px, 27%) 1fr; min-height:430px; }
.file-tree { border-right:1px solid var(--border-line); overflow:auto; padding:6px 0; }
.file-tree-row { display:flex; align-items:center; gap:7px; width:100%; padding:7px 10px; border:0; background:transparent; color:var(--text-secondary); text-align:left; font:inherit; font-size:12px; }
.file-tree-row:hover,.file-tree-row.active { background:color-mix(in srgb, var(--accent-primary) 12%, transparent); color:var(--text-primary); }
.file-preview { min-width:0; display:flex; flex-direction:column; }
.file-preview-head { display:flex; justify-content:space-between; gap:12px; align-items:center; padding:10px 14px; border-bottom:1px solid var(--border-line); }
.file-editor { flex:1; min-height:370px; width:100%; resize:none; border:0; outline:0; padding:14px; background:var(--surface-2); color:var(--text-primary); font:12px/1.6 ui-monospace, SFMono-Regular, Menlo, monospace; }
.file-image-preview { max-width:100%; max-height:390px; margin:auto; object-fit:contain; padding:18px; }
.file-binary-info { flex:1; display:flex; flex-direction:column; justify-content:center; align-items:center; gap:8px; color:var(--text-muted); font-size:12px; }
@media (max-width: 700px) { .file-workbench-body { grid-template-columns:1fr; } .file-tree { max-height:180px; border-right:0; border-bottom:1px solid var(--border-line); } }
</style>
