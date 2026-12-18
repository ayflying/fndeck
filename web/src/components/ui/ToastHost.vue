<script setup lang="ts">
import { useToast } from '@/composables/useToast';
import { X } from 'lucide-vue-next';

const { toasts, remove } = useToast();

function styleFor(kind: string) {
  if (kind === 'success') return { borderColor: 'var(--ok)', color: 'var(--ok)' };
  if (kind === 'error') return { borderColor: 'var(--danger)', color: 'var(--danger)' };
  return { borderColor: 'var(--accent)', color: 'var(--accent)' };
}
</script>

<template>
  <div class="fixed top-4 right-4 z-[60] flex flex-col gap-2 w-80 max-w-[90vw] pointer-events-none">
    <div
      v-for="item in toasts"
      :key="item.id"
      class="pointer-events-auto flex items-start justify-between gap-2 px-3.5 py-2.5 rounded-md border-l-4 border shadow-lg text-xs"
      style="background: var(--bg-surface); border-color: var(--border-strong); color: var(--text-primary)"
      :style="{ borderLeftColor: styleFor(item.kind).borderColor }"
    >
      <span class="leading-relaxed break-words">{{ item.message }}</span>
      <button
        type="button"
        class="p-0.5 opacity-60 hover:opacity-100 cursor-pointer shrink-0"
        @click="remove(item.id)"
      >
        <X class="w-3.5 h-3.5" />
      </button>
    </div>
  </div>
</template>
