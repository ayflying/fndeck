<script setup lang="ts">
import { ref } from 'vue';
import { Check, Copy } from 'lucide-vue-next';

const props = defineProps<{
  content: string;
  label?: string;
  inline?: boolean;
}>();

const copied = ref(false);

async function handleCopy() {
  try {
    await navigator.clipboard.writeText(props.content);
  } catch {
    const ta = document.createElement('textarea');
    ta.value = props.content;
    document.body.appendChild(ta);
    ta.select();
    document.execCommand('copy');
    document.body.removeChild(ta);
  }
  copied.value = true;
  window.setTimeout(() => {
    copied.value = false;
  }, 1500);
}
</script>

<template>
  <span v-if="inline" class="inline-flex items-center gap-1.5 max-w-full">
    <code class="font-mono-num text-xs truncate" style="color: var(--accent)">{{ content }}</code>
    <button
      type="button"
      class="p-1 rounded hover:opacity-80 cursor-pointer shrink-0"
      style="color: var(--text-muted)"
      :title="copied ? '已复制' : '复制'"
      @click.stop="handleCopy"
    >
      <Check v-if="copied" class="w-3.5 h-3.5" style="color: var(--ok)" />
      <Copy v-else class="w-3.5 h-3.5" />
    </button>
  </span>

  <div
    v-else
    class="w-full rounded-md border overflow-hidden"
    style="border-color: var(--border-line); background: var(--bg-subtle)"
  >
    <div
      class="flex items-center justify-between px-3 py-1.5 border-b text-xs"
      style="border-color: var(--border-line); color: var(--text-muted)"
    >
      <span>{{ label || '命令 / 片段' }}</span>
      <button
        type="button"
        class="inline-flex items-center gap-1 font-medium cursor-pointer"
        style="color: var(--accent)"
        @click="handleCopy"
      >
        <Check v-if="copied" class="w-3.5 h-3.5" />
        <Copy v-else class="w-3.5 h-3.5" />
        <span>{{ copied ? '已复制' : '一键复制' }}</span>
      </button>
    </div>
    <pre
      class="p-3 m-0 text-xs font-mono-num overflow-x-auto overflow-y-auto max-h-96 leading-relaxed whitespace-pre-wrap break-all"
      style="color: var(--text-primary)"
    >{{ content }}</pre>
  </div>
</template>
