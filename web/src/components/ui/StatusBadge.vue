<script setup lang="ts">
import { computed } from 'vue';

const props = defineProps<{
  value: string;
  label?: string;
}>();

const tone = computed(() => {
  const v = (props.value || '').toLowerCase();
  if (['online', 'running', 'active', 'ok', 'redis', 's3', 'cluster', 'enabled', '1', 'succeeded'].includes(v)) {
    return { bg: 'var(--ok-soft)', color: 'var(--ok)' };
  }
  if (v === 'static') {
    return { bg: 'var(--info-soft)', color: 'var(--info)' };
  }
  if (v === 'sleeping') {
    return { bg: 'var(--sleep-soft)', color: 'var(--sleep)' };
  }
  if (['deploying', 'provisioning', 'building_deps', 'k3s-knative', 'super_admin', 'workspace_owner', 'public'].includes(v)) {
    return { bg: 'var(--accent-soft)', color: 'var(--accent)' };
  }
  if (['pending', 'draining', 'migrating', 'whitelist'].includes(v)) {
    return { bg: 'var(--warn-soft)', color: 'var(--warn)' };
  }
  if (['offline', 'error', 'failed', 'revoked', 'overdue', 'frozen', 'rolled_back'].includes(v)) {
    return { bg: 'var(--danger-soft)', color: 'var(--danger)' };
  }
  // created / disabled / superseded / docker 等未活跃或中性状态使用独立石板灰，与休眠中、警告色明确区分
  return { bg: 'var(--bg-subtle)', color: 'var(--text-secondary)' };
});

const displayText = computed(() => {
  if (props.label) return props.label;
  const map: Record<string, string> = {
    online: '在线',
    enabled: '已启用',
    disabled: '未启用',
    offline: '离线',
    draining: '排水中',
    provisioning: '创建中',
    running: '运行中',
    static: '静态托管',
    sleeping: '休眠中',
    created: '已创建',
    deploying: '发布中',
    migrating: '迁移中',
    succeeded: '已成功',
    rolled_back: '已自动回退',
    error: '异常',
    active: '生效中',
    superseded: '已替换',
    failed: '失败',
    super_admin: '超级管理员',
    user: '普通用户',
    workspace_owner: '空间所有者',
    developer: '开发者',
    viewer: '只读成员',
    public: '公开',
    whitelist: '白名单',
    admin_only: '仅超管',
    'k3s-knative': 'K3s 弹性',
    docker: 'Docker 单机',
  };
  return map[props.value] || props.value;
});
</script>

<template>
  <span
    class="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-[12px] font-medium leading-tight whitespace-nowrap"
    :style="{ background: tone.bg, color: tone.color }"
  >
    <span
      class="w-1.5 h-1.5 rounded-full"
      :class="{ 'animate-pulse': ['provisioning', 'deploying', 'migrating'].includes((props.value || '').toLowerCase()) }"
      :style="{ background: tone.color }"
    />
    {{ displayText }}
  </span>
</template>
