<script setup lang="ts">
import { computed, reactive, ref } from 'vue';
import { Plus, Trash2 } from 'lucide-vue-next';
import type { AppItem } from '@/types/api';
import { setAppEnvApi } from '@/api/apps';
import { useToast } from '@/composables/useToast';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';
import EmptyState from '@/components/ui/EmptyState.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';

const props = defineProps<{
  workspace: string;
  app?: AppItem;
  appSlug: string;
  envKeys: string[];
}>();

const emit = defineEmits<{
  (e: 'updated'): void;
}>();

interface SystemEnvDoc {
  key: string;
  statusValue: string;
  statusLabel: string;
  example: string;
  description: string;
}

// 系统自动注入的保留环境变量清单（同时支持免驱动 HTTP 代理与原生 PG/Redis 线协议代理，两种方式均走数据节点 Agent 就近转发且不暴露底层端口与密码）
const systemEnvDocs = computed<SystemEnvDoc[]>(() => {
  const pgEnabled = !!props.app?.enable_postgres;
  const exampleAppId = props.app?.id ? String(props.app.id) : '12';
  const exampleSchema = props.app?.pg_schema_name || `app_1_${exampleAppId}`;
  const examplePgUser = `fnd_${exampleSchema}`;

  return [
    {
      key: 'PORT',
      statusValue: 'enabled',
      statusLabel: '始终注入',
      example: '8080',
      description: '容器内部统一监听端口（默认 8080），服务需监听此端口接收流量。',
    },
    {
      key: 'FNDECK_DATA_URL',
      statusValue: 'enabled',
      statusLabel: '始终注入',
      example: 'http://10.7.0.10:18081/data/v1',
      description: '【方式一：HTTP 代理】内置数据代理 HTTP 基地址（优先指向托管数据节点 Agent :18081，无 Agent 时回退 Hub），免驱动访问 KV、SQL、集合与云存储。',
    },
    {
      key: 'FNDECK_DATA_TOKEN',
      statusValue: 'enabled',
      statusLabel: '始终注入',
      example: 'fndat_xxxxxxxxxxxxxxxx',
      description: '当前应用专属数据访问令牌，同时用于 HTTP 数据代理 Bearer 鉴权以及原生 PG/Redis 线协议代理密码认证。',
    },
    {
      key: 'DATABASE_URL',
      statusValue: pgEnabled ? 'enabled' : 'disabled',
      statusLabel: pgEnabled ? '按需注入（托管 PG 在线）' : '未开启独立 PG',
      example: `postgres://${examplePgUser}:<TOKEN>@10.7.0.10:15432/${exampleSchema}?sslmode=disable`,
      description: '【方式二：原生 PG 协议代理】指向托管数据节点 Agent 的 PG v3 协议代理端口（:15432），兼容任意 PG 驱动/ORM/第三方镜像，底层 5432 端口与真实密码永不暴露。',
    },
    {
      key: 'FNDECK_PG_HOST / PORT / USER / PASS / DATABASE / SCHEMA',
      statusValue: pgEnabled ? 'enabled' : 'disabled',
      statusLabel: pgEnabled ? '按需注入（托管 PG 在线）' : '未开启独立 PG',
      example: `10.7.0.10 / 15432 / ${examplePgUser} / <TOKEN> / ${exampleSchema} / ${exampleSchema}`,
      description: '【方式二：PG 拆散变量】与 DATABASE_URL 同步注入的 6 个拆散字段（FNDECK_PG_HOST/PORT/USER/PASS/DATABASE/SCHEMA），方便不支持标准 DSN 的程序直接读取。',
    },
    {
      key: 'REDIS_URL',
      statusValue: 'enabled',
      statusLabel: '托管 Redis 在线时注入',
      example: 'redis://:<TOKEN>@10.7.0.10:16379/0',
      description: '【方式二：原生 Redis 协议代理】指向托管数据节点 Agent 的 RESP 协议代理端口（:16379），兼容标准 Redis 客户端并按应用前缀硬隔离（支持单机/哨兵/Cluster）。',
    },
    {
      key: 'FNDECK_REDIS_HOST / PORT / PASS / DB',
      statusValue: 'enabled',
      statusLabel: '托管 Redis 在线时注入',
      example: '10.7.0.10 / 16379 / <TOKEN> / 0',
      description: '【方式二：Redis 拆散变量】与 REDIS_URL 同步注入的 4 个拆散字段（FNDECK_REDIS_HOST/PORT/PASS/DB），兼容各类框架配置格式。',
    },
    {
      key: 'FNDECK_APP_ID / FNDECK_RELEASE_ID / FNDECK_WORKSPACE_ID',
      statusValue: 'enabled',
      statusLabel: '始终注入',
      example: `${exampleAppId} / 45 / 1`,
      description: '当前应用 ID、发布版本 ID 与所属工作空间 ID，便于日志关联与业务标识。',
    },
    {
      key: 'FNDECK_NODE_UID / FNDECK_INSTANCE_ID',
      statusValue: 'enabled',
      statusLabel: '始终注入',
      example: 'node-cn-1 / r0',
      description: '所在算力节点标识与当前副本实例标识（Docker 为 r0/r1，K3s 为 Pod 名），用于多实例分房与排障。',
    },
  ];
});

const toast = useToast();
const modalOpen = ref(false);
const saving = ref(false);
const form = reactive({ key: '', value: '' });

function openEdit(existingKey = '') {
  form.key = existingKey;
  form.value = '';
  modalOpen.value = true;
}

async function saveEnv() {
  const k = form.key.trim();
  if (!k) return;
  saving.value = true;
  try {
    await setAppEnvApi(props.workspace, props.appSlug, { [k]: form.value });
    toast.success(`环境变量 ${k} 已加密保存`);
    modalOpen.value = false;
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存环境变量失败');
  } finally {
    saving.value = false;
  }
}

async function removeEnv(k: string) {
  try {
    await setAppEnvApi(props.workspace, props.appSlug, { [k]: null });
    toast.success(`已删除环境变量 ${k}`);
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '删除环境变量失败');
  }
}
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <div class="deck-panel overflow-hidden">
      <div
        class="px-4 py-3 border-b flex items-center justify-between gap-2"
        style="border-color: var(--border-line)"
      >
        <div>
          <h2 class="text-sm font-semibold">加密环境变量</h2>
          <p class="text-xs" style="color: var(--text-muted)">
            全部使用 AES-256-GCM 密文落盘，界面与日志均永不回显明文
          </p>
        </div>
        <button type="button" class="deck-btn deck-btn-primary" @click="openEdit()">
          <Plus class="w-3.5 h-3.5" />
          新增环境变量
        </button>
      </div>

      <EmptyState
        v-if="envKeys.length === 0"
        title="暂未配置自定义环境变量"
        description="点击「新增环境变量」注入 API Key 或业务配置，下次发版生效"
      />

      <div v-else class="deck-table-wrap">
        <table class="deck-table">
          <thead>
            <tr>
              <th>变量键名</th>
              <th>密文值</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="k in envKeys" :key="k">
              <td class="font-mono-num font-medium">{{ k }}</td>
              <td class="font-mono-num text-xs" style="color: var(--text-muted)">••••••••（已加密存储）</td>
              <td>
                <div class="flex items-center gap-2">
                  <button type="button" class="deck-btn deck-btn-sm" @click="openEdit(k)">覆盖更新</button>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                    @click="removeEnv(k)"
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

    <div class="deck-panel overflow-hidden">
      <div
        class="px-4 py-3 border-b flex items-center justify-between gap-2"
        style="border-color: var(--border-line)"
      >
        <div>
          <h2 class="text-sm font-semibold">系统自动注入变量（只读）</h2>
          <p class="text-xs" style="color: var(--text-muted)">
            容器发版时由平台自动注入，无需手动添加且不可覆盖；值与密文不在页面明文回显
          </p>
        </div>
      </div>
      <div class="deck-table-wrap">
        <table class="deck-table">
          <thead>
            <tr>
              <th>变量键名</th>
              <th>注入状态</th>
              <th>格式示例</th>
              <th>作用说明</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="item in systemEnvDocs" :key="item.key">
              <td class="font-mono-num font-medium whitespace-nowrap">{{ item.key }}</td>
              <td class="whitespace-nowrap">
                <StatusBadge :value="item.statusValue" :label="item.statusLabel" />
              </td>
              <td class="font-mono-num text-xs break-all" style="color: var(--text-muted)">
                <code>{{ item.example }}</code>
              </td>
              <td class="text-xs" style="color: var(--text-secondary)">{{ item.description }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <BaseModal
      :open="modalOpen"
      title="设置加密环境变量"
      subtitle="保存后密文落盘，不可修改系统保留键 FNDECK_DATA_TOKEN / PORT"
      width="sm"
      @close="modalOpen = false"
    >
      <div class="flex flex-col gap-3.5">
        <FormField label="变量键名" required>
          <input v-model="form.key" class="deck-input font-mono-num" placeholder="OPENAI_API_KEY" />
        </FormField>
        <FormField label="变量明文值" required>
          <input v-model="form.value" type="password" class="deck-input font-mono-num" placeholder="请输入值" />
        </FormField>
      </div>
      <template #footer>
        <button type="button" class="deck-btn" @click="modalOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="saving" @click="saveEnv">
          {{ saving ? '保存中...' : '加密保存' }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>
