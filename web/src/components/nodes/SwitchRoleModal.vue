<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { ArrowLeftRight } from 'lucide-vue-next';
import type { DataNodeMemberDetail } from '@/types/api';
import { switchDataNodeRoleApi } from '@/api/datapools';
import { useToast } from '@/composables/useToast';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';

const props = defineProps<{
  open: boolean;
  nodeId: number;
  nodeName: string;
  member: DataNodeMemberDetail | null;
  allMembers: DataNodeMemberDetail[];
}>();

const emit = defineEmits<{
  close: [];
  switched: [];
}>();

const toast = useToast();
const submitting = ref(false);
const targetMasterAddr = ref('');

const isCurrentlyMaster = computed(() => props.member?.role === 'master');
const targetRole = computed<'master' | 'replica'>(() => (isCurrentlyMaster.value ? 'replica' : 'master'));

/** 转为从副本时可跟随的其余在线主分片列表 */
const availableMasters = computed(() =>
  props.allMembers.filter(
    (m) => m.role === 'master' && m.addr !== props.member?.addr && m.status === 'online',
  ),
);

watch(
  () => [props.open, props.member?.addr] as const,
  ([isOpen]) => {
    if (!isOpen) return;
    targetMasterAddr.value = '';
  },
);

async function handleSubmit() {
  if (!props.member) return;
  submitting.value = true;
  try {
    const res = await switchDataNodeRoleApi(props.nodeId, {
      addr: props.member.addr,
      target_role: targetRole.value,
      target_master_addr: targetRole.value === 'replica' ? targetMasterAddr.value || undefined : undefined,
    });
    toast.success(res.message || '成员角色已在线切换');
    emit('switched');
    emit('close');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '切换成员角色失败');
  } finally {
    submitting.value = false;
  }
}
</script>

<template>
  <BaseModal
    :open="open"
    :title="isCurrentlyMaster ? '主分片切换为从副本（副分片）' : '从副本提升为主分片'"
    :subtitle="member ? `集群：${nodeName} · 目标成员：${member.addr}` : ''"
    width="sm"
    @close="emit('close')"
  >
    <div v-if="member" class="flex flex-col gap-3.5">
      <div
        class="rounded-md border px-3 py-2.5 text-xs leading-relaxed"
        style="border-color: var(--border-line); background: var(--bg-subtle); color: var(--text-secondary)"
      >
        <template v-if="isCurrentlyMaster">
          将对 <code class="font-mono-num font-semibold">{{ member.addr }}</code> 在线执行
          <code class="font-mono-num">CLUSTER REPLICATE</code>，无需重启容器即可秒切为从副本。
          <span v-if="member.slots" class="block mt-1 font-medium" style="color: var(--danger)">
            注意：该主分片当前仍持有槽位 [{{ member.slots }}]，为防止丢数据，需先迁空槽位后才能转为从副本。
          </span>
        </template>
        <template v-else>
          将对从副本 <code class="font-mono-num font-semibold">{{ member.addr }}</code> 执行
          <code class="font-mono-num">CLUSTER FAILOVER</code> 提升为主分片并接管原主槽位（若原主已离线则自动接管）。
        </template>
      </div>

      <FormField
        v-if="isCurrentlyMaster"
        label="跟随目标主分片"
        hint="留空由系统自动选择当前副本数最少的在线主分片"
      >
        <select v-model="targetMasterAddr" class="deck-select">
          <option value="">自动选择（副本数最少的主分片）</option>
          <option v-for="m in availableMasters" :key="m.addr" :value="m.addr">
            {{ m.addr }}{{ m.slots ? ` [${m.slots}]` : ' (0 槽)' }}
          </option>
        </select>
      </FormField>
    </div>

    <template #footer>
      <button type="button" class="deck-btn" :disabled="submitting" @click="emit('close')">取消</button>
      <button
        type="button"
        class="deck-btn deck-btn-primary"
        :disabled="submitting || !member || (isCurrentlyMaster && availableMasters.length === 0)"
        @click="handleSubmit"
      >
        <ArrowLeftRight class="w-3.5 h-3.5" />
        {{ submitting ? '切换中...' : isCurrentlyMaster ? '确认转为从副本' : '确认提升为主分片' }}
      </button>
    </template>
  </BaseModal>
</template>
