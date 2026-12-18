<script setup lang="ts">
defineProps<{
  title: string;
  description?: string;
}>();
</script>

<template>
  <div class="w-full py-12 px-4 text-center flex flex-col items-center justify-center gap-2">
    <p class="text-sm font-medium" style="color: var(--text-primary)">{{ title }}</p>
    <p v-if="description" class="text-xs" style="color: var(--text-muted)">{{ description }}</p>
    <div v-if="$slots.default" class="mt-2">
      <slot />
    </div>
  </div>
</template>
