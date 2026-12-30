<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue';
import { KeyRound, RefreshCw } from 'lucide-vue-next';
import type { HubInstanceItem, IssueHubJoinTokenRes } from '@/types/api';
import { issueHubJoinTokenApi } from '@/api/nodes';
import { useToast } from '@/composables/useToast';
import { buildManualHubManifest, buildQuickHubJoinManifest } from '@/utils/hubManifest';
import BaseModal from '@/components/ui/BaseModal.vue';
import FormField from '@/components/ui/FormField.vue';
import CopyBlock from '@/components/ui/CopyBlock.vue';

const props = defineProps<{
  open: boolean;
  instances: HubInstanceItem[];
  expectedCount: number;
  hubVersion?: string;
}>();

const emit = defineEmits<{
  (e: 'close'): void;
}>();

const toast = useToast();
const mode = ref<'quick' | 'manual'>('quick');
const issuing = ref(false);
const issuedToken = ref<IssueHubJoinTokenRes | null>(null);

function inferPrimaryHost(): string {
  for (const inst of props.instances) {
    const candidates = [...(inst.peer_urls || []), inst.peer_url || '', inst.id || ''];
    for (const raw of candidates) {
      const trimmed = raw.trim();
      if (!trimmed || trimmed.startsWith('standalone:')) continue;
      try {
        const u = new URL(trimmed);
        if (u.hostname && u.hostname !== 'hub' && u.hostname !== '127.0.0.1' && u.hostname !== 'localhost') {
          return u.hostname;
        }
      } catch {
        // 忽略非标准 URL
      }
    }
  }
  return location.hostname || '10.0.0.11';
}

const form = reactive({
  image: 'ghcr.io/ayflying/fndeck-hub:latest',
  hostPort: 18000,
  useHostNetwork: true,
  peerHost: '',
  pgAddr: '',
  pgUser: 'fndeck',
  pgDb: 'fndeck',
  redisAddr: '',
  pgOverride: '',
  redisOverride: '',
  role: 'all' as 'all' | 'control',
  replicas: 2,
  publicUrl: '',
  baseDomain: '',
});

watch(
  () => props.open,
  (isOpen) => {
    if (!isOpen) return;
    const primaryHost = inferPrimaryHost();
    if (!form.pgAddr) form.pgAddr = `${primaryHost}:5434`;
    if (!form.redisAddr) form.redisAddr = `${primaryHost}:6381`;
    if (!form.publicUrl) form.publicUrl = `${location.protocol}//${location.host}`;
    if (!form.baseDomain) form.baseDomain = location.hostname || 'fn.example.com';
    form.replicas = Math.max(props.expectedCount || 0, props.instances.length, 1) + 1;
    issuedToken.value = null;
  },
  { immediate: true },
);

async function handleIssueToken() {
  issuing.value = true;
  try {
    issuedToken.value = await issueHubJoinTokenApi({
      ttl_sec: 600,
      pg_host_override: form.pgOverride.trim() || undefined,
      redis_host_override: form.redisOverride.trim() || undefined,
    });
    toast.success('已签发 10 分钟一次性 Hub 入群令牌（用完即焚）');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '签发 Hub 入群令牌失败');
  } finally {
    issuing.value = false;
  }
}

const parsedPg = computed(() => {
  const raw = form.pgAddr.trim() || '10.0.0.11:5434';
  const idx = raw.lastIndexOf(':');
  return idx > 0 ? { host: raw.slice(0, idx), port: raw.slice(idx + 1) || '5432' } : { host: raw, port: '5432' };
});

const parsedRedis = computed(() => {
  const raw = form.redisAddr.trim() || '10.0.0.11:6381';
  const idx = raw.lastIndexOf(':');
  return idx > 0 ? { host: raw.slice(0, idx), port: raw.slice(idx + 1) || '6379' } : { host: raw, port: '6379' };
});

const effectivePeerUrl = computed(() => {
  const raw = form.peerHost.trim();
  const port = Number(form.hostPort) || 18000;
  if (!raw) return `http://<本机内网或组网IP>:${port}`;
  if (raw.startsWith('http://') || raw.startsWith('https://')) return raw.replace(/\/+$/, '');
  if (raw.includes(':')) return `http://${raw}`;
  return `http://${raw}:${port}`;
});

const quickManifest = computed(() => {
  if (!issuedToken.value) return null;
  const hubs =
    issuedToken.value.bootstrap_hubs?.length > 0
      ? issuedToken.value.bootstrap_hubs
      : [`${location.protocol}//${location.host}`];
  return buildQuickHubJoinManifest({
    image: form.image,
    listenPort: form.hostPort,
    role: form.role,
    bootstrapHubs: hubs,
    joinToken: issuedToken.value.join_token,
    expectedReplicas: issuedToken.value.expected_replicas || form.replicas,
    useHostNetwork: form.useHostNetwork,
    peerUrlOverride: form.peerHost.trim() ? effectivePeerUrl.value : '',
  });
});

const manualManifest = computed(() =>
  buildManualHubManifest({
    image: form.image,
    hostPort: form.hostPort,
    peerUrl: effectivePeerUrl.value,
    pgHost: parsedPg.value.host,
    pgPort: parsedPg.value.port,
    pgUser: form.pgUser.trim() || 'fndeck',
    pgDb: form.pgDb.trim() || 'fndeck',
    redisHost: parsedRedis.value.host,
    redisPort: parsedRedis.value.port,
    role: form.role,
    replicas: form.replicas,
    publicUrl: form.publicUrl,
    baseDomain: form.baseDomain,
    publicScheme: form.publicUrl.trim().toLowerCase().startsWith('https://') ? 'https' : 'http',
  }),
);
</script>

<template>
  <BaseModal
    :open="open"
    title="新增 Hub 集群副本"
    subtitle="推荐签发一次性令牌实现零手抄 IP/密钥一键入群，亦支持导出完整手动编排"
    width="lg"
    @close="emit('close')"
  >
    <div class="flex flex-col gap-4">
      <!-- 模式切换 -->
      <div class="flex items-center gap-2 border-b pb-2.5" style="border-color: var(--border-line)">
        <button
          type="button"
          class="deck-btn deck-btn-sm"
          :class="mode === 'quick' ? 'deck-btn-primary' : ''"
          @click="mode = 'quick'"
        >
          <KeyRound class="w-3.5 h-3.5" />
          极简一键入群（推荐）
        </button>
        <button
          type="button"
          class="deck-btn deck-btn-sm"
          :class="mode === 'manual' ? 'deck-btn-primary' : ''"
          @click="mode = 'manual'"
        >
          手动完整配置
        </button>
      </div>

      <!-- 公共镜像与监听参数 -->
      <div class="grid grid-cols-1 sm:grid-cols-3 gap-3.5">
        <FormField
          label="监听端口"
          help="新 Hub 对外提供服务与集群互访的端口；若目标机 18000 已占用可改为 18001。"
        >
          <input v-model.number="form.hostPort" type="number" min="1" max="65535" class="deck-input font-mono-num" />
        </FormField>
        <FormField
          label="运行角色"
          help="all 同时承载控制台与泛域名入口；control 为纯中枢总控，适合配合独立边缘网关使用。"
        >
          <select v-model="form.role" class="deck-select">
            <option value="all">综合入口 (all)</option>
            <option value="control">纯总控 (control)</option>
          </select>
        </FormField>
        <FormField
          v-if="mode === 'quick'"
          label="网络模式"
          help="推荐使用 host 网络，新 Hub 可自动探测宿主机全部物理局域网与虚拟组网 IP，彻底免填通讯地址。"
        >
          <select v-model="form.useHostNetwork" class="deck-select">
            <option :value="true">宿主机网络 (host · 自动探测 IP)</option>
            <option :value="false">桥接端口映射 (bridge)</option>
          </select>
        </FormField>
        <FormField
          v-else
          label="预期副本总数"
          help="写入 FNDECK_HUB_REPLICAS，全部 Hub 版本齐平且在线数达标后才自动滚动升级下游组件。"
        >
          <input v-model.number="form.replicas" type="number" min="2" max="20" class="deck-input font-mono-num" />
        </FormField>
      </div>

      <FormField
        label="Hub 镜像地址"
        help="默认官方 GHCR 镜像；国内网络可一键切换 NJU 加速源。"
      >
        <div class="flex flex-wrap items-center gap-2">
          <input v-model="form.image" class="deck-input font-mono-num flex-1 min-w-[220px]" />
          <button
            type="button"
            class="deck-btn deck-btn-sm"
            @click="form.image = 'ghcr.io/ayflying/fndeck-hub:latest'"
          >
            GHCR 官方
          </button>
          <button
            type="button"
            class="deck-btn deck-btn-sm"
            @click="form.image = 'ghcr.nju.edu.cn/ayflying/fndeck-hub:latest'"
          >
            NJU 镜像源
          </button>
        </div>
      </FormField>

      <!-- 模式一：极简一键入群 -->
      <template v-if="mode === 'quick'">
        <FormField
          v-if="!form.useHostNetwork"
          label="新副本对外通讯地址"
          help="bridge 模式下容器无法看到宿主机真实 IP，请填写宿主机局域网或组网 IP（如 10.7.204.166）。"
        >
          <input v-model="form.peerHost" class="deck-input font-mono-num" placeholder="例如 10.7.204.166" />
        </FormField>

        <details class="rounded-md border px-3 py-2" style="border-color: var(--border-line)">
          <summary class="text-xs font-medium cursor-pointer select-none" style="color: var(--text-secondary)">
            高级地址覆盖（可选，默认自动推导 PG / Redis 多 IP 候选池）
          </summary>
          <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5 mt-3">
            <FormField
              label="共享 PG 地址覆盖（可选）"
              help="留空时自动基于主 Hub 可达 IP 与 FNDECK_PG_PORT 推导多 IP 候选池；跨网特殊端口时可手动填写如 10.7.122.184:5434。"
            >
              <input v-model="form.pgOverride" class="deck-input font-mono-num" placeholder="留空自动推导" />
            </FormField>
            <FormField
              label="共享 Redis 地址覆盖（可选）"
              help="留空时自动基于主 Hub 可达 IP 与 FNDECK_REDIS_PORT 推导多 IP 候选池；特殊端口可手动填写如 10.7.122.184:6381。"
            >
              <input v-model="form.redisOverride" class="deck-input font-mono-num" placeholder="留空自动推导" />
            </FormField>
          </div>
        </details>

        <div
          v-if="!issuedToken"
          class="p-4 rounded-md border flex flex-col sm:flex-row sm:items-center justify-between gap-3"
          style="border-color: var(--border-line); background: var(--bg-subtle)"
        >
          <div class="text-xs leading-relaxed" style="color: var(--text-secondary)">
            点击右侧按钮签发一枚 <b>10 分钟有效、用完即焚</b> 的一次性入群令牌。新 Hub 只需配置任意引导地址与令牌，启动时自动拉取共享 PG/Redis 多 IP 池（择优直连）与核心密钥并持久化至本地卷，重启无需重新签发。
          </div>
          <button
            type="button"
            class="deck-btn deck-btn-primary shrink-0"
            :disabled="issuing"
            @click="handleIssueToken"
          >
            <KeyRound class="w-3.5 h-3.5" />
            <span>{{ issuing ? '签发中...' : '签发一次性入群令牌' }}</span>
          </button>
        </div>

        <template v-else-if="quickManifest">
          <div
            class="text-xs p-3 rounded-md flex flex-wrap items-center justify-between gap-2"
            style="background: var(--ok-soft); color: var(--ok)"
          >
            <span>
              一次性令牌已就绪（有效至 {{ issuedToken.expires_at.slice(0, 19).replace('T', ' ') }}，首次引导成功后自动失效并持久化至 <code class="font-mono-num">/data/artifacts/hub-cluster.env</code>）。
            </span>
            <button type="button" class="deck-btn deck-btn-sm" :disabled="issuing" @click="handleIssueToken">
              <RefreshCw class="w-3 h-3" :class="{ 'animate-spin': issuing }" />
              重新签发
            </button>
          </div>
          <CopyBlock label="docker-compose.yml（极简一键入群）" :content="quickManifest.compose" />
          <CopyBlock label="Docker Run 快速启动" :content="quickManifest.dockerRun" />
        </template>
      </template>

      <!-- 模式二：手动完整配置 -->
      <template v-else>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
          <FormField
            label="新副本通讯 IP / 地址"
            help="其他 Hub 通过内网或虚拟组网直连访问本副本的地址（如 10.7.204.166）。"
          >
            <input v-model="form.peerHost" class="deck-input font-mono-num" placeholder="例如 10.7.204.166" />
          </FormField>
          <FormField
            label="统一访问入口"
            help="下发给 Agent 与容器回调的基准地址，建议填写前置负载均衡域名。"
          >
            <input v-model="form.publicUrl" class="deck-input font-mono-num" placeholder="https://fn.example.com" />
          </FormField>
        </div>

        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
          <FormField label="共享 PostgreSQL 地址" help="所有 Hub 副本必须连接同一个主 PostgreSQL 实例（主机:端口）。">
            <input v-model="form.pgAddr" class="deck-input font-mono-num" placeholder="10.7.122.184:5434" />
          </FormField>
          <FormField label="共享 Redis 地址" help="所有 Hub 副本必须连接同一个 Redis（主机:端口）。">
            <input v-model="form.redisAddr" class="deck-input font-mono-num" placeholder="10.7.122.184:6381" />
          </FormField>
        </div>

        <CopyBlock label="docker-compose.yml（手动完整版）" :content="manualManifest.compose" />
        <CopyBlock label=".env 环境变量模板" :content="manualManifest.env" />
      </template>

      <div class="flex justify-end pt-1">
        <button type="button" class="deck-btn deck-btn-primary" @click="emit('close')">完成</button>
      </div>
    </div>
  </BaseModal>
</template>
