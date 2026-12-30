<script setup lang="ts">
import { computed } from 'vue';
import BaseModal from '@/components/ui/BaseModal.vue';
import CopyBlock from '@/components/ui/CopyBlock.vue';

export interface GatewayTokenInfo {
  gateway_uid: string;
  gateway_token: string;
  connect_path: string;
  name: string;
  public_url?: string;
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
  const publicUrl = info.public_url?.trim() || '';
  const publicUrlLine = publicUrl
    ? `      FNDECK_PUBLIC_URL: "${publicUrl}"`
    : `      # 可选：若挂载独立公网域名/反代入口可取消注释，留空则自动上报本机全部物理与组网 IP 池\n      # FNDECK_PUBLIC_URL: "https://gw.example.com"`;
  return `services:
  fndeck-gateway:
    image: ghcr.io/ayflying/fndeck-gateway:latest
    container_name: fndeck-gateway-${info.gateway_uid.slice(-6)}
    restart: unless-stopped
    # 推荐使用 host 网络，自动采集宿主机局域网与虚拟组网 IP 池供 Agent 并发测速择优直连
    network_mode: host
    # 挂载宿主机 Docker Socket 以支持控制台一键与自动滚动更新（无需自动更新可移除此项）
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
    environment:
      TZ: Asia/Shanghai
      # 仅需填写任意 1 个 Hub 地址，连上后自动发现全集群 Hub 并断线 300ms 自动接力
      FNDECK_HUB_WS_URL: "${hubGatewayWsUrl.value}"
      FNDECK_GATEWAY_UID: "${info.gateway_uid}"
      FNDECK_GATEWAY_TOKEN: "${info.gateway_token}"
      FNDECK_LISTEN_ADDR: ":18080"
${publicUrlLine}`;
});

const dockerRunSnippet = computed(() => {
  const info = props.tokenInfo;
  if (!info) return '';
  const publicUrl = info.public_url?.trim() || '';
  const publicFlag = publicUrl ? ` \\\n  -e FNDECK_PUBLIC_URL="${publicUrl}"` : '';
  return `docker run -d --name fndeck-gateway-${info.gateway_uid.slice(-6)} --restart unless-stopped \\
  --network host \\
  -v /var/run/docker.sock:/var/run/docker.sock \\
  -e TZ=Asia/Shanghai \\
  -e FNDECK_HUB_WS_URL="${hubGatewayWsUrl.value}" \\
  -e FNDECK_GATEWAY_UID="${info.gateway_uid}" \\
  -e FNDECK_GATEWAY_TOKEN="${info.gateway_token}" \\
  -e FNDECK_LISTEN_ADDR=":18080"${publicFlag} \\
  ghcr.io/ayflying/fndeck-gateway:latest`;
});
</script>

<template>
  <BaseModal
    :open="open"
    :title="`边缘网关「${tokenInfo?.name || ''}」一键部署清单`"
    width="lg"
    @close="emit('close')"
  >
    <div v-if="tokenInfo" class="flex flex-col gap-3.5">
      <div class="text-xs p-3 rounded-md leading-relaxed" style="background: var(--accent-soft); color: var(--text-primary)">
        令牌仅在本次完整展示一次。边缘网关完全无需数据库和 Redis，也只需填写<b>任意 1 个 Hub 地址</b>：默认使用 <code class="font-mono-num">network_mode: host</code> 自动采集宿主机物理与组网 IP 池并上报 Hub，Hub 会自动同步全集群 Hub 候选池并下发多路径地址供全网 Agent 并发测速择优直连。
      </div>
      <CopyBlock label="Docker Compose（推荐）" :content="dockerComposeSnippet" />
      <CopyBlock label="Docker Run 快速启动" :content="dockerRunSnippet" />
      <div class="flex justify-end pt-2">
        <button type="button" class="deck-btn deck-btn-primary" @click="emit('close')">我已保存</button>
      </div>
    </div>
  </BaseModal>
</template>
