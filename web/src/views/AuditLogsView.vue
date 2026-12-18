<script setup lang="ts">
import { onMounted, ref } from 'vue';
import { RefreshCw, Search } from 'lucide-vue-next';
import type { AuditLogItem } from '@/types/api';
import { listAuditLogsApi } from '@/api/admin';
import { useToast } from '@/composables/useToast';
import PageHeader from '@/components/ui/PageHeader.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import BaseModal from '@/components/ui/BaseModal.vue';

const toast = useToast();
const items = ref<AuditLogItem[]>([]);
const loading = ref(false);

const keyword = ref('');
const resourceType = ref('');
const actor = ref('');
const detailItem = ref<AuditLogItem | null>(null);

async function loadData() {
  loading.value = true;
  try {
    const res = await listAuditLogsApi({
      keyword: keyword.value.trim(),
      resource_type: resourceType.value,
      actor: actor.value.trim(),
      limit: 100,
    });
    items.value = res.items || [];
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载审计日志失败');
  } finally {
    loading.value = false;
  }
}

function prettyJson(raw: string): string {
  try {
    return JSON.stringify(JSON.parse(raw || '{}'), null, 2);
  } catch {
    return raw || '{}';
  }
}

onMounted(() => void loadData());
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <PageHeader
      title="审计日志"
      :subtitle="`共展示最近 ${items.length} 条关键控制面操作记录 · 全部敏感密钥自动脱敏不落盘`"
    >
      <template #actions>
        <button type="button" class="deck-btn" :disabled="loading" @click="loadData">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
      </template>
    </PageHeader>

    <!-- 筛选栏 -->
    <div class="deck-panel p-3 flex flex-wrap items-center gap-3">
      <div class="relative flex-1 min-w-[220px]">
        <Search class="w-3.5 h-3.5 absolute left-3 top-1/2 -translate-y-1/2" style="color: var(--text-muted)" />
        <input
          v-model="keyword"
          class="deck-input !pl-8"
          placeholder="搜索动作（如 app.create）或资源标识..."
          @keyup.enter="loadData"
        />
      </div>
      <input
        v-model="actor"
        class="deck-input !w-44"
        placeholder="按操作人筛选..."
        @keyup.enter="loadData"
      />
      <select v-model="resourceType" class="deck-select !w-40" @change="loadData">
        <option value="">全部资源类型</option>
        <option value="app">应用 (app)</option>
        <option value="domain">自定义域名 (domain)</option>
        <option value="cron">定时任务 (cron)</option>
        <option value="node">计算节点 (node)</option>
        <option value="pool">节点池 (pool)</option>
        <option value="user">用户 (user)</option>
        <option value="group">用户组 (group)</option>
        <option value="settings">系统配置 (settings)</option>
      </select>
      <button type="button" class="deck-btn deck-btn-primary" @click="loadData">查询</button>
    </div>

    <!-- 全屏审计记录表 -->
    <div class="deck-panel overflow-hidden">
      <EmptyState
        v-if="!loading && items.length === 0"
        title="暂无符合条件的审计日志"
        description="平台发生应用创建、发版、域名绑定、Cron 变更、节点管理或系统配置修改时将自动记录"
      />
      <div v-else class="deck-table-wrap">
        <table class="deck-table">
          <thead>
            <tr>
              <th>时间</th>
              <th>操作人</th>
              <th>动作事件</th>
              <th>资源类型</th>
              <th>目标资源</th>
              <th>来源 IP</th>
              <th>脱敏详情</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in items" :key="row.id">
              <td class="font-mono-num text-xs whitespace-nowrap" style="color: var(--text-muted)">
                {{ row.created_at ? row.created_at.slice(0, 19).replace('T', ' ') : '-' }}
              </td>
              <td class="font-medium text-xs">{{ row.actor_username || 'system' }}</td>
              <td class="font-mono-num text-xs font-semibold" style="color: var(--accent)">{{ row.action }}</td>
              <td class="font-mono-num text-xs">{{ row.resource_type || '-' }}</td>
              <td class="font-mono-num text-xs">{{ row.resource_id || '-' }}</td>
              <td class="font-mono-num text-xs" style="color: var(--text-muted)">{{ row.client_ip || '-' }}</td>
              <td>
                <button type="button" class="deck-btn deck-btn-sm" @click="detailItem = row">查看详情</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <BaseModal
      :open="!!detailItem"
      :title="`审计详情 · ${detailItem?.action || ''}`"
      :subtitle="detailItem ? `${detailItem.actor_username} @ ${detailItem.created_at}` : ''"
      width="md"
      @close="detailItem = null"
    >
      <pre
        v-if="detailItem"
        class="p-3 rounded border font-mono-num text-xs overflow-auto max-h-80 whitespace-pre-wrap break-all"
        style="background: var(--bg-subtle); border-color: var(--border-line)"
      >{{ prettyJson(detailItem.detail_json) }}</pre>
      <template #footer>
        <button type="button" class="deck-btn deck-btn-primary" @click="detailItem = null">关闭</button>
      </template>
    </BaseModal>
  </div>
</template>
