<script setup lang="ts">
import { computed, reactive, watch } from 'vue';
import type { HubInstanceItem } from '@/types/api';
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

function inferPrimaryHost(): string {
  for (const inst of props.instances) {
    const raw = (inst.peer_url || inst.id || '').trim();
    if (!raw || raw.startsWith('standalone:')) continue;
    try {
      const u = new URL(raw);
      if (u.hostname && u.hostname !== 'hub' && u.hostname !== '127.0.0.1' && u.hostname !== 'localhost') {
        return u.hostname;
      }
    } catch {
      // 忽略非标准 URL
    }
  }
  return location.hostname || '10.0.0.11';
}

const form = reactive({
  image: 'ghcr.io/ayflying/fndeck-hub:latest',
  hostPort: 18000,
  peerHost: '',
  pgAddr: '',
  pgUser: 'fndeck',
  pgDb: 'fndeck',
  redisAddr: '',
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
  },
  { immediate: true },
);

const parsedPg = computed(() => {
  const raw = form.pgAddr.trim() || '10.0.0.11:5434';
  const idx = raw.lastIndexOf(':');
  if (idx > 0) {
    return { host: raw.slice(0, idx), port: raw.slice(idx + 1) || '5432' };
  }
  return { host: raw, port: '5432' };
});

const parsedRedis = computed(() => {
  const raw = form.redisAddr.trim() || '10.0.0.11:6381';
  const idx = raw.lastIndexOf(':');
  if (idx > 0) {
    return { host: raw.slice(0, idx), port: raw.slice(idx + 1) || '6379' };
  }
  return { host: raw, port: '6379' };
});

const effectivePeerUrl = computed(() => {
  const raw = form.peerHost.trim();
  const port = Number(form.hostPort) || 18000;
  if (!raw) return `http://<本机内网或组网IP>:${port}`;
  if (raw.startsWith('http://') || raw.startsWith('https://')) {
    return raw.replace(/\/+$/, '');
  }
  if (raw.includes(':')) {
    return `http://${raw}`;
  }
  return `http://${raw}:${port}`;
});

const effectiveScheme = computed(() => {
  const pub = form.publicUrl.trim().toLowerCase();
  return pub.startsWith('https://') ? 'https' : 'http';
});

const composeSnippet = computed(() => {
  const image = form.image.trim() || 'ghcr.io/ayflying/fndeck-hub:latest';
  return `services:
  hub:
    image: ${image}
    restart: unless-stopped
    ports:
      - "\${FNDECK_PORT:-${Number(form.hostPort) || 18000}}:8000"
    environment:
      TZ: Asia/Shanghai
      FNDECK_DB_DSN: postgres://\${POSTGRES_USER:-fndeck}:\${POSTGRES_PASSWORD:?请在 .env 中配置 POSTGRES_PASSWORD}@\${FNDECK_PG_HOST}:\${FNDECK_PG_PORT:-5432}/\${POSTGRES_DB:-fndeck}?sslmode=disable
      GF_DATABASE_DEFAULT_LINK: pgsql:\${POSTGRES_USER:-fndeck}:\${POSTGRES_PASSWORD:?请在 .env 中配置 POSTGRES_PASSWORD}@tcp(\${FNDECK_PG_HOST}:\${FNDECK_PG_PORT:-5432})/\${POSTGRES_DB:-fndeck}?sslmode=disable
      FNDECK_REDIS_URL: redis://:\${FNDECK_REDIS_PASSWORD:?请在 .env 中配置 FNDECK_REDIS_PASSWORD}@\${FNDECK_REDIS_HOST}:\${FNDECK_REDIS_PORT:-6379}/0
      FNDECK_ROLE: \${FNDECK_ROLE:-${form.role}}
      FNDECK_HUB_PEER_URL: \${FNDECK_HUB_PEER_URL}
      FNDECK_HUB_REPLICAS: \${FNDECK_HUB_REPLICAS:-${form.replicas}}
      FNDECK_HUB_SHUTDOWN_DRAIN_SEC: \${FNDECK_HUB_SHUTDOWN_DRAIN_SEC:-5}
      FNDECK_MASTER_KEY: \${FNDECK_MASTER_KEY:?请在 .env 中配置 FNDECK_MASTER_KEY}
      FNDECK_JWT_SECRET: \${FNDECK_JWT_SECRET:?请在 .env 中配置 FNDECK_JWT_SECRET}
      FNDECK_BASE_DOMAIN: \${FNDECK_BASE_DOMAIN}
      FNDECK_PUBLIC_SCHEME: \${FNDECK_PUBLIC_SCHEME:-${effectiveScheme.value}}
      FNDECK_HUB_INTERNAL_URL: \${FNDECK_HUB_INTERNAL_URL}
      FNDECK_HUB_PUBLIC_URL: \${FNDECK_HUB_PUBLIC_URL}
      FNDECK_ARTIFACT_DIR: /data/artifacts
      FNDECK_WEB_DIST_DIR: /app/web/dist
    volumes:
      - fndeck_artifacts:/data/artifacts
    healthcheck:
      test: ["CMD-SHELL", "wget -q -O - http://127.0.0.1:8000/health | grep -q ok"]
      interval: 10s
      timeout: 3s
      retries: 12
    command: ["/bin/sh", "-c", "/app/fndeck-migrate -action up && exec /app/fndeck-hub"]

volumes:
  fndeck_artifacts:`;
});

const envSnippet = computed(() => {
  const port = Number(form.hostPort) || 18000;
  const pubUrl = (form.publicUrl.trim() || `${location.protocol}//${location.host}`).replace(/\/+$/, '');
  const baseDomain = form.baseDomain.trim() || 'fn.example.com';
  return `# 新 Hub 副本配置（共享主库 PostgreSQL 与 Redis）
FNDECK_PORT=${port}
FNDECK_ROLE=${form.role}

# 共享 PostgreSQL 连接
FNDECK_PG_HOST=${parsedPg.value.host}
FNDECK_PG_PORT=${parsedPg.value.port}
POSTGRES_USER=${form.pgUser.trim() || 'fndeck'}
POSTGRES_DB=${form.pgDb.trim() || 'fndeck'}

# 共享 Redis 连接（必须与主 Hub 相同，用于集群发现与跨副本路由）
FNDECK_REDIS_HOST=${parsedRedis.value.host}
FNDECK_REDIS_PORT=${parsedRedis.value.port}

# 本副本供其他 Hub 访问的唯一通讯地址（内网或组网 IP + 映射端口）
FNDECK_HUB_PEER_URL=${effectivePeerUrl.value}
FNDECK_HUB_REPLICAS=${form.replicas}
FNDECK_HUB_SHUTDOWN_DRAIN_SEC=5

# 平台统一入口（建议指向前置负载均衡或主入口域名）
FNDECK_BASE_DOMAIN=${baseDomain}
FNDECK_PUBLIC_SCHEME=${effectiveScheme.value}
FNDECK_HUB_INTERNAL_URL=${pubUrl}
FNDECK_HUB_PUBLIC_URL=${pubUrl}

# 以下 4 项必须与已有主 Hub 的 .env 完全一致：
POSTGRES_PASSWORD=<与主Hub一致的PostgreSQL密码>
FNDECK_REDIS_PASSWORD=<与主Hub一致的Redis密码>
FNDECK_MASTER_KEY=<与主Hub一致的32字节主密钥>
FNDECK_JWT_SECRET=<与主Hub一致的JWT密钥>`;
});

const dockerRunSnippet = computed(() => {
  const port = Number(form.hostPort) || 18000;
  const image = form.image.trim() || 'ghcr.io/ayflying/fndeck-hub:latest';
  const pubUrl = (form.publicUrl.trim() || `${location.protocol}//${location.host}`).replace(/\/+$/, '');
  const baseDomain = form.baseDomain.trim() || 'fn.example.com';
  return `docker run -d --name fndeck-hub --restart unless-stopped \\
  -p ${port}:8000 \\
  -v fndeck_artifacts:/data/artifacts \\
  -e TZ=Asia/Shanghai \\
  -e FNDECK_ROLE="${form.role}" \\
  -e FNDECK_DB_DSN="postgres://${form.pgUser.trim() || 'fndeck'}:<POSTGRES_PASSWORD>@${parsedPg.value.host}:${parsedPg.value.port}/${form.pgDb.trim() || 'fndeck'}?sslmode=disable" \\
  -e GF_DATABASE_DEFAULT_LINK="pgsql:${form.pgUser.trim() || 'fndeck'}:<POSTGRES_PASSWORD>@tcp(${parsedPg.value.host}:${parsedPg.value.port})/${form.pgDb.trim() || 'fndeck'}?sslmode=disable" \\
  -e FNDECK_REDIS_URL="redis://:<FNDECK_REDIS_PASSWORD>@${parsedRedis.value.host}:${parsedRedis.value.port}/0" \\
  -e FNDECK_HUB_PEER_URL="${effectivePeerUrl.value}" \\
  -e FNDECK_HUB_REPLICAS="${form.replicas}" \\
  -e FNDECK_MASTER_KEY="<FNDECK_MASTER_KEY>" \\
  -e FNDECK_JWT_SECRET="<FNDECK_JWT_SECRET>" \\
  -e FNDECK_BASE_DOMAIN="${baseDomain}" \\
  -e FNDECK_PUBLIC_SCHEME="${effectiveScheme.value}" \\
  -e FNDECK_HUB_INTERNAL_URL="${pubUrl}" \\
  -e FNDECK_HUB_PUBLIC_URL="${pubUrl}" \\
  ${image} /bin/sh -c "/app/fndeck-migrate -action up && exec /app/fndeck-hub"`;
});
</script>

<template>
  <BaseModal
    :open="open"
    title="新增 Hub 集群副本"
    subtitle="填写目标主机通讯地址与共享数据库/Redis 入口，实时生成多 Hub 副本部署清单"
    width="lg"
    @close="emit('close')"
  >
    <div class="flex flex-col gap-4">
      <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
        <FormField
          label="新副本通讯 IP / 地址"
          help="其他 Hub 副本通过内网或组网直连访问本副本的地址（如 10.7.204.166 或 http://10.7.204.166:18001）。留空时会在模板中生成占位符。"
        >
          <input
            v-model="form.peerHost"
            class="deck-input font-mono-num"
            placeholder="例如 10.7.204.166"
          />
        </FormField>
        <FormField
          label="宿主机映射端口"
          help="宿主机暴露给前置负载均衡与集群其他 Hub 互访的端口，映射到容器内 8000；若 18000 已占用可改为 18001。"
        >
          <input
            v-model.number="form.hostPort"
            type="number"
            min="1"
            max="65535"
            class="deck-input font-mono-num"
          />
        </FormField>
      </div>

      <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
        <FormField
          label="共享 PostgreSQL 地址"
          help="所有 Hub 副本必须连接同一个主 PostgreSQL 实例（主机:端口）。"
        >
          <input
            v-model="form.pgAddr"
            class="deck-input font-mono-num"
            placeholder="10.7.122.184:5434"
          />
        </FormField>
        <FormField
          label="共享 Redis 地址"
          help="所有 Hub 副本必须连接同一个 Redis（主机:端口），用于成员心跳发现、Agent/网关归属路由与分布式锁。"
        >
          <input
            v-model="form.redisAddr"
            class="deck-input font-mono-num"
            placeholder="10.7.122.184:6381"
          />
        </FormField>
      </div>

      <div class="grid grid-cols-1 sm:grid-cols-3 gap-3.5">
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
          label="预期副本总数"
          help="写入 FNDECK_HUB_REPLICAS，全部 Hub 版本齐平且在线数达标后才自动滚动升级下游组件；建议同步更新所有已有 Hub。"
        >
          <input
            v-model.number="form.replicas"
            type="number"
            min="2"
            max="20"
            class="deck-input font-mono-num"
          />
        </FormField>
        <FormField
          label="统一访问入口"
          help="下发给 Agent 和容器回调的基准地址，建议填写前置负载均衡域名。"
        >
          <input
            v-model="form.publicUrl"
            class="deck-input font-mono-num"
            placeholder="https://fn.example.com"
          />
        </FormField>
      </div>

      <FormField
        label="Hub 镜像地址"
        help="默认使用官方 GHCR 镜像；国内网络环境可切换为加速镜像源。"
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

      <div
        class="text-xs p-3 rounded-md leading-relaxed"
        style="background: var(--accent-soft); color: var(--text-primary)"
      >
        为保护平台根密钥安全，清单中 4 项密码/密钥使用占位符，请从主 Hub 的 <code class="font-mono-num">.env</code> 复制保持完全一致（且保证各服务器系统时间误差 &lt; 60 秒）。启动成功并接入共享 Redis 后，新副本将在 10 秒内自动出现在本页列表中；如配置了共享 S3 制品存储，新副本将自动复用。
      </div>

      <CopyBlock label="docker-compose.yml（推荐）" :content="composeSnippet" />
      <CopyBlock label=".env 环境变量模板" :content="envSnippet" />
      <CopyBlock label="Docker Run 单命令启动" :content="dockerRunSnippet" />

      <div class="flex justify-end pt-1">
        <button type="button" class="deck-btn deck-btn-primary" @click="emit('close')">完成</button>
      </div>
    </div>
  </BaseModal>
</template>
