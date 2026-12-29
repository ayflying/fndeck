<script setup lang="ts">
import { reactive, ref } from 'vue';
import { useRouter } from 'vue-router';
import { FolderArchive, Plus, Rocket, RotateCcw, Trash2 } from 'lucide-vue-next';
import type { AppItem, PortRouteItem, ReleaseItem } from '@/types/api';
import { deployCodeApi, deployImageApi, rollbackAppApi } from '@/api/apps';
import { useToast } from '@/composables/useToast';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';
import CodeArchiveModal from '@/components/app/CodeArchiveModal.vue';

const props = defineProps<{
  workspace: string;
  app: AppItem;
  releases: ReleaseItem[];
}>();

const emit = defineEmits<{
  (e: 'updated'): void;
}>();

const toast = useToast();
const router = useRouter();
const deployOpen = ref(false);
const archiveOpen = ref(false);
const deploying = ref(false);
const rollingBackId = ref<number | null>(null);

const codeForm = reactive({
  entry: 'index.mjs',
  code: `export default {\n  async fetch(request) {\n    return Response.json({ ok: true, time: new Date().toISOString() });\n  }\n};\n`,
  dependencies: '',
  note: '',
});
const codeFiles = ref<Array<{ path: string; content: string }>>([]);

const imageForm = reactive({
  image: '',
  port: 8080,
  portRoutes: [] as Array<{ path: string; port: number | '' }>,
  commandText: '',
  note: '',
});

function openDeployModal() {
  if (props.app.mode === 'code') {
    router.push({ name: 'app-release-editor', params: { id: props.app.id }, query: { runtime: props.app.runtime || 'node' } });
    return;
  }
  const latest =
    props.releases.find((r) => r.id === props.app.active_release_id && r.mode === 'image') ||
    props.releases.find((r) => r.mode === 'image');
  if (latest) {
    imageForm.image = latest.image_ref || '';
    imageForm.port = latest.container_port || 8080;
    imageForm.portRoutes = (latest.port_routes || []).map((item) => ({
      path: item.path,
      port: item.port,
    }));
  } else {
    imageForm.portRoutes = [];
  }
  imageForm.note = '';
  deployOpen.value = true;
}

function addPortRoute() {
  imageForm.portRoutes.push({ path: '/', port: '' });
}

function removePortRoute(index: number) {
  imageForm.portRoutes.splice(index, 1);
}

async function submitDeploy() {
  deploying.value = true;
  try {
    if (props.app.mode === 'code') {
      const defaultEntry =
        props.app.runtime === 'python' ? 'main.py' : props.app.runtime === 'bun' ? 'index.ts' : 'index.mjs';
      const entry = codeForm.entry.trim() || defaultEntry;
      const files = Object.fromEntries(
        codeFiles.value.filter((file) => file.path.trim()).map((file) => [file.path.trim(), file.content]),
      );
      files[entry] = codeForm.code;
      const res = await deployCodeApi(props.workspace, props.app.slug, {
        files,
        entry,
        dependencies: codeForm.dependencies.trim() || undefined,
        note: codeForm.note.trim() || undefined,
      });
      toast.success(`v${res.release.version_no} 发布成功${res.deps_cache_hit ? '（命中依赖缓存）' : ''}`);
    } else {
      const cmd = imageForm.commandText.trim()
        ? imageForm.commandText.trim().split(/\s+/)
        : undefined;
      const portRoutes: PortRouteItem[] = [];
      for (const row of imageForm.portRoutes) {
        const p = row.path.trim();
        const portNum = Number(row.port);
        if (!p && !row.port) continue;
        if (!p || !p.startsWith('/')) {
          toast.error(`路径路由「${p || '(空)'}」必须以 / 开头`);
          return;
        }
        if (!Number.isInteger(portNum) || portNum < 1 || portNum > 65535) {
          toast.error(`路径「${p}」的目标端口必须在 1-65535 之间`);
          return;
        }
        portRoutes.push({ path: p, port: portNum });
      }
      const res = await deployImageApi(props.workspace, props.app.slug, {
        image: imageForm.image.trim(),
        port: Number(imageForm.port) || 8080,
        port_routes: portRoutes.length > 0 ? portRoutes : undefined,
        command: cmd,
        note: imageForm.note.trim() || undefined,
      });
      toast.success(`镜像版本 v${res.release.version_no} 发布成功`);
    }
    deployOpen.value = false;
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '发布失败');
  } finally {
    deploying.value = false;
  }
}

function addCodeFile() { codeFiles.value.push({ path: `file-${codeFiles.value.length + 1}.txt`, content: '' }); }
function removeCodeFile(index: number) { if (codeFiles.value.length > 1) codeFiles.value.splice(index, 1); }

async function handleRollback(releaseId: number) {
  rollingBackId.value = releaseId;
  try {
    await rollbackAppApi(props.workspace, props.app.slug, releaseId);
    toast.success('已回滚至目标版本');
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '回滚失败');
  } finally {
    rollingBackId.value = null;
  }
}
</script>

<template>
  <div class="w-full deck-panel overflow-hidden">
    <div
      class="px-4 py-3 border-b flex items-center justify-between gap-2"
      style="border-color: var(--border-line)"
    >
      <div>
        <h2 class="text-sm font-semibold">发布版本历史</h2>
        <p class="text-xs" style="color: var(--text-muted)">
          最多保留最近 5 个版本（超出自动清理旧版本与代码包），支持一键秒级回滚
        </p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <button
          v-if="app.mode === 'code'"
          type="button"
          class="deck-btn"
          @click="archiveOpen = true"
        >
          <FolderArchive class="w-3.5 h-3.5" />
          上传压缩包发版
        </button>
        <button type="button" class="deck-btn deck-btn-primary" @click="openDeployModal">
          <Rocket class="w-3.5 h-3.5" />
          {{ app.mode === 'code' ? '在线编辑发版' : '发布新版本' }}
        </button>
      </div>
    </div>

    <EmptyState
      v-if="releases.length === 0"
      title="尚未发布过任何版本"
      description="点击右上角「发布新版本」上传代码或镜像，也可以通过 MCP 让 AI 自动发版"
    />

    <div v-else class="deck-table-wrap">
      <table class="deck-table">
        <thead>
          <tr>
            <th>版本号</th>
            <th>轨道</th>
            <th>入口 / 镜像</th>
            <th>校验摘要</th>
            <th>状态</th>
            <th>备注</th>
            <th>发布时间</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="rel in releases" :key="rel.id">
            <td class="font-mono-num font-semibold">v{{ rel.version_no }}</td>
            <td class="font-mono-num text-xs">{{ rel.mode }}</td>
            <td class="font-mono-num text-xs">
              <div>{{ rel.mode === 'code' ? rel.entry_point : `${rel.image_ref}:${rel.container_port}` }}</div>
              <div v-if="rel.mode === 'image' && rel.port_routes && rel.port_routes.length > 0" class="mt-1 flex flex-wrap gap-1">
                <span
                  v-for="(pr, idx) in rel.port_routes"
                  :key="idx"
                  class="inline-flex items-center rounded px-1.5 py-0.5 text-[11px] border"
                  style="border-color: var(--border-line); color: var(--text-secondary)"
                >
                  {{ pr.path }} → {{ pr.port }}
                </span>
              </div>
            </td>
            <td class="font-mono-num text-xs" style="color: var(--text-muted)">
              {{ rel.artifact_sha ? rel.artifact_sha.slice(0, 12) : '-' }}
            </td>
            <td>
              <StatusBadge :value="rel.id === app.active_release_id ? 'active' : rel.status" />
            </td>
            <td class="text-xs" style="color: var(--text-secondary)">{{ rel.note || '-' }}</td>
            <td class="font-mono-num text-xs" style="color: var(--text-muted)">
              {{ rel.created_at ? rel.created_at.slice(0, 19).replace('T', ' ') : '-' }}
            </td>
            <td>
              <button v-if="rel.mode === 'code'" type="button" class="deck-btn deck-btn-sm" @click="router.push({ name: 'app-release-editor', params: { id: app.id }, query: { releaseId: rel.id } })">编辑并发布</button>
              <button
                v-if="rel.id !== app.active_release_id && rel.status !== 'failed'"
                type="button"
                class="deck-btn deck-btn-sm"
                :disabled="rollingBackId === rel.id"
                @click="handleRollback(rel.id)"
              >
                <RotateCcw class="w-3 h-3" />
                {{ rollingBackId === rel.id ? '回滚中...' : '回滚到此版' }}
              </button>
              <span v-else class="text-xs" style="color: var(--text-muted)">-</span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <!-- 发版小弹框 -->
    <BaseModal
      :open="deployOpen"
      :title="app.mode === 'code' ? '热加载代码发版' : '自定义镜像发版'"
      :subtitle="`目标应用：${app.slug}（${app.pool_slug}）`"
      width="lg"
      @close="deployOpen = false"
    >
      <div v-if="app.mode === 'code'" class="flex flex-col gap-3.5">
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
          <FormField label="入口文件名" required>
            <input v-model="codeForm.entry" class="deck-input font-mono-num" placeholder="index.mjs / main.py" />
          </FormField>
          <FormField label="发布备注">
            <input v-model="codeForm.note" class="deck-input" placeholder="可选：简述本次变更" />
          </FormField>
        </div>
        <FormField
          label="源码内容（兼容 Workers / Vercel / AWS Lambda / FastAPI / Flask 标准写法）"
          required
        >
          <textarea v-model="codeForm.code" class="deck-textarea min-h-[220px]" />
        </FormField>
        <div class="space-y-2 rounded border p-3" style="border-color: var(--border-line)">
          <div class="flex items-center justify-between text-xs font-semibold"><span>其他项目文件（仅文本）</span><button type="button" class="deck-btn deck-btn-sm" @click="addCodeFile">新增文件</button></div>
          <div v-for="(file, index) in codeFiles" :key="index" class="grid grid-cols-[180px_1fr_auto] gap-2 items-start">
            <input v-model="file.path" class="deck-input font-mono-num text-xs" placeholder="src/util.js" />
            <textarea v-model="file.content" class="deck-textarea min-h-[72px] text-xs" spellcheck="false" />
            <button type="button" class="deck-btn deck-btn-sm deck-btn-danger" :disabled="codeFiles.length <= 1" @click="removeCodeFile(index)">删除</button>
          </div>
        </div>
        <FormField label="依赖清单（可选，package.json 或 requirements.txt 原文）">
          <textarea
            v-model="codeForm.dependencies"
            class="deck-textarea min-h-[72px]"
            placeholder="零依赖可留空，相同依赖自动命中节点缓存"
          />
        </FormField>
      </div>

      <div v-else class="flex flex-col gap-3.5">
        <FormField label="OCI 容器镜像地址" required>
          <input v-model="imageForm.image" class="deck-input font-mono-num" placeholder="nginx:alpine" />
        </FormField>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
          <FormField
            label="容器主端口"
            help="默认兜底端口：前端静态页面未命中，且未匹配下方路径端口映射时，所有流量转发至此端口。"
          >
            <input v-model.number="imageForm.port" type="number" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="发布备注">
            <input v-model="imageForm.note" class="deck-input" placeholder="可选" />
          </FormField>
        </div>
        <FormField
          label="多端口路径映射（可选）"
          help="仅纯 Docker 节点生效。对外仍共用单一入口，按优先级分发：前端静态页面命中优先，未命中时按最长路径前缀转发至对应容器端口（如 /api → 8081、/ws → 8082），其余流量走主端口。K3s-Knative 节点仅支持单端口。"
        >
          <div class="space-y-2 rounded border p-2.5" style="border-color: var(--border-line)">
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs" style="color: var(--text-muted)">
                {{ imageForm.portRoutes.length > 0 ? `已配置 ${imageForm.portRoutes.length} 条路径映射` : '留空则仅使用容器主端口' }}
              </span>
              <button type="button" class="deck-btn deck-btn-sm" @click="addPortRoute">
                <Plus class="w-3 h-3" />
                添加路径
              </button>
            </div>
            <div
              v-for="(row, index) in imageForm.portRoutes"
              :key="index"
              class="grid grid-cols-[1fr_110px_auto] gap-2 items-center"
            >
              <input
                v-model="row.path"
                class="deck-input font-mono-num text-xs"
                placeholder="/api 或 /ws"
              />
              <input
                v-model.number="row.port"
                type="number"
                min="1"
                max="65535"
                class="deck-input font-mono-num text-xs"
                placeholder="端口"
              />
              <button
                type="button"
                class="deck-btn deck-btn-sm deck-btn-danger"
                aria-label="删除路径映射"
                @click="removePortRoute(index)"
              >
                <Trash2 class="w-3 h-3" />
              </button>
            </div>
          </div>
        </FormField>
        <FormField label="可选启动命令覆盖（空格分隔）">
          <input v-model="imageForm.commandText" class="deck-input font-mono-num" placeholder="留空使用镜像默认 CMD" />
        </FormField>
      </div>

      <template #footer>
        <button type="button" class="deck-btn" @click="deployOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="deploying" @click="submitDeploy">
          {{ deploying ? '发布中...' : '立即发布上线' }}
        </button>
      </template>
    </BaseModal>

    <!-- 上传代码压缩包发版弹窗（支持 .zip / .tar.gz 拖拽与大包分片上传） -->
    <CodeArchiveModal
      :open="archiveOpen"
      :workspace="workspace"
      :app-slug="app.slug"
      :runtime="app.runtime"
      @close="archiveOpen = false"
      @deployed="emit('updated')"
    />
  </div>
</template>
