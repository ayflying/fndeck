<script setup lang="ts">
import { onMounted, reactive, ref, watch } from 'vue';
import { Globe, Plus, RefreshCw, Trash2 } from 'lucide-vue-next';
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
import BaseModal from '@/components/ui/BaseModal.vue';
import ConfirmModal from '@/components/ui/ConfirmModal.vue';
import FormField from '@/components/ui/FormField.vue';

const props = defineProps<{
  workspace: string;
  app: AppItem;
}>();

const toast = useToast();
const domains = ref<AppDomainItem[]>([]);
const loading = ref(false);

// 绑定新域名小弹框
const createOpen = ref(false);
const saving = ref(false);
const form = reactive({ domain: '', note: '' });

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

async function handleCreate() {
  saving.value = true;
  try {
    await createAppDomainApi(props.workspace, props.app.slug, form.domain.trim(), form.note.trim());
    toast.success('自定义域名绑定成功');
    createOpen.value = false;
    form.domain = '';
    form.note = '';
    await loadDomains();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '绑定域名失败');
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
          将您的自定义域名 CNAME 解析至平台入口主机（或直接 CNAME 至下方默认泛域名），并在前置 Nginx / Caddy 配置对应证书后即可直达本应用。
        </p>
      </div>
      <div class="flex items-center gap-2 flex-wrap">
        <CopyBlock :content="defaultCnameTarget()" inline />
        <button type="button" class="deck-btn" :disabled="loading" @click="loadDomains">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
        <button type="button" class="deck-btn deck-btn-primary" @click="createOpen = true">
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
        description="除默认泛域名外，可为迷你项目绑定专属独立域名（如 api.mygame.com）"
      >
        <button type="button" class="deck-btn deck-btn-primary" @click="createOpen = true">
          <Plus class="w-3.5 h-3.5" />
          立即绑定域名
        </button>
      </EmptyState>

      <div v-else class="deck-table-wrap">
        <table class="deck-table">
          <thead>
            <tr>
              <th>自定义域名</th>
              <th>路由状态</th>
              <th>归属校验令牌 (TXT)</th>
              <th>备注</th>
              <th>绑定时间</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="d in domains" :key="d.id">
              <td class="font-mono-num font-semibold">
                <CopyBlock :content="d.domain" inline />
              </td>
              <td>
                <StatusBadge :value="d.enabled ? 'enabled' : 'disabled'" :label="d.enabled ? '已启用' : '已停用'" />
              </td>
              <td>
                <CopyBlock :content="d.verify_token" inline />
              </td>
              <td class="text-xs" style="color: var(--text-secondary)">{{ d.note || '-' }}</td>
              <td class="font-mono-num text-xs" style="color: var(--text-muted)">
                {{ d.created_at ? d.created_at.slice(0, 19).replace('T', ' ') : '-' }}
              </td>
              <td>
                <div class="flex items-center gap-2">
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

    <!-- 绑定域名小弹框 -->
    <BaseModal
      :open="createOpen"
      title="绑定自定义独立域名"
      subtitle="保存后网关立即按 Host 精准路由至当前应用（仍保留 QPS 限流与访问控制策略）"
      width="sm"
      @close="createOpen = false"
    >
      <div class="flex flex-col gap-3.5">
        <FormField label="完整域名" required hint="无需带 http:// 或端口，例如 api.mygame.com">
          <input v-model="form.domain" class="deck-input font-mono-num" placeholder="api.example.com" />
        </FormField>
        <FormField label="备注说明">
          <input v-model="form.note" class="deck-input" placeholder="如：生产正式 API 域名" />
        </FormField>
      </div>
      <template #footer>
        <button type="button" class="deck-btn" @click="createOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="saving" @click="handleCreate">
          {{ saving ? '绑定中...' : '确认绑定' }}
        </button>
      </template>
    </BaseModal>

    <ConfirmModal
      :open="!!deleteTarget"
      title="确认解绑自定义域名"
      :message="`确定解绑域名 ${deleteTarget?.domain || ''} 吗？解绑后该域名将不再转发至当前应用。`"
      confirm-text="确认解绑"
      :loading="deleting"
      @close="deleteTarget = null"
      @confirm="confirmDelete"
    />
  </div>
</template>
