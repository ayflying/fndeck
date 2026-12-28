<script setup lang="ts">
import { ref } from 'vue';
import { Check, Copy } from 'lucide-vue-next';

const props = defineProps<{
  title: string;
  lang: string;
  code: string;
}>();

const copied = ref(false);
let timer: ReturnType<typeof setTimeout> | null = null;

async function copyCode() {
  try {
    await navigator.clipboard.writeText(props.code);
  } catch {
    const el = document.createElement('textarea');
    el.value = props.code;
    el.style.position = 'fixed';
    el.style.opacity = '0';
    document.body.appendChild(el);
    el.select();
    document.execCommand('copy');
    document.body.removeChild(el);
  }
  copied.value = true;
  if (timer) clearTimeout(timer);
  timer = setTimeout(() => {
    copied.value = false;
  }, 1800);
}
</script>

<template>
  <div class="doc-code-card">
    <div class="doc-code-head">
      <div class="doc-code-meta">
        <span class="doc-code-lang">{{ lang }}</span>
        <span class="doc-code-title">{{ title }}</span>
      </div>
      <button type="button" class="doc-copy-btn" @click="copyCode">
        <Check v-if="copied" class="size-3.5" />
        <Copy v-else class="size-3.5" />
        <span>{{ copied ? '已复制' : '复制代码' }}</span>
      </button>
    </div>
    <pre class="doc-code-pre"><code>{{ code }}</code></pre>
  </div>
</template>

<style scoped>
.doc-code-card {
  border: 1px solid #e2e8f0;
  border-radius: 12px;
  background: #f8fafc;
  overflow: hidden;
}

.doc-code-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 14px;
  background: #f1f5f9;
  border-bottom: 1px solid #e2e8f0;
}

.doc-code-meta {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.doc-code-lang {
  display: inline-flex;
  align-items: center;
  padding: 2px 7px;
  border-radius: 5px;
  background: #dbeafe;
  color: #1d4ed8;
  font-size: 11px;
  font-weight: 600;
  text-transform: uppercase;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  flex-shrink: 0;
}

.doc-code-title {
  font-size: 12.5px;
  font-weight: 600;
  color: #334155;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.doc-copy-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 5px 10px;
  border-radius: 7px;
  border: 1px solid #cbd5e1;
  background: #ffffff;
  color: #334155;
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  flex-shrink: 0;
  transition: border-color 0.15s ease, color 0.15s ease, background-color 0.15s ease;
}

.doc-copy-btn:hover {
  border-color: #2563eb;
  color: #1d4ed8;
  background: #eff6ff;
}

.doc-code-pre {
  margin: 0;
  padding: 16px;
  overflow-x: auto;
  font-size: 12.5px;
  line-height: 1.65;
  color: #0f172a;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}
</style>
