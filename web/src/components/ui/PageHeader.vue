<script setup lang="ts">
import { ArrowLeft } from 'lucide-vue-next';

defineProps<{
  title: string;
  subtitle?: string;
  backTo?: string;
}>();
</script>

<template>
  <div class="w-full flex flex-wrap items-center justify-between gap-3 mb-4">
    <div class="flex items-center gap-3 min-w-0">
      <RouterLink
        v-if="backTo"
        :to="backTo"
        class="deck-btn deck-btn-sm shrink-0"
        title="返回上级"
      >
        <ArrowLeft class="w-3.5 h-3.5" />
        <span>返回</span>
      </RouterLink>
      <div class="min-w-0">
        <div class="flex items-center gap-2.5 flex-wrap">
          <h1 class="text-lg font-semibold tracking-tight" style="color: var(--text-primary)">
            {{ title }}
          </h1>
          <slot name="badges" />
        </div>
        <p v-if="subtitle" class="text-xs mt-0.5" style="color: var(--text-muted)">
          {{ subtitle }}
        </p>
      </div>
    </div>
    <div class="flex items-center gap-2 flex-wrap">
      <slot name="actions" />
    </div>
  </div>
</template>
