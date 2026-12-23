<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { EditorState, Compartment } from '@codemirror/state';
import { EditorView, keymap, lineNumbers, highlightActiveLine, drawSelection } from '@codemirror/view';
import { defaultKeymap, indentWithTab } from '@codemirror/commands';
import { defaultHighlightStyle, syntaxHighlighting, indentOnInput, bracketMatching } from '@codemirror/language';
import { searchKeymap, highlightSelectionMatches, openSearchPanel } from '@codemirror/search';
import { javascript } from '@codemirror/lang-javascript';
import { html } from '@codemirror/lang-html';
import { css } from '@codemirror/lang-css';
import { json } from '@codemirror/lang-json';
import { python } from '@codemirror/lang-python';
import { yaml } from '@codemirror/lang-yaml';
import { markdown } from '@codemirror/lang-markdown';

const props = withDefaults(defineProps<{
  modelValue: string;
  fileName?: string;
  language?: string;
  minHeight?: string;
  readonly?: boolean;
}>(), { fileName: '', language: '', minHeight: '360px', readonly: false });
const emit = defineEmits<{ 'update:modelValue': [value: string] }>();

const host = ref<HTMLElement | null>(null);
let view: EditorView | null = null;
const languageCompartment = new Compartment();

function languageExtension(name: string) {
  const ext = name.toLowerCase().split('.').pop() || '';
  if (['js', 'jsx', 'mjs', 'cjs', 'ts', 'tsx', 'vue'].includes(ext)) return javascript({ typescript: ['ts', 'tsx', 'vue'].includes(ext) });
  if (['html', 'htm', 'xml', 'vue'].includes(ext)) return html();
  if (ext === 'css') return css();
  if (ext === 'json') return json();
  if (['py', 'python'].includes(ext)) return python();
  if (['yaml', 'yml'].includes(ext)) return yaml();
  if (['md', 'markdown'].includes(ext)) return markdown();
  return [];
}
const languageName = computed(() => props.language || props.fileName || '');

onMounted(() => {
  if (!host.value) return;
  const updateListener = EditorView.updateListener.of((update) => {
    if (update.docChanged) emit('update:modelValue', update.state.doc.toString());
  });
  view = new EditorView({
    state: EditorState.create({
      doc: props.modelValue,
      extensions: [
        lineNumbers(), highlightActiveLine(), drawSelection(), indentOnInput(), bracketMatching(),
        highlightSelectionMatches(), syntaxHighlighting(defaultHighlightStyle, { fallback: true }),
        keymap.of([...defaultKeymap, ...searchKeymap, indentWithTab]), languageCompartment.of(languageExtension(languageName.value)),
        EditorState.readOnly.of(props.readonly), updateListener,
      ],
    }), parent: host.value,
  });
});
watch(() => props.modelValue, (value) => {
  if (!view || value === view.state.doc.toString()) return;
  view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: value } });
});
watch(languageName, (value) => { if (view) view.dispatch({ effects: languageCompartment.reconfigure(languageExtension(value)) }); });
onBeforeUnmount(() => { view?.destroy(); view = null; });
function showSearch() { if (view) openSearchPanel(view); }
defineExpose({ showSearch });
</script>

<template>
  <div ref="host" class="code-mirror-editor" :style="{ minHeight }" @keydown.ctrl.f.prevent="showSearch" @keydown.meta.f.prevent="showSearch" />
</template>

<style scoped>
.code-mirror-editor { width: 100%; overflow: auto; border: 1px solid var(--border-line); border-radius: 6px; background: var(--surface-2); color: var(--text-primary); font-size: 12px; }
.code-mirror-editor :deep(.cm-editor) { min-height: inherit; height: 100%; outline: none; }
.code-mirror-editor :deep(.cm-scroller) { overflow: auto; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; line-height: 1.6; }
.code-mirror-editor :deep(.cm-gutters) { background: color-mix(in srgb, var(--surface-2) 85%, black); border-right: 1px solid var(--border-line); color: var(--text-muted); }
.code-mirror-editor :deep(.cm-activeLine), .code-mirror-editor :deep(.cm-activeLineGutter) { background: color-mix(in srgb, var(--accent-primary) 10%, transparent); }
</style>
