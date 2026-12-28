<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue';
import { HelpCircle } from 'lucide-vue-next';

defineProps<{
  label: string;
  required?: boolean;
  hint?: string;
  /** 可选：详细补充说明，将在标签旁渲染紧凑「?」按钮，点击后弹出 Tips，避免长文案撑乱表单 */
  help?: string;
  error?: string;
}>();

const helpOpen = ref(false);
const helpWrapRef = ref<HTMLElement | null>(null);

function handleDocClick(e: MouseEvent) {
  if (!helpOpen.value) return;
  if (helpWrapRef.value && !helpWrapRef.value.contains(e.target as Node)) {
    helpOpen.value = false;
  }
}

function handleKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && helpOpen.value) {
    helpOpen.value = false;
  }
}

onMounted(() => {
  document.addEventListener('click', handleDocClick);
  document.addEventListener('keydown', handleKeydown);
});

onBeforeUnmount(() => {
  document.removeEventListener('click', handleDocClick);
  document.removeEventListener('keydown', handleKeydown);
});
</script>

<template>
  <div class="block w-full">
    <div class="flex items-center justify-between gap-2 mb-1">
      <div class="inline-flex items-center gap-1 min-w-0">
        <span class="text-xs font-medium" style="color: var(--text-secondary)">
          {{ label }}
          <span v-if="required" class="ml-0.5" style="color: var(--danger)">*</span>
        </span>
        <span v-if="help" ref="helpWrapRef" class="relative inline-flex items-center shrink-0">
          <button
            type="button"
            class="inline-flex items-center justify-center rounded-full p-0.5 cursor-pointer transition-colors hover:opacity-80"
            :style="{ color: helpOpen ? 'var(--accent)' : 'var(--text-muted)' }"
            :aria-expanded="helpOpen"
            aria-label="查看详细说明"
            @click.prevent.stop="helpOpen = !helpOpen"
          >
            <HelpCircle class="w-3.5 h-3.5" />
          </button>
          <div
            v-if="helpOpen"
            role="tooltip"
            class="absolute left-0 top-full mt-1.5 z-50 w-72 sm:w-80 rounded-lg border px-3 py-2.5 text-xs leading-relaxed whitespace-pre-line shadow-lg"
            style="
              background: var(--bg-surface);
              border-color: var(--border-strong);
              color: var(--text-primary);
            "
            @click.stop
          >
            {{ help }}
          </div>
        </span>
      </div>
      <slot name="extra" />
    </div>
    <slot />
    <p v-if="error" class="mt-1 text-[11px]" style="color: var(--danger)">{{ error }}</p>
    <p v-else-if="hint" class="mt-1 text-[11px]" style="color: var(--text-muted)">{{ hint }}</p>
  </div>
</template>
