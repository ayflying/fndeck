<script setup lang="ts">
import { onMounted } from 'vue';
import { loadPublicSiteConfig } from '@/composables/useSiteConfig';

onMounted(() => {
  void loadPublicSiteConfig();
});
</script>

<template>
  <RouterView />
</template>
