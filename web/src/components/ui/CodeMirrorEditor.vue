<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { EditorState, Compartment } from '@codemirror/state';
import { EditorView, keymap, lineNumbers, highlightActiveLine, highlightActiveLineGutter, drawSelection } from '@codemirror/view';
import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands';
import { indentOnInput, bracketMatching, foldGutter, foldKeymap } from '@codemirror/language';
import { searchKeymap, highlightSelectionMatches, openSearchPanel } from '@codemirror/search';
import { oneDark } from '@codemirror/theme-one-dark';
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
  height?: string;
  readonly?: boolean;
}>(), { fileName: '', language: '', minHeight: '420px', height: '', readonly: false });

const emit = defineEmits<{
  'update:modelValue': [value: string];
  save: [];
}>();

const host = ref<HTMLElement | null>(null);
let view: EditorView | null = null;
const languageCompartment = new Compartment();
const readOnlyCompartment = new Compartment();

function languageExtension(name: string) {
  const ext = name.toLowerCase().split('.').pop() || '';
  if (['js', 'jsx', 'mjs', 'cjs', 'ts', 'tsx'].includes(ext)) {
    return javascript({ jsx: ext === 'jsx' || ext === 'tsx', typescript: ext === 'ts' || ext === 'tsx' });
  }
  if (['html', 'htm', 'xml', 'svg', 'vue'].includes(ext)) return html();
  if (['css', 'scss', 'less'].includes(ext)) return css();
  if (['json', 'jsonc'].includes(ext)) return json();
  if (['py', 'python'].includes(ext)) return python();
  if (['yaml', 'yml'].includes(ext)) return yaml();
  if (['md', 'markdown'].includes(ext)) return markdown();
  return [];
}

const languageName = computed(() => props.language || props.fileName || '');

const darkChromeTheme = EditorView.theme({
  '&': {
    backgroundColor: '#1e222a',
    color: '#abb2bf',
    fontSize: '13px',
  },
  '.cm-scroller': {
    fontFamily: "ui-monospace, SFMono-Regular, 'JetBrains Mono', 'Cascadia Code', Menlo, Consolas, monospace",
    lineHeight: '1.65',
  },
  '.cm-gutters': {
    backgroundColor: '#181b22',
    color: '#636d83',
    borderRight: '1px solid #2c323c',
  },
  '.cm-activeLine': {
    backgroundColor: 'rgba(99, 123, 156, 0.14)',
  },
  '.cm-activeLineGutter': {
    backgroundColor: '#232834',
    color: '#d7dae0',
  },
}, { dark: true });

onMounted(() => {
  if (!host.value) return;
  const updateListener = EditorView.updateListener.of((update) => {
    if (update.docChanged) emit('update:modelValue', update.state.doc.toString());
  });
  view = new EditorView({
    state: EditorState.create({
      doc: props.modelValue,
      extensions: [
        lineNumbers(),
        foldGutter(),
        highlightActiveLine(),
        highlightActiveLineGutter(),
        drawSelection(),
        history(),
        indentOnInput(),
        bracketMatching(),
        highlightSelectionMatches(),
        oneDark,
        darkChromeTheme,
        keymap.of([
          {
            key: 'Mod-s',
            preventDefault: true,
            run: () => {
              if (!props.readonly) emit('save');
              return true;
            },
          },
          ...defaultKeymap,
          ...historyKeymap,
          ...searchKeymap,
          ...foldKeymap,
          indentWithTab,
        ]),
        languageCompartment.of(languageExtension(languageName.value)),
        readOnlyCompartment.of(EditorState.readOnly.of(props.readonly)),
        updateListener,
      ],
    }),
    parent: host.value,
  });
});

watch(() => props.modelValue, (value) => {
  if (!view || value === view.state.doc.toString()) return;
  view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: value } });
});

watch(languageName, (value) => {
  if (view) view.dispatch({ effects: languageCompartment.reconfigure(languageExtension(value)) });
});

watch(() => props.readonly, (ro) => {
  if (view) view.dispatch({ effects: readOnlyCompartment.reconfigure(EditorState.readOnly.of(ro)) });
});

onBeforeUnmount(() => {
  view?.destroy();
  view = null;
});

function showSearch() {
  if (view) openSearchPanel(view);
}

defineExpose({ showSearch });
</script>

<template>
  <div
    ref="host"
    class="code-mirror-editor"
    :style="height ? { height } : { minHeight }"
    @keydown.ctrl.f.prevent="showSearch"
    @keydown.meta.f.prevent="showSearch"
  />
</template>

<style scoped>
.code-mirror-editor {
  width: 100%;
  overflow: auto;
  border: 1px solid #2c323c;
  border-radius: 8px;
  background: #1e222a;
  color: #abb2bf;
}
.code-mirror-editor :deep(.cm-editor) {
  min-height: inherit;
  height: 100%;
  outline: none;
}
.code-mirror-editor :deep(.cm-scroller) {
  overflow: auto;
}
</style>
