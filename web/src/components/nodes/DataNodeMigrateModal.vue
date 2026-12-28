<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { ArrowRightLeft, ShieldCheck } from 'lucide-vue-next';
import type { DataNodeBoundAppItem, DataNodeItem } from '@/types/api';
import { listDataPoolsApi, migrateDataNodeAppsApi } from '@/api/datapools';
import { useToast } from '@/composables/useToast';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';

const props = defineProps<{
  open: boolean;
  sourceNode: DataNodeItem;
  boundApps: DataNodeBoundAppItem[];
  /** 可选：预选单个应用 ID（为空时默认勾选全部绑定应用） */
  initialAppId?: number;
}>();

const emit = defineEmits<{
  close: [];
  started: [];
}>();

const toast = useToast();
const loadingCandidates = ref(false);
const submitting = ref(false);
const candidates = ref<DataNodeItem[]>([]);
const targetNodeId = ref<number>(0);
const selectedAppIds = ref<number[]>([]);
const drainSource = ref(true);

// 同数据池目标排在前面，方便同池跨集群升级（如 PG 16 -> PG 19 / Redis 7 -> Redis 8）
const sortedCandidates = computed(() =>
  candidates.value.slice().sort((a, b) => {
    const aSame = a.pool_id === props.sourceNode.pool_id ? 0 : 1;
    const bSame = b.pool_id === props.sourceNode.pool_id ? 0 : 1;
    if (aSame !== bSame) return aSame - bSame;
    return a.id - b.id;
  }),
);

const allSelected = computed(
  () => props.boundApps.length > 0 && selectedAppIds.value.length === props.boundApps.length,
);

function toggleAllApps() {
  if (allSelected.value) {
    selectedAppIds.value = [];
  } else {
    selectedAppIds.value = props.boundApps.map((a) => a.app_id);
  }
}

function toggleApp(appId: number) {
  if (selectedAppIds.value.includes(appId)) {
    selectedAppIds.value = selectedAppIds.value.filter((id) => id !== appId);
  } else {
    selectedAppIds.value = [...selectedAppIds.value, appId];
  }
}

async function loadCandidates() {
  loadingCandidates.value = true;
  try {
    const engine = props.sourceNode.engine_type === 'redis' ? 'redis' : 'pg';
    const res = await listDataPoolsApi({ engine_type: engine });
    const list = (res.nodes || []).filter(
      (n) => n.id !== props.sourceNode.id && n.engine_type === engine && n.status === 'online',
    );
    candidates.value = list;
    const preferred =
      list.find((n) => n.pool_id === props.sourceNode.pool_id) || list[0] || null;
    targetNodeId.value = preferred ? preferred.id : 0;
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载可选目标数据集群失败');
  } finally {
    loadingCandidates.value = false;
  }
}

watch(
  () => [props.open, props.sourceNode.id, props.initialAppId] as const,
  ([isOpen]) => {
    if (!isOpen) return;
    if (props.initialAppId && props.boundApps.some((a) => a.app_id === props.initialAppId)) {
      selectedAppIds.value = [props.initialAppId];
      drainSource.value = false;
    } else {
      selectedAppIds.value = props.boundApps.map((a) => a.app_id);
      drainSource.value = true;
    }
    void loadCandidates();
  },
  { immediate: true },
);

async function submitMigration() {
  if (!targetNodeId.value) {
    toast.error('请先选择在线的目标数据集群');
    return;
  }
  if (selectedAppIds.value.length === 0) {
    toast.error('请至少勾选一个待迁移应用');
    return;
  }
  submitting.value = true;
  try {
    const res = await migrateDataNodeAppsApi(props.sourceNode.id, {
      target_node_id: targetNodeId.value,
      app_ids: allSelected.value ? undefined : selectedAppIds.value,
      drain_source: drainSource.value,
    });
    toast.success(res.message || '平滑迁移任务已提交');
    emit('started');
    emit('close');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '发起数据集群平滑迁移失败');
  } finally {
    submitting.value = false;
  }
}
</script>

<template>
  <BaseModal
    :open="open"
    :title="`平滑迁移应用：${sourceNode.name}`"
    subtitle="同数据池跨集群升级（如 PG 16 → PG 19）或跨同引擎数据池搬迁，全程自动逐表校验与失败回退"
    width="lg"
    @close="emit('close')"
  >
    <div class="flex flex-col gap-4">
      <div
        class="rounded-lg border px-3.5 py-2.5 text-xs leading-relaxed flex items-start gap-2.5"
        style="border-color: var(--border-line); background: var(--bg-subtle); color: var(--text-secondary)"
      >
        <ShieldCheck class="w-4 h-4 shrink-0 mt-0.5" style="color: var(--accent)" />
        <div>
          算力容器保持在原计算池不搬家；后台串行依次迁移每个应用的
          <strong>{{ sourceNode.engine_type === 'pg' ? '独立 PostgreSQL Schema（含表结构、数据、索引、约束、序列与行数校验）' : '内置 Redis KV 数据与 TTL' }}</strong>
          ，任一阶段失败自动重试并无损回退。等源集群绑定应用归零后，即可安全停机下线旧集群。
        </div>
      </div>

      <FormField label="目标数据集群（仅显示同引擎且在线集群）" required>
        <div v-if="loadingCandidates" class="text-xs py-2" style="color: var(--text-muted)">
          正在加载可用目标集群...
        </div>
        <div
          v-else-if="sortedCandidates.length === 0"
          class="rounded-md border px-3 py-2.5 text-xs"
          style="border-color: var(--border-line); color: var(--warn)"
        >
          当前暂无其他在线的同引擎数据集群。请先在同一数据池（{{ sourceNode.pool_slug }}）内新建一个目标版本集群（如
          {{ sourceNode.engine_type === 'pg' ? 'postgres:19-alpine' : 'redis:8-alpine' }}）并确认在线后再发起迁移。
        </div>
        <select v-else v-model.number="targetNodeId" class="deck-select font-mono-num">
          <option v-for="c in sortedCandidates" :key="c.id" :value="c.id">
            {{ c.pool_id === sourceNode.pool_id ? '[同数据池] ' : `[跨池 ${c.pool_slug}] ` }}{{ c.name }} ({{ c.endpoint_preview || `#${c.id}` }})
          </option>
        </select>
      </FormField>

      <div class="flex flex-col gap-2">
        <div class="flex items-center justify-between text-xs">
          <span class="font-medium">选择待迁移应用（已选 {{ selectedAppIds.length }} / {{ boundApps.length }}）</span>
          <button
            v-if="boundApps.length > 0"
            type="button"
            class="underline cursor-pointer"
            style="color: var(--accent)"
            @click="toggleAllApps"
          >
            {{ allSelected ? '取消全选' : '全选全部应用' }}
          </button>
        </div>
        <div
          class="max-h-48 overflow-y-auto rounded-md border divide-y"
          style="border-color: var(--border-line)"
        >
          <label
            v-for="app in boundApps"
            :key="app.app_id"
            class="flex items-center justify-between gap-2 px-3 py-2 text-xs cursor-pointer hover:opacity-90"
          >
            <span class="flex items-center gap-2 font-mono-num min-w-0">
              <input
                type="checkbox"
                :checked="selectedAppIds.includes(app.app_id)"
                @change="toggleApp(app.app_id)"
              />
              <span class="font-medium truncate">{{ app.app_slug }}</span>
              <span style="color: var(--text-muted)">({{ app.workspace_slug }})</span>
            </span>
            <span v-if="sourceNode.engine_type === 'pg'" class="font-mono-num shrink-0" style="color: var(--text-muted)">
              {{ app.pg_schema_name }}
            </span>
          </label>
        </div>
      </div>

      <label
        class="flex items-start gap-2 rounded-md border px-3 py-2.5 text-xs cursor-pointer"
        style="border-color: var(--border-line); background: var(--bg-subtle)"
      >
        <input v-model="drainSource" type="checkbox" class="mt-0.5" />
        <span>
          <strong>迁移前自动将源集群切换为「排空（draining）」状态</strong>
          <span class="block mt-0.5" style="color: var(--text-muted)">
            推荐勾选：排空后新创建的应用将立刻全部落到新集群，避免一边迁移老应用一边又进来新应用。
          </span>
        </span>
      </label>
    </div>

    <template #footer>
      <button type="button" class="deck-btn" @click="emit('close')">取消</button>
      <button
        type="button"
        class="deck-btn deck-btn-primary"
        :disabled="submitting || sortedCandidates.length === 0 || selectedAppIds.length === 0"
        @click="submitMigration"
      >
        <ArrowRightLeft class="w-3.5 h-3.5" />
        {{ submitting ? '正在启动迁移...' : `开始平滑迁移 (${selectedAppIds.length} 个应用)` }}
      </button>
    </template>
  </BaseModal>
</template>
