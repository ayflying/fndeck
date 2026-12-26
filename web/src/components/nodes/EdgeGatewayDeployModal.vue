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
  const publicUrl = info.public_url?.trim() || 'http://<网关外网IP或域名>:8000';
  return `services:
  fndeck-gateway:
    image: ghcr.io/ayflying/fndeck-gateway:latest
    restart: unless-stopped
    # 若需开启四层 TCP/UDP(KCP) 大端口段（如 30000-39999），建议改为 network_mode: host 并注释 ports
    ports:
      - "8000:8000"
      # - "18443:18443/udp"
    environment:
      TZ: Asia/Shanghai
      FNDECK_HUB_WS_URL: "${hubGatewayWsUrl.value}"
      FNDECK_GATEWAY_UID: "${info.gateway_uid}"
      FNDECK_GATEWAY_TOKEN: "${info.gateway_token}"
      FNDECK_LISTEN_ADDR: ":8000"
      # 推荐直接配置本网关的外网 IP/域名入口，连上 Hub 后会自动上报并推导 Agent 数据隧道与 Peer 地址
      FNDECK_PUBLIC_URL: "${publicUrl}"
      # 可选：WebSocket/L4 独立长连接并发上限（默认 50000）与差量心跳间隔秒数（默认 20s，支持 5~60）
      # FNDECK_MAX_LONG_CONNS: "50000"
      # FNDECK_HEARTBEAT_INTERVAL_SEC: "20"
      # 可选：开启四层裸 TCP / UDP(KCP) 端口池与 NAT 穿透 QUIC UDP 隧道（需放行对应宿主机端口）
      # FNDECK_L4_PORT_RANGE: "30000-39999"
      # FNDECK_QUIC_ADDR: ":18443"
      # 可选：若 Agent 需走独立内网/组网 IP 连接本网关，可显式取消注释覆盖
      # FNDECK_AGENT_WS_URL: "ws://<内网或组网IP>:8000/agent/connect"
      # 可选：前置反代/CDN 可信网段与标准 CDN 源 IP 头（CF-Connecting-IP / True-Client-IP）识别开关
      # FNDECK_TRUSTED_PROXIES: "10.0.0.0/8,172.16.0.0/12"
      # FNDECK_TRUST_CDN_HEADERS: "false"`;
});

const dockerRunSnippet = computed(() => {
  const info = props.tokenInfo;
  if (!info) return '';
  const publicUrl = info.public_url?.trim() || 'http://<网关外网IP或域名>:8000';
  return `docker run -d --name fndeck-gateway-${info.gateway_uid} --restart unless-stopped \\
  -p 8000:8000 \\
  -e FNDECK_HUB_WS_URL="${hubGatewayWsUrl.value}" \\
  -e FNDECK_GATEWAY_UID="${info.gateway_uid}" \\
  -e FNDECK_GATEWAY_TOKEN="${info.gateway_token}" \\
  -e FNDECK_PUBLIC_URL="${publicUrl}" \\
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
        令牌仅在本次完整展示一次。边缘网关完全无需数据库和 Redis 凭据，只需在下方编排中填入该网关的 <code class="font-mono-num">FNDECK_PUBLIC_URL</code>（外网 IP 或域名，未填也会自动探测本机 IP + 监听端口上报），启动连上 Hub 后即自动启用 gzip 压缩与哈希判重同步路由快照、联防黑名单并调度所有 Agent 按需建连。如需承载游戏/实时服务的四层 TCP/UDP(KCP) 端口，可取消注释 <code class="font-mono-num">FNDECK_L4_PORT_RANGE</code> 与 <code class="font-mono-num">FNDECK_QUIC_ADDR</code>。
      </div>
      <CopyBlock label="Docker Compose（推荐）" :content="dockerComposeSnippet" />
      <CopyBlock label="Docker Run 快速启动" :content="dockerRunSnippet" />
      <div class="flex justify-end pt-2">
        <button type="button" class="deck-btn deck-btn-primary" @click="emit('close')">我已保存</button>
      </div>
    </div>
  </BaseModal>
</template>
