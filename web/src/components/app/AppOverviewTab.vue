<script setup lang="ts">
import { reactive, ref, watch } from 'vue';
import type { AppItem, NodePoolItem } from '@/types/api';
import { updateAppApi } from '@/api/apps';
import { useToast } from '@/composables/useToast';
import FormField from '@/components/ui/FormField.vue';
import CopyBlock from '@/components/ui/CopyBlock.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import AppUsageOverview from '@/components/app/AppUsageOverview.vue';

const props = defineProps<{
  workspace: string;
  app: AppItem;
  pools: NodePoolItem[];
}>();

const emit = defineEmits<{
  (e: 'updated'): void;
}>();

const toast = useToast();
const saving = ref(false);
const enablingPG = ref(false);
const rotatedAccessToken = ref('');

const form = reactive({
  pool_slug: '',
  auth_mode: 'public',
  rate_limit_qps: 20,
  min_scale: 0,
  max_scale: 5,
  concurrency: 20,
  idle_timeout: 600,
  cpu_cores: 0.5,
  memory_mb: 256,
  timeout_sec: 30,
});

function syncFromApp(a: AppItem) {
  form.pool_slug = a.pool_slug;
  form.auth_mode = a.auth_mode;
  form.rate_limit_qps = a.rate_limit_qps || 20;
  form.min_scale = a.scale_config?.min_scale ?? 0;
  form.max_scale = a.scale_config?.max_scale ?? 5;
  form.concurrency = a.scale_config?.concurrency ?? 20;
  form.idle_timeout = a.scale_config?.idle_timeout ?? 600;
  form.cpu_cores = a.scale_config?.cpu_cores ?? 0.5;
  form.memory_mb = a.scale_config?.memory_mb ?? 256;
  form.timeout_sec = a.scale_config?.timeout_sec ?? 30;
}

watch(
  () => props.app,
  (a) => {
    if (a) syncFromApp(a);
  },
  { immediate: true },
);

async function saveConfig() {
  saving.value = true;
  try {
    const res = await updateAppApi(props.workspace, props.app.slug, {
      pool_slug: form.pool_slug,
      auth_mode: form.auth_mode,
      rate_limit_qps: Number(form.rate_limit_qps),
      scale_config: {
        min_scale: Number(form.min_scale),
        max_scale: Number(form.max_scale),
        concurrency: Number(form.concurrency),
        idle_timeout: Number(form.idle_timeout),
        cpu_cores: Number(form.cpu_cores),
        memory_mb: Number(form.memory_mb),
        timeout_sec: Number(form.timeout_sec),
      },
    });
    if (res.access_token) {
      rotatedAccessToken.value = res.access_token;
    }
    toast.success('应用配置已保存并生效');
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存配置失败');
  } finally {
    saving.value = false;
  }
}

async function enablePostgresNow() {
  enablingPG.value = true;
  try {
    await updateAppApi(props.workspace, props.app.slug, { enable_postgres: true });
    toast.success('已为该应用开通独立 PostgreSQL Schema');
    emit('updated');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '开通独立 PG 失败');
  } finally {
    enablingPG.value = false;
  }
}
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <!-- 应用首页顶部：资源概况四栏实时与本月用量统计 -->
    <AppUsageOverview :workspace="workspace" :app="app" />

    <div class="w-full grid grid-cols-1 xl:grid-cols-12 gap-4">
    <!-- 左侧：调度、扩缩容与资源护栏 -->
    <div class="deck-panel p-5 xl:col-span-8 flex flex-col gap-4">
      <div>
        <h2 class="text-sm font-semibold">运行配置、扩缩容与跨池迁移</h2>
        <p class="text-xs mt-0.5" style="color: var(--text-muted)">
          修改目标节点池即可实现 Docker 单机池 ↔ K3s 弹性池一键平滑迁移，域名与内置数据保持不变
        </p>
      </div>

      <div class="grid grid-cols-1 md:grid-cols-3 gap-4">
        <FormField label="调度节点池（切换即一键迁移）">
          <select v-model="form.pool_slug" class="deck-select">
            <option v-for="p in pools" :key="p.id" :value="p.slug">
              {{ p.name }} ({{ p.driver_type }})
            </option>
          </select>
        </FormField>
        <FormField label="公网访问控制">
          <select v-model="form.auth_mode" class="deck-select">
            <option value="public">公开访问 (public)</option>
            <option value="token">令牌访问 (token)</option>
          </select>
        </FormField>
        <FormField label="网关 QPS 限流上限">
          <input v-model.number="form.rate_limit_qps" type="number" min="1" max="5000" class="deck-input font-mono-num" />
        </FormField>
      </div>

      <div class="grid grid-cols-1 sm:grid-cols-2 md:grid-cols-4 gap-4">
        <FormField label="最小实例数">
          <input v-model.number="form.min_scale" type="number" min="0" max="5" class="deck-input font-mono-num" />
        </FormField>
        <FormField label="最大实例数">
          <input v-model.number="form.max_scale" type="number" min="1" max="20" class="deck-input font-mono-num" />
        </FormField>
        <FormField label="单实例并发阈值">
          <input v-model.number="form.concurrency" type="number" min="1" max="200" class="deck-input font-mono-num" />
        </FormField>
        <FormField label="空闲休眠秒数">
          <input v-model.number="form.idle_timeout" type="number" min="30" max="86400" class="deck-input font-mono-num" />
        </FormField>
      </div>

      <div class="grid grid-cols-1 md:grid-cols-3 gap-4">
        <FormField label="CPU 核数上限">
          <input v-model.number="form.cpu_cores" type="number" step="0.1" min="0.1" max="4" class="deck-input font-mono-num" />
        </FormField>
        <FormField label="内存上限 (MB)">
          <input v-model.number="form.memory_mb" type="number" min="64" max="4096" class="deck-input font-mono-num" />
        </FormField>
        <FormField label="单请求超时 (秒)">
          <input v-model.number="form.timeout_sec" type="number" min="1" max="300" class="deck-input font-mono-num" />
        </FormField>
      </div>

      <CopyBlock
        v-if="rotatedAccessToken"
        label="新生成的应用访问令牌（仅本次展示，请保存）"
        :content="rotatedAccessToken"
      />

      <div class="flex justify-end pt-2 border-t" style="border-color: var(--border-line)">
        <button type="button" class="deck-btn deck-btn-primary" :disabled="saving" @click="saveConfig">
          {{ saving ? '保存中...' : '保存运行配置' }}
        </button>
      </div>
    </div>

    <!-- 右侧：基本信息与独立关系库卡片 -->
    <div class="xl:col-span-4 flex flex-col gap-4">
      <div class="deck-panel p-5 flex flex-col gap-3">
        <h2 class="text-sm font-semibold">基础元信息</h2>
        <div class="text-xs flex flex-col gap-2">
          <div class="flex justify-between gap-2">
            <span style="color: var(--text-muted)">访问地址</span>
            <CopyBlock :content="app.url" inline />
          </div>
          <div class="flex justify-between gap-2">
            <span style="color: var(--text-muted)">运行轨道</span>
            <span class="font-mono-num">{{ app.mode }} {{ app.runtime ? `/ ${app.runtime}` : '' }}</span>
          </div>
          <div class="flex justify-between gap-2">
            <span style="color: var(--text-muted)">当前状态</span>
            <StatusBadge :value="app.status" />
          </div>
          <div class="flex justify-between gap-2">
            <span style="color: var(--text-muted)">活跃副本</span>
            <span class="font-mono-num">{{ app.replicas }} / {{ app.scale_config?.max_scale ?? 1 }}</span>
          </div>
          <div class="flex justify-between gap-2">
            <span style="color: var(--text-muted)">创建时间</span>
            <span class="font-mono-num">{{ app.created_at ? app.created_at.slice(0, 19).replace('T', ' ') : '-' }}</span>
          </div>
        </div>
      </div>

      <div class="deck-panel p-5 flex flex-col gap-3">
        <div class="flex items-center justify-between">
          <h2 class="text-sm font-semibold">云关系数据库（PostgreSQL）</h2>
          <StatusBadge
            :value="app.enable_postgres ? 'enabled' : 'disabled'"
            :label="app.enable_postgres ? '已开通' : '未开通'"
          />
        </div>
        <template v-if="app.enable_postgres">
          <p class="text-xs" style="color: var(--text-secondary)">
            已分配独立隔离 Schema：<code class="font-mono-num font-semibold">{{ app.pg_schema_name }}</code>
          </p>
          <p class="text-[11px] leading-relaxed" style="color: var(--text-muted)">
            函数代码可通过 <code>FNDECK_DATA_URL/sql</code> 免驱动执行参数化 SQL（共享连接池 + 事务级角色隔离），内网节点也可直连 <code>DATABASE_URL</code>。
          </p>
        </template>
        <template v-else>
          <p class="text-xs leading-relaxed" style="color: var(--text-muted)">
            尚未为该应用分配独立 PostgreSQL Schema。可随时一键补开，立即在上方「数据 · SQL」页建表与查询。
          </p>
          <button
            type="button"
            class="deck-btn deck-btn-primary w-full"
            :disabled="enablingPG"
            @click="enablePostgresNow"
          >
            {{ enablingPG ? '开通中...' : '一键开通独立 PostgreSQL' }}
          </button>
        </template>
      </div>
    </div>
    </div>
  </div>
</template>
