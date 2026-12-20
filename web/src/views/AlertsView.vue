<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue';
import { Bell, Plus, RefreshCw, Send, Trash2 } from 'lucide-vue-next';
import {
  createAlertChannelApi,
  deleteAlertChannelApi,
  listAlertChannelsApi,
  listAlertEventsApi,
  testAlertChannelApi,
  updateAlertChannelApi,
} from '@/api/cloud';
import {
  ALERT_EVENT_OPTIONS,
  alertEventLabel,
  type AlertChannelItem,
  type AlertEventItem,
} from '@/types/cloud';
import { MICRO_PER_YUAN } from '@/types/billing';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';
import PageHeader from '@/components/ui/PageHeader.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';

const { isSuperAdmin } = useSession();
const toast = useToast();

const activeTab = ref<'channels' | 'events'>('channels');
const loading = ref(false);
const channels = ref<AlertChannelItem[]>([]);
const events = ref<AlertEventItem[]>([]);
const eventTotal = ref(0);
const testingId = ref<number>(0);

const modalOpen = ref(false);
const saving = ref(false);
const editing = ref<AlertChannelItem | null>(null);
const form = reactive({
  name: '',
  channel_type: 'webhook' as 'webhook' | 'markdown',
  webhook_url: '',
  events: [] as string[],
  low_balance_yuan: 0,
  cooldown_minutes: 15,
  enabled: true,
  is_global: false,
  header_key: '',
  header_val: '',
});

async function loadAll() {
  loading.value = true;
  try {
    const [chRes, evRes] = await Promise.all([
      listAlertChannelsApi(),
      listAlertEventsApi(50, 0),
    ]);
    channels.value = chRes.items || [];
    events.value = evRes.items || [];
    eventTotal.value = evRes.total || 0;
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载告警通知配置失败');
  } finally {
    loading.value = false;
  }
}

function openCreate() {
  editing.value = null;
  form.name = '';
  form.channel_type = 'webhook';
  form.webhook_url = '';
  form.events = ['billing.overdue', 'billing.limit_exceeded', 'cron.failed'];
  form.low_balance_yuan = 0;
  form.cooldown_minutes = 15;
  form.enabled = true;
  form.is_global = false;
  form.header_key = '';
  form.header_val = '';
  modalOpen.value = true;
}

function openEdit(ch: AlertChannelItem) {
  editing.value = ch;
  form.name = ch.name;
  form.channel_type = ch.channel_type === 'markdown' ? 'markdown' : 'webhook';
  form.webhook_url = ch.webhook_url;
  form.events = [...(ch.events || [])];
  form.low_balance_yuan = Number(((ch.low_balance_micro || 0) / MICRO_PER_YUAN).toFixed(4));
  form.cooldown_minutes = ch.cooldown_minutes || 15;
  form.enabled = ch.enabled;
  form.is_global = ch.is_global;
  const firstHeader = Object.entries(ch.headers || {})[0];
  form.header_key = firstHeader ? firstHeader[0] : '';
  form.header_val = firstHeader ? firstHeader[1] : '';
  modalOpen.value = true;
}

function toggleEvent(key: string) {
  const idx = form.events.indexOf(key);
  if (idx >= 0) form.events.splice(idx, 1);
  else form.events.push(key);
}

async function submitChannel() {
  if (!form.name.trim() || !form.webhook_url.trim()) {
    toast.error('请填写渠道名称与 Webhook 地址');
    return;
  }
  saving.value = true;
  try {
    const headers: Record<string, string> = {};
    if (form.header_key.trim()) {
      headers[form.header_key.trim()] = form.header_val.trim();
    }
    const basePayload = {
      name: form.name.trim(),
      channel_type: form.channel_type,
      webhook_url: form.webhook_url.trim(),
      headers,
      events: [...form.events],
      low_balance_micro: Math.round((Number(form.low_balance_yuan) || 0) * MICRO_PER_YUAN),
      cooldown_minutes: Number(form.cooldown_minutes) || 15,
      enabled: form.enabled,
    };
    if (editing.value) {
      await updateAlertChannelApi(editing.value.id, basePayload);
      toast.success('告警渠道已更新');
    } else {
      await createAlertChannelApi({ ...basePayload, is_global: form.is_global });
      toast.success('告警渠道已创建');
    }
    modalOpen.value = false;
    await loadAll();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存告警渠道失败');
  } finally {
    saving.value = false;
  }
}

async function runTest(ch: AlertChannelItem) {
  testingId.value = ch.id;
  try {
    const res = await testAlertChannelApi(ch.id);
    if (res.result.delivered) {
      toast.success(`测试告警投递成功（HTTP ${res.result.http_status}）`);
    } else {
      toast.error(`测试告警投递失败：${res.result.error || `HTTP ${res.result.http_status}`}`);
    }
    const evRes = await listAlertEventsApi(50, 0);
    events.value = evRes.items || [];
    eventTotal.value = evRes.total || 0;
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '发送测试告警失败');
  } finally {
    testingId.value = 0;
  }
}

async function removeChannel(ch: AlertChannelItem) {
  try {
    await deleteAlertChannelApi(ch.id);
    toast.success(`已删除告警渠道 ${ch.name}`);
    await loadAll();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '删除告警渠道失败');
  }
}

onMounted(() => void loadAll());
</script>

<template>
  <div class="space-y-5">
    <PageHeader
      title="监控与计费告警通知"
      subtitle="配置 Webhook 通知渠道与冷却防风暴策略，实时感知欠费停服、每日上限拦截、低余额、节点离线与定时任务异常。"
    >
      <template #actions>
        <button type="button" class="deck-btn deck-btn-primary" @click="openCreate">
          <Plus class="size-4" />
          新建告警渠道
        </button>
        <button type="button" class="deck-btn" :disabled="loading" @click="loadAll">
          <RefreshCw class="size-4" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
      </template>
    </PageHeader>

    <div class="flex items-center gap-2 border-b pb-2" style="border-color: var(--border-line)">
      <button
        type="button"
        class="deck-btn deck-btn-sm"
        :class="{ 'deck-btn-primary': activeTab === 'channels' }"
        @click="activeTab = 'channels'"
      >
        <Bell class="size-3.5" />
        告警渠道 ({{ channels.length }})
      </button>
      <button
        type="button"
        class="deck-btn deck-btn-sm"
        :class="{ 'deck-btn-primary': activeTab === 'events' }"
        @click="activeTab = 'events'"
      >
        触发与投递历史 ({{ eventTotal }})
      </button>
    </div>

    <!-- Tab 1: 告警渠道列表 -->
    <div v-if="activeTab === 'channels'" class="deck-card p-4">
      <div v-if="channels.length > 0" class="overflow-x-auto">
        <table class="deck-table w-full text-xs">
          <thead>
            <tr>
              <th>渠道名称</th>
              <th>范围 / 格式</th>
              <th>状态</th>
              <th>订阅事件</th>
              <th>冷却时间</th>
              <th>低余额预警</th>
              <th class="text-right">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="ch in channels" :key="ch.id">
              <td>
                <div class="font-medium">{{ ch.name }}</div>
                <div class="font-mono text-[11px] truncate max-w-xs" style="color: var(--text-muted)">
                  {{ ch.webhook_url }}
                </div>
              </td>
              <td>
                <span class="px-1.5 py-0.5 rounded border text-[11px]" style="border-color: var(--border-line)">
                  {{ ch.is_global ? '全局' : '个人' }} · {{ ch.channel_type === 'markdown' ? 'Markdown' : 'JSON' }}
                </span>
              </td>
              <td>
                <StatusBadge :value="ch.enabled ? 'enabled' : 'disabled'" :label="ch.enabled ? '启用' : '停用'" />
              </td>
              <td>
                <span v-if="!ch.events || ch.events.length === 0">全部事件</span>
                <span v-else>{{ ch.events.map(alertEventLabel).join('、') }}</span>
              </td>
              <td>{{ ch.cooldown_minutes }} 分钟</td>
              <td>{{ ch.low_balance_micro > 0 ? `¥${(ch.low_balance_micro / MICRO_PER_YUAN).toFixed(2)}` : '未启用' }}</td>
              <td class="text-right space-x-1.5 whitespace-nowrap">
                <button
                  type="button"
                  class="deck-btn deck-btn-sm"
                  :disabled="testingId === ch.id"
                  @click="runTest(ch)"
                >
                  <Send class="size-3.5" />
                  {{ testingId === ch.id ? '发送中...' : '测试' }}
                </button>
                <button type="button" class="deck-btn deck-btn-sm" @click="openEdit(ch)">编辑</button>
                <button type="button" class="deck-btn deck-btn-sm deck-btn-danger" @click="removeChannel(ch)">
                  <Trash2 class="size-3.5" />
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <EmptyState
        v-else
        title="暂未配置告警通知渠道"
        description="添加群机器人或自建 Webhook 地址后，可自动接收计费欠费、每日上限防刷、定时任务失败与节点掉线提醒。"
      />
    </div>

    <!-- Tab 2: 告警触发与投递历史 -->
    <div v-else class="deck-card p-4">
      <div v-if="events.length > 0" class="overflow-x-auto">
        <table class="deck-table w-full text-xs">
          <thead>
            <tr>
              <th>触发时间</th>
              <th>事件类型</th>
              <th>标题与内容</th>
              <th>渠道</th>
              <th>投递结果</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="ev in events" :key="ev.id">
              <td class="font-mono whitespace-nowrap">{{ ev.created_at }}</td>
              <td class="whitespace-nowrap">{{ alertEventLabel(ev.event_type) }}</td>
              <td>
                <div class="font-medium">{{ ev.title }}</div>
                <div class="text-[11px]" style="color: var(--text-muted)">{{ ev.content }}</div>
                <div v-if="ev.error_message" class="text-[11px] text-red-500">{{ ev.error_message }}</div>
              </td>
              <td class="whitespace-nowrap">{{ ev.channel_name }}</td>
              <td>
                <StatusBadge
                  :value="ev.delivery_status === 'sent' ? 'ok' : 'failed'"
                  :label="ev.delivery_status === 'sent' ? `成功 (${ev.http_status})` : `失败 (${ev.http_status || '网络错误'})`"
                />
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <EmptyState v-else title="暂无告警触发历史" />
    </div>

    <!-- 新建/编辑渠道弹框 -->
    <BaseModal
      :open="modalOpen"
      :title="editing ? '编辑告警通知渠道' : '新建告警通知渠道'"
      @close="modalOpen = false"
    >
      <div class="space-y-3">
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <FormField label="渠道名称">
            <input v-model="form.name" type="text" class="deck-input" placeholder="例如：运维告警群机器人" />
          </FormField>
          <FormField label="推送消息格式">
            <select v-model="form.channel_type" class="deck-select">
              <option value="webhook">标准结构化 JSON（通用 Webhook）</option>
              <option value="markdown">Markdown 文本卡片（群机器人通用）</option>
            </select>
          </FormField>
        </div>

        <FormField label="Webhook 接收地址">
          <input v-model="form.webhook_url" type="url" class="deck-input" placeholder="https://example.com/webhook" />
        </FormField>

        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <FormField label="可选自定义请求头键名">
            <input v-model="form.header_key" type="text" class="deck-input" placeholder="例如：Authorization" />
          </FormField>
          <FormField label="可选自定义请求头值（加密存库）">
            <input v-model="form.header_val" type="text" class="deck-input" placeholder="留空或保持掩码不修改原密文" />
          </FormField>
        </div>

        <FormField label="订阅告警事件（全部不勾则默认订阅所有事件）">
          <div class="grid grid-cols-1 sm:grid-cols-2 gap-2 pt-1">
            <label
              v-for="opt in ALERT_EVENT_OPTIONS"
              :key="opt.key"
              class="flex items-center gap-2 text-xs cursor-pointer"
            >
              <input
                type="checkbox"
                :checked="form.events.includes(opt.key)"
                @change="toggleEvent(opt.key)"
              />
              <span>{{ opt.label }}</span>
            </label>
          </div>
        </FormField>

        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <FormField label="低余额预警阈值（元，0 表示关闭）">
            <input v-model.number="form.low_balance_yuan" type="number" min="0" step="0.1" class="deck-input" />
          </FormField>
          <FormField label="同事件告警冷却时间（分钟）">
            <input v-model.number="form.cooldown_minutes" type="number" min="1" max="1440" class="deck-input" />
          </FormField>
        </div>

        <div class="flex flex-wrap items-center gap-4 pt-1">
          <label class="flex items-center gap-2 text-xs cursor-pointer">
            <input v-model="form.enabled" type="checkbox" />
            <span>启用此告警渠道</span>
          </label>
          <label v-if="!editing && isSuperAdmin" class="flex items-center gap-2 text-xs cursor-pointer">
            <input v-model="form.is_global" type="checkbox" />
            <span>设为平台全局渠道（接收节点掉线与全平台告警）</span>
          </label>
        </div>
      </div>

      <template #footer>
        <button type="button" class="deck-btn" @click="modalOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="saving" @click="submitChannel">
          {{ saving ? '保存中...' : '保存渠道' }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>
