<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue';
import { FolderArchive, Globe, RefreshCw, RotateCcw, Trash2, Upload } from 'lucide-vue-next';
import {
  activateStaticVersionApi,
  clearStaticSiteApi,
  deployStaticFilesApi,
  deployStaticZipApi,
  listStaticVersionsApi,
} from '@/api/cloud';
import type { AppItem } from '@/types/api';
import type { StaticSiteVersion } from '@/types/cloud';
import { formatBytes } from '@/types/billing';
import { useToast } from '@/composables/useToast';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';
import FileWorkbench from '@/components/app/FileWorkbench.vue';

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

// 快速写入单页 HTML 弹框
const quickOpen = ref(false);
const quickForm = reactive({
  html: '<!doctype html>\n<html lang="zh-CN">\n<head><meta charset="utf-8"><title>fndeck 静态托管</title></head>\n<body style="font-family:sans-serif;padding:2rem;">\n  <h1>前端静态网页托管已上线</h1>\n  <p>同域 /api/* 请求将自动透传至后端云函数。</p>\n</body>\n</html>',
  spa_fallback: true,
  note: '快速发布 index.html',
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

async function submitQuickHtml() {
  deploying.value = true;
  try {
    await deployStaticFilesApi(props.workspace, props.app.slug, {
      files: { 'index.html': quickForm.html },
      spa_fallback: quickForm.spa_fallback,
      note: quickForm.note.trim() || '在线发布 index.html',
    });
    quickOpen.value = false;
    toast.success('静态首页已发布并立即生效');
    await loadVersions();
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '发布静态页失败');
  } finally {
    deploying.value = false;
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
    <FileWorkbench :workspace="workspace" :app-slug="app.slug" />
    <div class="deck-card p-4 flex flex-wrap items-center justify-between gap-3">
      <div class="space-y-1">
        <div class="flex items-center gap-2 text-sm font-semibold">
          <Globe class="size-4" />
          <span>前端静态网页托管（{{ app.active_release_id > 0 ? '与云函数同域混合模式' : '纯静态直出模式 · 零容器占用' }}）</span>
        </div>
        <div class="text-xs" style="color: var(--text-muted)">
          {{
            app.active_release_id > 0
              ? '/api/* 路径无缝透传后端云函数；非 /api/* 路径优先直出静态文件，开启 SPA 回退时无扩展名路由自动回退 index.html，免跨域配置。'
              : '当前尚未发布后端版本，所有公网访问均由网关零容器直出静态文件（支持 SPA 路由回退）；后续发布代码或镜像后将自动切换为同域混合模式。'
          }}
        </div>
      </div>

      <div class="flex flex-wrap items-center gap-2">
        <button type="button" class="deck-btn deck-btn-sm deck-btn-primary" @click="zipOpen = true">
          <FolderArchive class="size-3.5" />
          上传 dist.zip 发布
        </button>
        <button type="button" class="deck-btn deck-btn-sm" @click="quickOpen = true">
          <Upload class="size-3.5" />
          快速发布 HTML
        </button>
        <button type="button" class="deck-btn deck-btn-sm" :disabled="loading" @click="loadVersions">
          <RefreshCw class="size-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
        <button
          v-if="versions.length > 0"
          type="button"
          class="deck-btn deck-btn-sm deck-btn-danger"
          @click="handleClear"
        >
          <Trash2 class="size-3.5" />
          清空
        </button>
      </div>
    </div>

    <!-- 当前生效静态版本文件清单 -->
    <div v-if="activeVersion" class="deck-card p-4 space-y-3">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2 text-xs">
          <span class="font-semibold text-sm">当前生效：v{{ activeVersion.version_no }}</span>
          <StatusBadge value="active" label="生效中" />
          <span style="color: var(--text-muted)">
            {{ activeVersion.file_count }} 个文件 · {{ formatBytes(activeVersion.total_bytes) }}
          </span>
        </div>
        <label class="flex items-center gap-2 text-xs cursor-pointer">
          <input
            type="checkbox"
            :checked="activeVersion.spa_fallback"
            @change="activateVer(activeVersion, !activeVersion.spa_fallback)"
          />
          <span>开启单页路由回退（SPA Fallback）</span>
        </label>
      </div>

      <div v-if="activeVersion.files && activeVersion.files.length > 0" class="overflow-x-auto max-h-72 overflow-y-auto">
        <table class="deck-table w-full text-xs">
          <thead>
            <tr>
              <th>静态路径</th>
              <th>MIME 类型</th>
              <th class="text-right">大小</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="f in activeVersion.files" :key="f.path">
              <td class="font-mono">{{ f.path }}</td>
              <td style="color: var(--text-muted)">{{ f.content_type }}</td>
              <td class="text-right font-mono">{{ formatBytes(f.size_bytes) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- 版本历史 -->
    <div class="deck-card p-4">
      <div class="flex items-center justify-between gap-2 mb-3">
        <h3 class="text-sm font-semibold">静态托管版本历史</h3>
        <span class="text-xs" style="color: var(--text-muted)">最多保留最近 5 个版本，超出自动清理</span>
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
        description="上传前端构建产物 zip 包或使用 MCP deploy_static 即可秒级上线。"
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

    <!-- 快速 HTML 弹框 -->
    <BaseModal :open="quickOpen" title="快速发布静态首页（index.html）" @close="quickOpen = false">
      <div class="space-y-3">
        <FormField label="index.html 源码">
          <textarea v-model="quickForm.html" rows="10" class="deck-input font-mono text-xs" />
        </FormField>
        <FormField label="发布备注">
          <input v-model="quickForm.note" type="text" class="deck-input" />
        </FormField>
      </div>
      <template #footer>
        <button type="button" class="deck-btn" @click="quickOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="deploying" @click="submitQuickHtml">
          {{ deploying ? '发布中...' : '立即发布' }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>
