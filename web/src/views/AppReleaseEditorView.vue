<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { File, Plus, Trash2, Rocket, ArrowLeft } from 'lucide-vue-next';
import { deployCodeApi } from '@/api/apps';
import { requestApi } from '@/api/http';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';
import CodeMirrorEditor from '@/components/ui/CodeMirrorEditor.vue';

interface ReleaseFile { path: string; content: string }
const route = useRoute(); const router = useRouter();
const { currentWorkspace } = useSession(); const toast = useToast();
const workspace = computed(() => String(route.params.workspace || route.query.workspace || currentWorkspace.value || ''));
const appSlug = computed(() => String(route.params.slug || route.query.app || ''));
const files = ref<ReleaseFile[]>([]); const binaryFiles = ref<ReleaseFile[]>([]); const selectedPath = ref('');
const runtime = computed(() => String(route.query.runtime || 'node'));
const entry = ref('index.mjs'); const dependencies = ref(''); const note = ref('');
const loading = ref(false); const publishing = ref(false);
const selected = computed(() => files.value.find((f) => f.path === selectedPath.value) || null);
const content = computed({ get: () => selected.value?.content || '', set: (v: string) => { if (selected.value) selected.value.content = v; } });
const isLegacyEmptyBase64 = computed(() => selected.value ? selected.value.content.trim() === 'base64:' : false);

function addFile() { const path = `file-${files.value.length + 1}.txt`; files.value.push({ path, content: '' }); selectedPath.value = path; }
function removeFile(path: string) { const i = files.value.findIndex((f) => f.path === path); if (i >= 0) files.value.splice(i, 1); if (selectedPath.value === path) selectedPath.value = files.value[0]?.path || ''; }
function renameFile(file: ReleaseFile) { const next = window.prompt('文件路径', file.path); if (next?.trim() && next.trim() !== file.path) file.path = next.trim(); }
function defaultFile() {
  if (runtime.value === 'python') {
    entry.value = 'main.py';
    files.value = [{ path: entry.value, content: 'def handler(event, context):\n    return {"statusCode": 200, "body": {"ok": True}}\n' }];
  } else if (runtime.value === 'bun') {
    entry.value = 'index.ts';
    files.value = [{ path: entry.value, content: 'export default {\n  async fetch(request: Request): Promise<Response> {\n    return Response.json({ ok: true, runtime: "bun", url: request.url });\n  },\n};\n' }];
  } else {
    entry.value = 'index.mjs';
    files.value = [{ path: entry.value, content: 'export default {\n  async fetch() { return Response.json({ ok: true }); }\n};\n' }];
  }
  selectedPath.value = entry.value;
}
async function loadRelease() {
  const releaseId = String(route.query.releaseId || '');
  if (!releaseId || !workspace.value || !appSlug.value) { defaultFile(); return; }
  loading.value = true;
  try {
    const res = await requestApi<{ release?: { entry_point?: string; note?: string }; files?: Array<{ path: string; content: string; binary?: boolean }> }>(`/api/v1/workspaces/${encodeURIComponent(workspace.value)}/apps/${encodeURIComponent(appSlug.value)}/releases/${encodeURIComponent(releaseId)}/files`);
    const allFiles = res.files || [];
    files.value = allFiles.filter((file) => !file.binary).map((file) => ({ path: file.path, content: file.content }));
    // 保留原版本二进制资源，二次编辑文本重新发布时不丢失图片/字体等二进制文件
    binaryFiles.value = allFiles.filter((file) => file.binary && file.content).map((file) => ({ path: file.path, content: file.content }));
    entry.value = res.release?.entry_point || files.value[0]?.path || entry.value;
    note.value = res.release?.note || '';
    selectedPath.value = files.value.find((file) => file.path === entry.value)?.path || files.value[0]?.path || '';
    if (!files.value.length) defaultFile();
  } catch (err) { toast.error(err instanceof Error ? err.message : '历史版本加载失败'); defaultFile(); }
  finally { loading.value = false; }
}
async function publish() {
  if (!workspace.value || !appSlug.value) return toast.error('缺少工作区或应用信息');
  const cleanEntry = entry.value.trim() || files.value[0]?.path || 'index.mjs';
  const payload: Record<string, string> = {};
  for (const bf of binaryFiles.value) {
    if (bf.path.trim() && bf.content) payload[bf.path.trim()] = `base64:${bf.content}`;
  }
  for (const f of files.value) {
    if (f.path.trim()) payload[f.path.trim()] = f.content;
  }
  if (!(cleanEntry in payload)) payload[cleanEntry] = selected.value?.content || '';
  publishing.value = true;
  try { const res = await deployCodeApi(workspace.value, appSlug.value, { files: payload, entry: cleanEntry, dependencies: dependencies.value.trim() || undefined, note: note.value.trim() || undefined }); toast.success(`v${res.release.version_no} 发布成功`); router.push({ name: 'app-detail', params: { workspace: workspace.value, slug: appSlug.value }, query: { tab: 'releases' } }); }
  catch (err) { toast.error(err instanceof Error ? err.message : '发布失败'); } finally { publishing.value = false; }
}
onMounted(() => void loadRelease());
</script>

<template>
  <div class="p-4 md:p-6 space-y-4">
    <div class="flex items-center justify-between gap-3"><div><button class="deck-btn deck-btn-sm" @click="router.back()"><ArrowLeft class="size-3.5" />返回</button><h1 class="mt-3 text-xl font-semibold">代码发版工作区</h1><p class="text-xs" style="color:var(--text-muted)">{{ workspace }} / {{ appSlug }} · 本地编辑文件，发布时一次提交</p></div><button class="deck-btn deck-btn-primary" :disabled="publishing || loading" @click="publish"><Rocket class="size-3.5" />{{ publishing ? '发布中...' : '发布上线' }}</button></div>
    <div class="grid grid-cols-1 lg:grid-cols-[260px_1fr] gap-4 deck-card overflow-hidden"><aside class="border-r p-3" style="border-color:var(--border-line)"><div class="flex items-center justify-between mb-2 text-xs font-semibold"><span>文件树（{{ files.length }}）</span><button class="deck-btn deck-btn-sm" @click="addFile"><Plus class="size-3" />新建</button></div><button v-for="file in files" :key="file.path" class="file-row" :class="{active:selectedPath===file.path}" @click="selectedPath=file.path"><File class="size-3.5 shrink-0" /><span class="truncate">{{ file.path }}</span><span class="ml-auto flex gap-1"><i @click.stop="renameFile(file)">改</i><Trash2 class="size-3" @click.stop="removeFile(file.path)" /></span></button><div v-if="binaryFiles.length" class="mt-3 pt-2 border-t text-[11px]" style="border-color:var(--border-line);color:var(--text-muted)">另含 {{ binaryFiles.length }} 个二进制资源，发布时自动保留</div></aside><section class="min-w-0"><div class="grid grid-cols-1 md:grid-cols-3 gap-3 p-3 border-b" style="border-color:var(--border-line)"><label class="text-xs">入口文件<input v-model="entry" class="deck-input mt-1 font-mono-num" /></label><label class="text-xs">依赖清单<textarea v-model="dependencies" class="deck-input mt-1 min-h-9" placeholder="package.json / requirements.txt" /></label><label class="text-xs">发布备注<input v-model="note" class="deck-input mt-1" /></label></div><div v-if="selected" class="p-3"><div class="text-xs mb-2 font-mono-num">{{ selected.path }}</div><div v-if="isLegacyEmptyBase64" class="mb-2 rounded border px-3 py-2 text-xs" style="border-color:var(--warn);background:var(--warn-soft);color:var(--warn)">该历史版本归档内原文件为空的 base64: 占位内容（上传时未携带有效正文），请重新填入真实源码或重新打包上传后发布。</div><CodeMirrorEditor v-model="content" :file-name="selected.path" min-height="500px" /></div><div v-else class="p-8 text-center text-xs" style="color:var(--text-muted)">请选择文件或新建文件</div></section></div>
  </div>
</template>
<style scoped>.file-row{display:flex;align-items:center;gap:7px;width:100%;padding:8px;border:0;background:transparent;color:var(--text-secondary);font-size:12px;text-align:left}.file-row.active,.file-row:hover{background:color-mix(in srgb,var(--accent-primary) 12%,transparent);color:var(--text-primary)}.file-row i{font-style:normal;font-size:10px}.file-editor{width:100%;min-height:500px;resize:vertical;border:1px solid var(--border-line);border-radius:6px;padding:14px;background:var(--surface-2);color:var(--text-primary);font:12px/1.6 ui-monospace,SFMono-Regular,Menlo,monospace}</style>
