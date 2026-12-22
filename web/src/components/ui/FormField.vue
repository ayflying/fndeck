<script setup lang="ts">
defineProps<{
  label: string;
  required?: boolean;
  hint?: string;
  error?: string;
}>();
</script>

<template>
  <label class="block w-full">
    <div class="flex items-center justify-between gap-2 mb-1">
      <span class="text-xs font-medium" style="color: var(--text-secondary)">
        {{ label }}
        <span v-if="required" class="ml-0.5" style="color: var(--danger)">*</span>
      </span>
      <slot name="extra" />
    </div>
    <slot />
    <p v-if="error" class="mt-1 text-[11px]" style="color: var(--danger)">{{ error }}</p>
    <p v-else-if="hint" class="mt-1 text-[11px]" style="color: var(--text-muted)">{{ hint }}</p>
  </label>
</template>
