<script lang="ts">
import { ref } from 'vue';

// 全局共享当前展开的提示气泡 ID，确保页面同一时刻最多打开一个问号说明气泡
const activeTipId = ref<number | null>(null);
let nextTipSeq = 1;
</script>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref as localRef } from 'vue';
import { HelpCircle, X } from 'lucide-vue-next';

const props = withDefaults(
  defineProps<{
    title?: string;
    lines: string[];
    example?: string;
    ariaLabel?: string;
  }>(),
  {
    title: '',
    example: '',
    ariaLabel: '查看参数说明',
  },
);

const tipId = nextTipSeq++;
const triggerRef = localRef<HTMLButtonElement | null>(null);
const popoverRef = localRef<HTMLDivElement | null>(null);
const popoverStyle = localRef<Record<string, string>>({});

const isOpen = computed(() => activeTipId.value === tipId);

function updatePosition() {
  const trigger = triggerRef.value;
  if (!trigger) return;
  const rect = trigger.getBoundingClientRect();
  const maxWidth = Math.min(320, window.innerWidth - 24);
  const estHeight = popoverRef.value?.offsetHeight || 160;

  let left = rect.left + rect.width / 2 - maxWidth / 2;
  left = Math.max(12, Math.min(left, window.innerWidth - maxWidth - 12));

  const spaceBelow = window.innerHeight - rect.bottom;
  const placeTop = spaceBelow < estHeight + 16 && rect.top > estHeight + 16;
  const top = placeTop ? Math.max(12, rect.top - estHeight - 8) : rect.bottom + 8;

  popoverStyle.value = {
    position: 'fixed',
    top: `${Math.round(top)}px`,
    left: `${Math.round(left)}px`,
    width: `${Math.round(maxWidth)}px`,
    zIndex: '80',
  };
}

function toggle() {
  if (isOpen.value) {
    activeTipId.value = null;
    return;
  }
  activeTipId.value = tipId;
  void nextTick(() => {
    updatePosition();
    void nextTick(() => updatePosition());
  });
}

function close() {
  if (isOpen.value) {
    activeTipId.value = null;
  }
}

function onPointerDown(e: PointerEvent) {
  if (!isOpen.value) return;
  const target = e.target as Node | null;
  if (triggerRef.value?.contains(target) || popoverRef.value?.contains(target)) {
    return;
  }
  close();
}

function onKeyDown(e: KeyboardEvent) {
  if (e.key === 'Escape' && isOpen.value) {
    close();
  }
}

function onViewportChange() {
  if (isOpen.value) {
    updatePosition();
  }
}

onMounted(() => {
  window.addEventListener('pointerdown', onPointerDown, true);
  window.addEventListener('keydown', onKeyDown);
  window.addEventListener('resize', onViewportChange);
  window.addEventListener('scroll', onViewportChange, true);
});

onBeforeUnmount(() => {
  if (isOpen.value) {
    activeTipId.value = null;
  }
  window.removeEventListener('pointerdown', onPointerDown, true);
  window.removeEventListener('keydown', onKeyDown);
  window.removeEventListener('resize', onViewportChange);
  window.removeEventListener('scroll', onViewportChange, true);
});
</script>

<template>
  <button
    ref="triggerRef"
    type="button"
    class="inline-flex items-center justify-center rounded-full p-0.5 transition-colors cursor-pointer align-middle focus:outline-none"
    :style="{ color: isOpen ? 'var(--accent)' : 'var(--text-muted)' }"
    :aria-label="ariaLabel"
    :aria-expanded="isOpen"
    @click.stop.prevent="toggle"
  >
    <HelpCircle class="w-3.5 h-3.5" />
  </button>

  <Teleport to="body">
    <div
      v-if="isOpen"
      ref="popoverRef"
      role="dialog"
      class="rounded-lg border shadow-lg p-3 text-left text-xs leading-relaxed"
      :style="{
        ...popoverStyle,
        background: 'var(--bg-surface)',
        borderColor: 'var(--border-line)',
        color: 'var(--text-secondary)',
      }"
      @click.stop
    >
      <div class="flex items-start justify-between gap-2 mb-1.5" v-if="title">
        <span class="font-semibold text-xs" style="color: var(--text-primary)">{{ title }}</span>
        <button
          type="button"
          class="p-0.5 rounded hover:opacity-80 cursor-pointer shrink-0"
          style="color: var(--text-muted)"
          aria-label="关闭说明"
          @click="close"
        >
          <X class="w-3.5 h-3.5" />
        </button>
      </div>
      <div class="space-y-1">
        <p v-for="(line, idx) in lines" :key="idx" class="m-0">
          {{ line }}
        </p>
      </div>
      <div
        v-if="example"
        class="mt-2 rounded px-2 py-1.5 text-[11px] font-mono-num"
        style="background: var(--bg-subtle); color: var(--text-primary)"
      >
        {{ example }}
      </div>
    </div>
  </Teleport>
</template>
