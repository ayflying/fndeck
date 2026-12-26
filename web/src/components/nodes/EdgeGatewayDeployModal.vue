<script setup lang="ts">
import { computed } from 'vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import CopyBlock from '@/components/ui/CopyBlock.vue';

export interface GatewayTokenInfo {
  gateway_uid: string;
  gateway_token: string;
  connect_path: string;
  name: string;
}

const props = defineProps<{
  open: boolean;
  tokenInfo: GatewayTokenInfo | null;
}>();

const emit = defineEmits<{
  (e: 'close'): void;
}>();

// 自动推导当前控制台对应的 Hub 边缘网关控制长连接地址（HTTPS 下自动走 wss://）
const hubGatewayWsUrl = computed(() => {
  const path = props.tokenInfo?.connect_path || '/gateway/connect';
  return `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}${path}`;
});

const dockerComposeSnippet = computed(() => {
  const info = props.tokenInfo;
  if (!info) return '';
  return `services:
  fndeck-gateway:
    image: ghcr.io/ayflying/fndeck-gateway:latest
    restart: unless-stopped
    ports:
      - "8000:8000"
    environment:
      TZ: Asia/Shanghai
      FNDECK_HUB_WS_URL: "${hubGatewayWsUrl.value}"
      FNDECK_GATEWAY_UID: "${info.gateway_uid}"
      FNDECK_GATEWAY_TOKEN: "${info.gateway_token}"
      FNDECK_LISTEN_ADDR: ":8000"`;
});

const dockerRunSnippet = computed(() => {
  const info = props.tokenInfo;
  if (!info) return '';
  return `docker run -d --name fndeck-gateway-${info.gateway_uid} --restart unless-stopped \\
  -p 8000:8000 \\
  -e FNDECK_HUB_WS_URL="${hubGatewayWsUrl.value}" \\
  -e FNDECK_GATEWAY_UID="${info.gateway_uid}" \\
  -e FNDECK_GATEWAY_TOKEN="${info.gateway_token}" \\
  ghcr.io/ayflying/fndeck-gateway:latest`;
});
</script>

<template>
  <BaseModal
    :open="open"
    :title="`边缘网关「${tokenInfo?.name || ''}」一键部署清单`"
    @close="emit('close')"
  >
    <div v-if="tokenInfo" class="flex flex-col gap-3.5">
      <div class="text-xs p-3 rounded-md" style="background: var(--accent-soft); color: var(--text-primary)">
        令牌仅在本次完整展示一次。边缘网关完全无需数据库和 Redis 凭据，启动连上 Hub 后将自动接收全内存路由与联防封禁快照，且 Hub 会自动通知所有 Agent 与其建连。
      </div>
      <CopyBlock label="Docker Compose（推荐）" :content="dockerComposeSnippet" />
      <CopyBlock label="Docker Run 快速启动" :content="dockerRunSnippet" />
      <div class="flex justify-end pt-2">
        <button type="button" class="deck-btn deck-btn-primary" @click="emit('close')">我已保存</button>
      </div>
    </div>
  </BaseModal>
</template>
