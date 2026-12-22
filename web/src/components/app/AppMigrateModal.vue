<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { ArrowRightLeft, CheckCircle2, Loader2, RotateCcw, ShieldCheck } from 'lucide-vue-next';
import type { AppItem, AppMigrationItem, NodePoolItem } from '@/types/api';
import { migrateAppApi } from '@/api/apps';
import { useToast } from '@/composables/useToast';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';

const props = defineProps<{
  open: boolean;
  workspace: string;
  app: AppItem;
  pools: NodePoolItem[];
  activeMigration: AppMigrationItem | null;
  recentMigrations: AppMigrationItem[];
}>();

const emit = defineEmits<{
  (e: 'close'): void;
  (e: 'started', mig: AppMigrationItem): void;
}>();

const toast = useToast();
const targetPoolSlug = ref('');
const submitting = ref(false);

const candidatePools = computed(() =>
  props.pools.filter((p) => p.slug !== props.app.pool_slug),
);

const selectedPool = computed(() =>
  candidatePools.value.find((p) => p.slug === targetPoolSlug.value) || null,
);

const displayMigration = computed<AppMigrationItem | null>(() => {
  if (props.activeMigration) return props.activeMigration;
  return props.recentMigrations.length > 0 ? props.recentMigrations[0] : null;
});

const isRunning = computed(
  () => props.app.status === 'migrating' || props.activeMigration?.status === 'running',
);

const stageLabelMap: Record<string, string> = {
  preflight: '环境预检与冻结策略评估',
  migrate_pg: '搬迁独立 PostgreSQL 数据库与逐表校验',
  migrate_redis: '搬迁应用内置 Redis KV 数据与 TTL',
  deploy_target: '在目标节点池预热部署容器',
  cutover: '原子切换流量路由与数据绑定',
  cleanup: '清理源节点池残留容器与旧副本',
  rolling_back: '自动回退并清理目标残余资源',
  done: '流程结束',
};

function formatStage(stage: string): string {
  return stageLabelMap[stage] || stage;
}

watch(
  () => [props.open, props.pools, props.app.pool_slug] as const,
  ([isOpen]) => {
    if (!isOpen) return;
    const onlineFirst =
      candidatePools.value.find((p) => p.online_nodes > 0) || candidatePools.value[0];
    targetPoolSlug.value = onlineFirst?.slug || '';
  },
  { immediate: true },
);

async function handleStartMigrate() {
  if (!targetPoolSlug.value || isRunning.value) return;
  submitting.value = true;
  try {
    const res = await migrateAppApi(props.workspace, props.app.slug, targetPoolSlug.value);
    toast.success(`已发起向节点池 ${targetPoolSlug.value} 的自动迁移任务`);
    emit('started', res.migration);
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '发起节点池迁移失败');
  } finally {
    submitting.value = false;
  }
}
</script>

<template>
  <BaseModal
    :open="open"
    :title="isRunning ? '节点池迁移进度监控' : '迁移应用至其他节点池'"
    width="lg"
    @close="emit('close')"
  >
    <div class="flex flex-col gap-4">
      <!-- 正在迁移时的实时进度与日志视图 -->
      <template v-if="isRunning && activeMigration">
        <div
          class="rounded-lg p-4 border flex flex-col gap-3"
          style="background: var(--bg-subtle); border-color: var(--border-line)"
        >
          <div class="flex items-center justify-between gap-2 flex-wrap">
            <div class="flex items-center gap-2 text-sm font-semibold">
              <Loader2 class="w-4 h-4 animate-spin" style="color: var(--warn)" />
              <span>{{ activeMigration.source_pool_slug }} → {{ activeMigration.target_pool_slug }}</span>
            </div>
            <div class="flex items-center gap-2">
              <StatusBadge value="migrating" />
              <span class="text-xs font-mono-num font-semibold">{{ activeMigration.progress }}%</span>
            </div>
          </div>

          <!-- 进度条 -->
          <div class="w-full h-2 rounded-full overflow-hidden" style="background: var(--border-line)">
            <div
              class="h-full rounded-full transition-all duration-500"
              :style="{ width: `${Math.max(5, Math.min(100, activeMigration.progress))}%`, background: 'var(--accent)' }"
            />
          </div>

          <div class="flex items-center justify-between text-xs" style="color: var(--text-secondary)">
            <span>当前阶段：{{ formatStage(activeMigration.stage) }}</span>
            <span v-if="activeMigration.retry_count > 0" style="color: var(--warn)">
              已自动重试 {{ activeMigration.retry_count }} 次（单阶段上限 {{ activeMigration.max_retries }} 次）
            </span>
          </div>

          <div class="flex flex-wrap gap-2 text-[11px]" style="color: var(--text-muted)">
            <span class="px-2 py-0.5 rounded" style="background: var(--bg-panel)">
              PG 数据搬迁：{{ activeMigration.migrate_pg ? '自动搬迁' : '同库免搬迁' }}
            </span>
            <span class="px-2 py-0.5 rounded" style="background: var(--bg-panel)">
              Redis KV 搬迁：{{ activeMigration.migrate_redis ? '自动搬迁' : '同库免搬迁' }}
            </span>
            <span class="px-2 py-0.5 rounded" style="background: var(--bg-panel)">
              服务模式：{{ activeMigration.data_frozen ? '短暂维护窗口（保数据完整）' : '零停机平滑切换' }}
            </span>
          </div>
        </div>

        <div class="flex flex-col gap-1.5">
          <div class="text-xs font-medium" style="color: var(--text-secondary)">实时迁移日志（全程自动执行，关闭弹窗不影响后台迁移）</div>
          <pre
            class="w-full max-h-64 overflow-auto rounded-lg p-3 text-[11px] leading-relaxed font-mono-num whitespace-pre-wrap break-all border"
            style="background: var(--bg-page); border-color: var(--border-line); color: var(--text-secondary)"
          >{{ activeMigration.logs_text || '等待迁移任务上报日志...' }}</pre>
        </div>
      </template>

      <!-- 发起新迁移的目标节点池选择视图 -->
      <template v-else>
        <div
          class="rounded-lg p-3.5 border flex items-center justify-between text-xs"
          style="background: var(--bg-subtle); border-color: var(--border-line)"
        >
          <div class="flex items-center gap-2">
            <ArrowRightLeft class="w-4 h-4" style="color: var(--accent)" />
            <span style="color: var(--text-muted)">当前所在节点池</span>
            <span class="font-mono-num font-semibold">{{ app.pool_slug }}</span>
          </div>
          <StatusBadge :value="app.driver_type" />
        </div>

        <FormField
          label="选择目标节点池"
          hint="系统将根据目标节点池自动匹配对应的数据库与 Redis 节点并完成全量搬迁，无需手动配置数据池"
        >
          <select
            v-if="candidatePools.length > 0"
            v-model="targetPoolSlug"
            class="deck-select"
            :disabled="submitting"
          >
            <option
              v-for="p in candidatePools"
              :key="p.id"
              :value="p.slug"
              :disabled="p.online_nodes <= 0"
            >
              {{ p.name }} ({{ p.driver_type }} · 在线节点 {{ p.online_nodes }}/{{ p.total_nodes }})
            </option>
          </select>
          <p v-else class="text-xs py-2" style="color: var(--text-muted)">
            当前暂无可迁移的其他算力节点池，请联系管理员添加节点池。
          </p>
        </FormField>

        <div
          v-if="selectedPool && selectedPool.online_nodes <= 0"
          class="rounded-lg p-3 text-xs border"
          style="background: var(--danger-soft); border-color: var(--danger); color: var(--danger)"
        >
          所选节点池「{{ selectedPool.name }}」当前没有在线算力节点，无法作为迁移目标。
        </div>

        <div
          class="rounded-lg p-3.5 border flex flex-col gap-2 text-xs leading-relaxed"
          style="background: var(--bg-subtle); border-color: var(--border-line); color: var(--text-secondary)"
        >
          <div class="flex items-center gap-1.5 font-semibold" style="color: var(--text-primary)">
            <ShieldCheck class="w-4 h-4" style="color: var(--ok)" />
            全自动安全迁移保障
          </div>
          <ul class="list-disc pl-4 flex flex-col gap-1 text-[11px]" style="color: var(--text-muted)">
            <li>迁移启动后将<strong>锁定当前应用的全部操作</strong>（发版、改配置、删应用、写数据等），直至迁移彻底结束。</li>
            <li>若目标池共享同一数据层，将执行<strong>零停机平滑切换</strong>；若涉及跨实例搬迁 PostgreSQL / Redis 数据，为确保数据完整性会进入短暂维护窗口（返回 503），切流后立即恢复。</li>
            <li>任意阶段出错都会<strong>自动重试（最多 3 次）</strong>；若重试耗尽将<strong>全自动回退</strong>并清理目标端半成品，源节点与源数据始终完整无损，全程无需人工介入。</li>
          </ul>
        </div>

        <!-- 展示最近一次迁移结果摘要（若有） -->
        <div
          v-if="displayMigration && displayMigration.status !== 'running'"
          class="rounded-lg p-3 border flex flex-col gap-2 text-xs"
          style="background: var(--bg-page); border-color: var(--border-line)"
        >
          <div class="flex items-center justify-between gap-2">
            <div class="flex items-center gap-1.5 font-medium">
              <CheckCircle2
                v-if="displayMigration.status === 'succeeded'"
                class="w-3.5 h-3.5"
                style="color: var(--ok)"
              />
              <RotateCcw v-else class="w-3.5 h-3.5" style="color: var(--danger)" />
              <span>最近一次迁移：{{ displayMigration.source_pool_slug }} → {{ displayMigration.target_pool_slug }}</span>
            </div>
            <StatusBadge :value="displayMigration.status" />
          </div>
          <p v-if="displayMigration.error_message" class="text-[11px]" style="color: var(--danger)">
            原因：{{ displayMigration.error_message }}
          </p>
          <details v-if="displayMigration.logs_text" class="text-[11px]">
            <summary class="cursor-pointer select-none" style="color: var(--text-muted)">查看迁移日志</summary>
            <pre
              class="mt-2 max-h-40 overflow-auto rounded p-2 font-mono-num whitespace-pre-wrap break-all"
              style="background: var(--bg-subtle); color: var(--text-secondary)"
            >{{ displayMigration.logs_text }}</pre>
          </details>
        </div>
      </template>
    </div>

    <template #footer>
      <button type="button" class="deck-btn" :disabled="submitting" @click="emit('close')">
        {{ isRunning ? '后台运行并关闭' : '取消' }}
      </button>
      <button
        v-if="!isRunning"
        type="button"
        class="deck-btn deck-btn-primary"
        :disabled="submitting || !selectedPool || selectedPool.online_nodes <= 0"
        @click="handleStartMigrate"
      >
        {{ submitting ? '正在发起迁移...' : '确认一键迁移' }}
      </button>
    </template>
  </BaseModal>
</template>
