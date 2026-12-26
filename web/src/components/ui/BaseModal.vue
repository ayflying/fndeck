<script setup lang="ts">
import { onMounted, onUnmounted } from 'vue';
import { X } from 'lucide-vue-next';

const props = withDefaults(
  defineProps<{
    open: boolean;
    title: string;
    subtitle?: string;
    width?: 'sm' | 'md' | 'lg' | 'xl';
  }>(),
  {
    subtitle: '',
    width: 'md',
  },
);

const emit = defineEmits<{
  (e: 'close'): void;
}>();

// 仅当按下与抬起均发生在遮罩本身时才关闭弹框，防止框内拖选文字或滑动鼠标越过边界时误关弹框
let pointerDownOnBackdrop = false;

function handleBackdropPointerDown(ev: PointerEvent) {
  pointerDownOnBackdrop = ev.target === ev.currentTarget;
}

function handleBackdropClick(ev: MouseEvent) {
  const shouldClose = pointerDownOnBackdrop && ev.target === ev.currentTarget;
  pointerDownOnBackdrop = false;
  if (shouldClose) {
    emit('close');
  }
}

// 移动端默认占满可用宽度，桌面端（>=640px）严格按档位定宽，避免 sm:w-auto 导致表单弹框被压窄
const widthClassMap: Record<string, string> = {
  sm: 'sm:w-[460px]',
  md: 'sm:w-[580px]',
  lg: 'sm:w-[740px]',
  xl: 'sm:w-[900px]',
};

function handleKeydown(ev: KeyboardEvent) {
  if (ev.key === 'Escape' && props.open) {
    emit('close');
  }
}

onMounted(() => window.addEventListener('keydown', handleKeydown));
onUnmounted(() => window.removeEventListener('keydown', handleKeydown));
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/55 p-4 backdrop-blur-[2px]"
      @pointerdown="handleBackdropPointerDown"
      @click.self="handleBackdropClick"
    >
      <div
        :class="[
          widthClassMap[width],
          'max-w-full w-full max-h-[calc(100dvh-2rem)] sm:max-h-[88vh] flex flex-col rounded-lg border shadow-2xl overflow-hidden',
        ]"
        style="background: var(--bg-surface); border-color: var(--border-strong)"
      >
        <div
          class="flex items-start justify-between gap-4 px-5 py-4 border-b shrink-0"
          style="border-color: var(--border-line)"
        >
          <div class="min-w-0">
            <h3 class="text-[15px] font-semibold leading-snug" style="color: var(--text-primary)">
              {{ title }}
            </h3>
            <p v-if="subtitle" class="mt-0.5 text-xs" style="color: var(--text-muted)">
              {{ subtitle }}
            </p>
          </div>
          <button
            type="button"
            class="p-1 rounded hover:opacity-80 cursor-pointer"
            style="color: var(--text-muted)"
            @click="emit('close')"
          >
            <X class="w-4 h-4" />
          </button>
        </div>

        <div class="p-5 overflow-y-auto flex-1">
          <slot />
        </div>

        <div
          v-if="$slots.footer"
          class="flex items-center justify-end gap-2.5 px-5 py-3.5 border-t shrink-0"
          style="border-color: var(--border-line); background: var(--bg-subtle)"
        >
          <slot name="footer" />
        </div>
      </div>
    </div>
  </Teleport>
</template>
