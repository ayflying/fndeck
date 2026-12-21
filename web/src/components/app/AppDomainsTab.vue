<script setup lang="ts">
import { onMounted, ref, watch } from 'vue';
import { ExternalLink, Globe, Plus, RefreshCw, ShieldCheck, Trash2 } from 'lucide-vue-next';
import type { AppDomainItem, AppItem } from '@/types/api';
import {
  createAppDomainApi,
  deleteAppDomainApi,
  listAppDomainsApi,
  updateAppDomainApi,
} from '@/api/apps';
import { useToast } from '@/composables/useToast';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import CopyBlock from '@/components/ui/CopyBlock.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import ConfirmModal from '@/components/ui/ConfirmModal.vue';
import DomainTLSModal from './DomainTLSModal.vue';

const props = defineProps<{
  workspace: string;
  app: AppItem;
}>();

const toast = useToast();
const domains = ref<AppDomainItem[]>([]);
const loading = ref(false);

// 绑定或编辑 HTTPS/证书弹框
const modalOpen = ref(false);
const modalMode = ref<'create' | 'edit'>('create');
const editingDomain = ref<AppDomainItem | null>(null);
const saving = ref(false);

// 删除确认弹框
const deleteTarget = ref<AppDomainItem | null>(null);
const deleting = ref(false);

async function loadDomains() {
  loading.value = true;
  try {
    const res = await listAppDomainsApi(props.workspace, props.app.slug);
    domains.value = res.items || [];
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载自定义域名失败');
  } finally {
    loading.value = false;
  }
}

function openCreateModal() {
  modalMode.value = 'create';
  editingDomain.value = null;
  modalOpen.value = true;
}

function openEditModal(item: AppDomainItem) {
  modalMode.value = 'edit';
  editingDomain.value = item;
  modalOpen.value = true;
}

async function handleModalSubmit(payload: {
  domain: string;
  note: string;
  enable_https: boolean;
  tls_cert_pem: string;
  tls_key_pem: string;
  clear_tls_cert: boolean;
}) {
  saving.value = true;
  try {
    if (modalMode.value === 'create') {
      await createAppDomainApi(props.workspace, props.app.slug, {
        domain: payload.domain,
        note: payload.note,
        enable_https: payload.enable_https,
        tls_cert_pem: payload.tls_cert_pem || undefined,
        tls_key_pem: payload.tls_key_pem || undefined,
      });
      toast.success('自定义域名绑定成功');
    } else if (editingDomain.value) {
      await updateAppDomainApi(props.workspace, props.app.slug, editingDomain.value.id, {
        note: payload.note,
        enable_https: payload.enable_https,
        tls_cert_pem: payload.tls_cert_pem || undefined,
        tls_key_pem: payload.tls_key_pem || undefined,
        clear_tls_cert: payload.clear_tls_cert || undefined,
      });
      toast.success(`域名 ${editingDomain.value.domain} 的协议与证书配置已保存`);
    }
    modalOpen.value = false;
    await loadDomains();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存自定义域名配置失败');
  } finally {
    saving.value = false;
  }
}

async function toggleEnabled(item: AppDomainItem) {
  try {
    await updateAppDomainApi(props.workspace, props.app.slug, item.id, { enabled: !item.enabled });
    toast.success(item.enabled ? `已停用域名 ${item.domain}` : `已启用域名 ${item.domain}`);
    await loadDomains();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '更新域名状态失败');
  }
}

async function confirmDelete() {
  if (!deleteTarget.value) return;
  deleting.value = true;
  try {
    await deleteAppDomainApi(props.workspace, props.app.slug, deleteTarget.value.id);
    toast.success(`已解绑域名 ${deleteTarget.value.domain}`);
    deleteTarget.value = null;
    await loadDomains();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '解绑域名失败');
  } finally {
    deleting.value = false;
  }
}

function defaultCnameTarget(): string {
  try {
    return new URL(props.app.url).hostname;
  } catch {
    return props.app.url;
  }
}

watch(() => [props.workspace, props.app.slug], () => void loadDomains());
onMounted(() => void loadDomains());
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <!-- 默认内置泛域名与接入说明 -->
    <div class="deck-panel p-4 flex flex-wrap items-center justify-between gap-4">
      <div class="flex flex-col gap-1 min-w-0">
        <div class="flex items-center gap-2 text-sm font-semibold">
          <Globe class="w-4 h-4" style="color: var(--accent)" />
          <span>默认泛域名入口与 DNS 指向</span>
        </div>
        <p class="text-xs" style="color: var(--text-muted)">
          将自定义域名 CNAME 解析至平台入口主机（或下方默认泛域名）；可按域名独立开启 HTTPS 并上传 PEM 证书，或交由前置反向代理托管证书。
        </p>
      </div>
      <div class="flex items-center gap-2 flex-wrap">
        <CopyBlock :content="defaultCnameTarget()" inline />
        <button type="button" class="deck-btn" :disabled="loading" @click="loadDomains">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
        <button type="button" class="deck-btn deck-btn-primary" @click="openCreateModal">
          <Plus class="w-3.5 h-3.5" />
          绑定自定义域名
        </button>
      </div>
    </div>

    <!-- 自定义域名全屏表格 -->
    <div class="deck-panel overflow-hidden">
      <EmptyState
        v-if="!loading && domains.length === 0"
        title="暂未绑定自定义独立域名"
        description="除默认泛域名外，可为迷你项目绑定专属独立域名（如 api.mygame.com），并按需开启 HTTPS 与上传证书"
      >
        <button type="button" class="deck-btn deck-btn-primary" @click="openCreateModal">
          <Plus class="w-3.5 h-3.5" />
          立即绑定域名
        </button>
      </EmptyState>

      <div v-else class="deck-table-wrap">
        <table class="deck-table">
          <thead>
            <tr>
              <th>自定义域名</th>
              <th>协议与证书</th>
              <th>路由状态</th>
              <th>归属校验令牌 (TXT)</th>
              <th>备注</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="d in domains" :key="d.id">
              <td class="font-mono-num font-semibold">
                <div class="flex items-center gap-1.5">
                  <a
                    :href="d.url || `${d.enable_https ? 'https' : 'http'}://${d.domain}`"
                    target="_blank"
                    rel="noreferrer"
                    class="inline-flex items-center gap-1 hover:underline"
                    style="color: var(--accent)"
                  >
                    <span>{{ d.url || `${d.enable_https ? 'https' : 'http'}://${d.domain}` }}</span>
                    <ExternalLink class="w-3 h-3" />
                  </a>
                </div>
              </td>
              <td>
                <div class="flex flex-col gap-0.5">
                  <div class="flex items-center gap-1.5">
                    <StatusBadge
                      :value="d.enable_https ? 'enabled' : 'disabled'"
                      :label="d.enable_https ? 'HTTPS' : 'HTTP'"
                    />
                    <span
                      v-if="d.enable_https && d.has_tls_cert"
                      class="text-xs font-medium"
                      style="color: var(--ok)"
                    >
                      已配证书
                    </span>
                    <span
                      v-else-if="d.enable_https"
                      class="text-xs"
                      style="color: var(--text-muted)"
                    >
                      外部反代证书
                    </span>
                  </div>
                  <span
                    v-if="d.has_tls_cert && d.tls_cert_not_after"
                    class="text-[11px] font-mono-num"
                    style="color: var(--text-muted)"
                  >
                    到期：{{ d.tls_cert_not_after.slice(0, 10) }}
                  </span>
                </div>
              </td>
              <td>
                <StatusBadge :value="d.enabled ? 'enabled' : 'disabled'" :label="d.enabled ? '已启用' : '已停用'" />
              </td>
              <td>
                <CopyBlock :content="d.verify_token" inline />
              </td>
              <td class="text-xs" style="color: var(--text-secondary)">{{ d.note || '-' }}</td>
              <td>
                <div class="flex items-center gap-1.5">
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm"
                    title="配置 HTTPS 协议与证书"
                    @click="openEditModal(d)"
                  >
                    <ShieldCheck class="w-3.5 h-3.5" />
                    <span>HTTPS/证书</span>
                  </button>
                  <button type="button" class="deck-btn deck-btn-sm" @click="toggleEnabled(d)">
                    {{ d.enabled ? '停用' : '启用' }}
                  </button>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                    title="解绑域名"
                    @click="deleteTarget = d"
                  >
                    <Trash2 class="w-3.5 h-3.5" />
                  </button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <DomainTLSModal
      :open="modalOpen"
      :mode="modalMode"
      :domain="editingDomain"
      :saving="saving"
      @close="modalOpen = false"
      @submit="handleModalSubmit"
    />

    <ConfirmModal
      :open="!!deleteTarget"
      title="确认解绑自定义域名"
      :message="`确定解绑域名 ${deleteTarget?.domain || ''} 吗？解绑后该域名将不再转发至当前应用，已上传的证书也会同步清除。`"
      confirm-text="确认解绑"
      :loading="deleting"
      @close="deleteTarget = null"
      @confirm="confirmDelete"
    />
  </div>
</template>
