<script setup lang="ts">
import { computed, reactive, ref } from 'vue';
import { Copy, Pencil, Plus, Trash2 } from 'lucide-vue-next';
import type { AppItem, EnvVarItem, SystemEnvItem } from '@/types/api';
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
  envVars?: EnvVarItem[];
  systemEnvs?: SystemEnvItem[];
}>();

const emit = defineEmits<{
  (e: 'updated'): void;
}>();

// 优先展示后端返回的自定义环境变量明文键值；只读协作者未返回明文时兼容回落到仅键名展示
const customEnvRows = computed<Array<{ key: string; value: string; hasValue: boolean }>>(() => {
  if (props.envVars && props.envVars.length > 0) {
    return props.envVars.map((item) => ({
      key: item.key,
      value: item.value,
      hasValue: true,
    }));
  }
  return props.envKeys.map((k) => ({
    key: k,
    value: '',
    hasValue: false,
  }));
});

// 一行一个系统自动注入变量（优先使用后端解析出的真实主机/端口/用户名与生效状态）
const systemEnvRows = computed<SystemEnvItem[]>(() => {
  if (props.systemEnvs && props.systemEnvs.length > 0) {
    return props.systemEnvs;
  }
  const pgEnabled = !!props.app?.enable_postgres;
  const hasRedis = (props.app?.redis_node_id || 0) > 0;
  const appId = props.app?.id ? String(props.app.id) : '12';
  const schema = props.app?.pg_schema_name || `app_1_${appId}`;
  const pgUser = `fnd_${schema}`;

  const rows: SystemEnvItem[] = [
    { key: 'PORT', active: true, status_label: '始终注入', value: '8080', description: '容器内部监听端口，服务需监听该端口接收流量' },
    { key: 'FNDECK_DATA_URL', active: true, status_label: '始终注入', value: 'http://10.7.x.x:18081/data/v1', description: '【方式一：HTTP 代理】内置数据 API 基地址（就近 Agent :18081 或 Hub），免驱动访问 SQL/KV/云存储' },
    { key: 'FNDECK_DATA_TOKEN', active: true, status_label: '始终注入', value: '••••••••（可用 ${FNDECK_DATA_TOKEN} 引用）', description: '当前应用专属数据访问令牌，用于 HTTP Bearer 鉴权及 PG/Redis 代理密码' },
  ];
  if (pgEnabled) {
    rows.push(
      { key: 'DATABASE_URL', active: true, status_label: '已生效注入', value: `postgres://${pgUser}:••••••@<agent>:15432/${schema}?sslmode=disable`, description: '【方式二：PG 原生代理】标准 PostgreSQL 连接串，指向数据节点 Agent 协议代理端口' },
      { key: 'FNDECK_PG_HOST', active: true, status_label: '已生效注入', value: '<agent_host>', description: '【方式二：PG 拆散】PG 协议代理主机地址' },
      { key: 'FNDECK_PG_PORT', active: true, status_label: '已生效注入', value: '15432', description: '【方式二：PG 拆散】PG 协议代理端口' },
      { key: 'FNDECK_PG_USER', active: true, status_label: '已生效注入', value: pgUser, description: '【方式二：PG 拆散】应用专属低权限 PG 代理用户名' },
      { key: 'FNDECK_PG_PASS', active: true, status_label: '已生效注入', value: '••••••••（可用 ${FNDECK_PG_PASS} 引用）', description: '【方式二：PG 拆散】PG 代理认证密码（复用 FNDECK_DATA_TOKEN）' },
      { key: 'FNDECK_PG_DATABASE', active: true, status_label: '已生效注入', value: schema, description: '【方式二：PG 拆散】应用专属逻辑库/Schema 名称' },
      { key: 'FNDECK_PG_SCHEMA', active: true, status_label: '已生效注入', value: schema, description: '【方式二：PG 拆散】应用专属 PostgreSQL Schema 名称' },
    );
  }
  if (hasRedis) {
    rows.push(
      { key: 'REDIS_URL', active: true, status_label: '按需注入', value: 'redis://:••••••@<agent>:16379/0', description: '【方式二：Redis 原生代理】标准 Redis 连接串，指向数据节点 Agent RESP 协议代理端口' },
      { key: 'FNDECK_REDIS_HOST', active: true, status_label: '按需注入', value: '<agent_host>', description: '【方式二：Redis 拆散】Redis 协议代理主机地址' },
      { key: 'FNDECK_REDIS_PORT', active: true, status_label: '按需注入', value: '16379', description: '【方式二：Redis 拆散】Redis 协议代理端口' },
      { key: 'FNDECK_REDIS_PASS', active: true, status_label: '按需注入', value: '••••••••（可用 ${FNDECK_REDIS_PASS} 引用）', description: '【方式二：Redis 拆散】Redis 代理认证密码（复用 FNDECK_DATA_TOKEN）' },
      { key: 'FNDECK_REDIS_DB', active: true, status_label: '按需注入', value: '0', description: '【方式二：Redis 拆散】默认逻辑库编号（0~15）' },
    );
  }
  rows.push(
    { key: 'FNDECK_APP_ID', active: true, status_label: '始终注入', value: appId, description: '当前应用唯一数字 ID' },
    { key: 'FNDECK_WORKSPACE_ID', active: true, status_label: '始终注入', value: '—', description: '当前应用所属工作空间 ID' },
    { key: 'FNDECK_RELEASE_ID', active: true, status_label: '始终注入', value: '发版时生成', description: '当前运行版本 ID' },
    { key: 'FNDECK_NODE_UID', active: true, status_label: '运行期注入', value: '容器启动时注入', description: '当前副本所在算力节点唯一标识' },
    { key: 'FNDECK_INSTANCE_ID', active: true, status_label: '运行期注入', value: '容器启动时注入', description: '当前副本实例标识（Docker 为 r0/r1，K3s 为 Pod 名）' },
  );
  return rows;
});

// 弹窗快捷插入系统占位符清单（仅展示当前应用实际已生效的占位符，避免未开通 PG/Redis 时误选）
const placeholderPriority = [
  'FNDECK_PG_HOST',
  'FNDECK_PG_PORT',
  'FNDECK_PG_USER',
  'FNDECK_PG_PASS',
  'FNDECK_PG_DATABASE',
  'FNDECK_PG_SCHEMA',
  'DATABASE_URL',
  'FNDECK_REDIS_HOST',
  'FNDECK_REDIS_PORT',
  'FNDECK_REDIS_PASS',
  'FNDECK_REDIS_DB',
  'REDIS_URL',
  'FNDECK_DATA_URL',
  'FNDECK_DATA_TOKEN',
];

const quickPlaceholders = computed(() => {
  const activeSet = new Set(systemEnvRows.value.filter((item) => item.active).map((item) => item.key));
  return placeholderPriority.filter((k) => activeSet.has(k));
});

const toast = useToast();
const modalOpen = ref(false);
const editingExisting = ref(false);
const saving = ref(false);
const form = reactive({ key: '', value: '' });

function openEdit(existingKey = '', existingVal = '') {
  form.key = existingKey;
  form.value = existingVal;
  editingExisting.value = Boolean(existingKey);
  modalOpen.value = true;
}

function appendPlaceholder(varName: string) {
  form.value += `\${${varName}}`;
}

async function copyPlaceholder(varName: string) {
  const token = `\${${varName}}`;
  try {
    await navigator.clipboard.writeText(token);
    toast.success(`已复制占位符 ${token}`);
  } catch {
    toast.info(`请手动复制：${token}`);
  }
}

async function saveEnv() {
  const k = form.key.trim();
  if (!k) return;
  saving.value = true;
  try {
    const res = await setAppEnvApi(props.workspace, props.appSlug, { [k]: form.value });
    toast.success(
      res.apply_message || (res.applied ? `环境变量 ${k} 已保存并零停机滚动生效` : `环境变量 ${k} 已保存`),
    );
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
    const res = await setAppEnvApi(props.workspace, props.appSlug, { [k]: null });
    toast.success(
      res.apply_message
        ? `已删除环境变量 ${k}（${res.apply_message}）`
        : `已删除环境变量 ${k}`,
    );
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
          <h2 class="text-sm font-semibold">自定义环境变量</h2>
          <p class="text-xs" style="color: var(--text-muted)">
            保存后自动对已发布应用零停机滚动生效；支持使用 <code class="font-mono-num">${变量名}</code> 引用下方系统变量设置别名或拼接（系统令牌日志自动脱敏）
          </p>
        </div>
        <button type="button" class="deck-btn deck-btn-primary" @click="openEdit()">
          <Plus class="w-3.5 h-3.5" />
          新增环境变量
        </button>
      </div>

      <EmptyState
        v-if="customEnvRows.length === 0"
        title="暂未配置自定义环境变量"
        description="点击「新增环境变量」配置业务参数，或用 ${FNDECK_PG_HOST} 等占位符为第三方镜像映射别名/拼接连接串"
      />

      <div v-else class="deck-table-wrap">
        <table class="deck-table">
          <thead>
            <tr>
              <th>变量键名</th>
              <th>变量值</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in customEnvRows" :key="row.key">
              <td class="font-mono-num font-medium whitespace-nowrap">{{ row.key }}</td>
              <td class="font-mono-num text-xs break-all" style="color: var(--text-secondary)">
                <code v-if="row.hasValue">{{ row.value }}</code>
                <span v-else style="color: var(--text-muted)">（仅开发者及以上可查看明文）</span>
              </td>
              <td class="whitespace-nowrap">
                <div class="flex items-center gap-2">
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm"
                    @click="openEdit(row.key, row.value)"
                  >
                    <Pencil class="w-3.5 h-3.5" />
                    编辑
                  </button>
                  <button
                    type="button"
                    class="deck-btn deck-btn-sm deck-btn-danger !px-2"
                    @click="removeEnv(row.key)"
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
            容器发版时由平台自动注入且不可覆盖；点击右侧按钮可一键复制 <code class="font-mono-num">${变量名}</code> 到上方自定义变量中做别名或拼接
          </p>
        </div>
      </div>
      <div class="deck-table-wrap">
        <table class="deck-table">
          <thead>
            <tr>
              <th>变量键名</th>
              <th>状态</th>
              <th>当前生效值</th>
              <th>作用说明</th>
              <th>引用</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="item in systemEnvRows" :key="item.key">
              <td class="font-mono-num font-medium whitespace-nowrap">{{ item.key }}</td>
              <td class="whitespace-nowrap">
                <StatusBadge :value="item.active ? 'enabled' : 'disabled'" :label="item.status_label" />
              </td>
              <td class="font-mono-num text-xs break-all" style="color: var(--text-muted)">
                <code>{{ item.value }}</code>
              </td>
              <td class="text-xs" style="color: var(--text-secondary)">{{ item.description }}</td>
              <td class="whitespace-nowrap">
                <button
                  type="button"
                  class="deck-btn deck-btn-sm"
                  :title="`复制 \${${item.key}}`"
                  @click="copyPlaceholder(item.key)"
                >
                  <Copy class="w-3 h-3" />
                  <span>{{ '${' + item.key + '}' }}</span>
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <BaseModal
      :open="modalOpen"
      :title="editingExisting ? `编辑环境变量：${form.key}` : '新增环境变量'"
      subtitle="支持明文配置与 ${系统变量} 模板拼接，不可覆盖系统保留键（PORT / FNDECK_* / DATABASE_URL / REDIS_URL）"
      width="md"
      @close="modalOpen = false"
    >
      <div class="flex flex-col gap-3.5">
        <FormField label="变量键名" required help="仅允许字母、数字与下划线且不能以数字开头；如为第三方镜像起别名，直接填镜像要求的变量名（如 DB_HOST、GF_DATABASE_DEFAULT_LINK）。">
          <input
            v-model="form.key"
            class="deck-input font-mono-num"
            :disabled="editingExisting"
            placeholder="例如 DB_HOST 或 GF_DATABASE_DEFAULT_LINK"
          />
        </FormField>
        <FormField
          label="变量值"
          required
          help="支持直接填写明文值，或使用 ${FNDECK_PG_HOST}、${FNDECK_PG_PASS}、${FNDECK_REDIS_HOST} 等占位符自动展开；如需字面量 $ 可写 $$。例如：pgsql:${FNDECK_PG_USER}:${FNDECK_PG_PASS}@tcp(${FNDECK_PG_HOST}:${FNDECK_PG_PORT})/${FNDECK_PG_DATABASE}"
        >
          <textarea
            v-model="form.value"
            rows="3"
            class="deck-input font-mono-num text-xs leading-relaxed"
            placeholder="例如 ${FNDECK_PG_HOST} 或 pgsql:${FNDECK_PG_USER}:${FNDECK_PG_PASS}@tcp(${FNDECK_PG_HOST}:${FNDECK_PG_PORT})/${FNDECK_PG_DATABASE}"
          />
        </FormField>
        <div class="flex flex-col gap-1.5">
          <span class="text-xs font-medium" style="color: var(--text-muted)">点击快捷插入系统变量占位符：</span>
          <div class="flex flex-wrap gap-1.5">
            <button
              v-for="name in quickPlaceholders"
              :key="name"
              type="button"
              class="deck-btn deck-btn-sm font-mono-num !text-[11px] !py-0.5 !px-2"
              @click="appendPlaceholder(name)"
            >
              {{ '${' + name + '}' }}
            </button>
          </div>
        </div>
      </div>
      <template #footer>
        <button type="button" class="deck-btn" @click="modalOpen = false">取消</button>
        <button type="button" class="deck-btn deck-btn-primary" :disabled="saving" @click="saveEnv">
          {{ saving ? '保存中...' : '保存' }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>
