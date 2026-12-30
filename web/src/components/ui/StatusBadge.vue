<script setup lang="ts">
import { computed } from 'vue';
import { resolveStatusMeta } from '@/utils/statusStandard';

const props = defineProps<{
  value: string;
  label?: string;
}>();

const meta = computed(() => resolveStatusMeta(props.value, props.label));
</script>

<template>
  <span
    class="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-[12px] font-medium leading-tight whitespace-nowrap"
    :style="{ background: meta.bg, color: meta.color }"
  >
    <span
      class="w-1.5 h-1.5 rounded-full"
      :class="{ 'animate-pulse': meta.animated }"
      :style="{ background: meta.color }"
    />
    {{ meta.label }}
  </span>
</template>
