<script setup lang="ts">
import BaseModal from './BaseModal.vue';

withDefaults(
  defineProps<{
    open: boolean;
    title: string;
    message: string;
    confirmText?: string;
    loading?: boolean;
    danger?: boolean;
  }>(),
  {
    confirmText: '确认执行',
    loading: false,
    danger: true,
  },
);

const emit = defineEmits<{
  (e: 'close'): void;
  (e: 'confirm'): void;
}>();
</script>

<template>
  <BaseModal :open="open" :title="title" width="sm" @close="emit('close')">
    <p class="text-sm leading-relaxed" style="color: var(--text-secondary)">{{ message }}</p>
    <slot />
    <template #footer>
      <button type="button" class="deck-btn" :disabled="loading" @click="emit('close')">取消</button>
      <button
        type="button"
        :class="['deck-btn', danger ? 'deck-btn-danger' : 'deck-btn-primary']"
        :disabled="loading"
        @click="emit('confirm')"
      >
        {{ loading ? '处理中...' : confirmText }}
      </button>
    </template>
  </BaseModal>
</template>
