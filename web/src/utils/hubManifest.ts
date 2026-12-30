/**
 * Hub 多副本部署清单生成器
 * 统一封装「极简一次性令牌入群（零手抄 IP/密钥）」与「手动完整 .env 配置」两种部署模板，
 * 保持弹窗组件轻薄清晰。
 */

export interface QuickHubJoinManifestInput {
  image: string;
  listenPort: number;
  role: 'all' | 'control';
  bootstrapHubs: string[];
  joinToken: string;
  expectedReplicas: number;
  useHostNetwork: boolean;
  peerUrlOverride?: string;
}

export interface ManualHubManifestInput {
  image: string;
  hostPort: number;
  peerUrl: string;
  pgHost: string;
  pgPort: string;
  pgUser: string;
  pgDb: string;
  redisHost: string;
  redisPort: string;
  role: 'all' | 'control';
  replicas: number;
  publicUrl: string;
  baseDomain: string;
  publicScheme: 'http' | 'https';
}

export function buildQuickHubJoinManifest(input: QuickHubJoinManifestInput) {
  const image = input.image.trim() || 'ghcr.io/ayflying/fndeck-hub:latest';
  const port = Number(input.listenPort) || 18000;
  // 按新标准仅填写任意 1 个在线 Hub 地址，入群后自动拉取全网多 IP 池并测速择优
  const primaryBootstrapHub =
    input.bootstrapHubs.find((u) => u && u.trim())?.trim() || `${location.protocol}//${location.host}`;
  const peerOverride = (input.peerUrlOverride || '').trim();

  const networkLines = input.useHostNetwork
    ? `    network_mode: host`
    : `    ports:\n      - "${port}:8000"`;

  const listenEnvLine = input.useHostNetwork
    ? `      FNDECK_LISTEN_ADDR: ":${port}"`
    : `      FNDECK_ADVERTISE_PORT: "${port}"`;

  const peerEnvLine = peerOverride
    ? `\n      FNDECK_HUB_PEER_URL: "${peerOverride}"`
    : '';

  const compose = `services:
  hub:
    image: ${image}
    restart: unless-stopped
${networkLines}
    environment:
      TZ: Asia/Shanghai
      FNDECK_ROLE: "${input.role}"
${listenEnvLine}
      # 仅需填写任意 1 个在线 Hub 地址，入群后自动发现集群多 IP 池并本地持久化
      FNDECK_BOOTSTRAP_HUB: "${primaryBootstrapHub}"
      FNDECK_HUB_JOIN_TOKEN: "${input.joinToken}"
      FNDECK_HUB_REPLICAS: "${input.expectedReplicas}"
      FNDECK_ARTIFACT_DIR: /data/artifacts
      FNDECK_WEB_DIST_DIR: /app/web/dist${peerEnvLine}
    volumes:
      - fndeck_artifacts:/data/artifacts
    command: ["/bin/sh", "-c", "/app/fndeck-migrate -action up && exec /app/fndeck-hub"]

volumes:
  fndeck_artifacts:`;

  const netFlag = input.useHostNetwork ? '--network host' : `-p ${port}:8000`;
  const listenFlag = input.useHostNetwork ? `-e FNDECK_LISTEN_ADDR=":${port}"` : `-e FNDECK_ADVERTISE_PORT="${port}"`;
  const peerFlag = peerOverride ? ` \\\n  -e FNDECK_HUB_PEER_URL="${peerOverride}"` : '';

  const dockerRun = `docker run -d --name fndeck-hub --restart unless-stopped \\
  ${netFlag} \\
  -v fndeck_artifacts:/data/artifacts \\
  -e TZ=Asia/Shanghai \\
  -e FNDECK_ROLE="${input.role}" \\
  ${listenFlag} \\
  -e FNDECK_BOOTSTRAP_HUB="${primaryBootstrapHub}" \\
  -e FNDECK_HUB_JOIN_TOKEN="${input.joinToken}" \\
  -e FNDECK_HUB_REPLICAS="${input.expectedReplicas}"${peerFlag} \\
  ${image} /bin/sh -c "/app/fndeck-migrate -action up && exec /app/fndeck-hub"`;

  return { compose, dockerRun };
}

export function buildManualHubManifest(input: ManualHubManifestInput) {
  const image = input.image.trim() || 'ghcr.io/ayflying/fndeck-hub:latest';
  const port = Number(input.hostPort) || 18000;
  const pubUrl = (input.publicUrl.trim() || `${location.protocol}//${location.host}`).replace(/\/+$/, '');
  const baseDomain = input.baseDomain.trim() || 'fn.example.com';

  const compose = `services:
  hub:
    image: ${image}
    restart: unless-stopped
    ports:
      - "\${FNDECK_PORT:-${port}}:8000"
    environment:
      TZ: Asia/Shanghai
      FNDECK_DB_DSN: postgres://\${POSTGRES_USER:-fndeck}:\${POSTGRES_PASSWORD:?请在 .env 中配置 POSTGRES_PASSWORD}@\${FNDECK_PG_HOST}:\${FNDECK_PG_PORT:-5432}/\${POSTGRES_DB:-fndeck}?sslmode=disable
      GF_DATABASE_DEFAULT_LINK: pgsql:\${POSTGRES_USER:-fndeck}:\${POSTGRES_PASSWORD:?请在 .env 中配置 POSTGRES_PASSWORD}@tcp(\${FNDECK_PG_HOST}:\${FNDECK_PG_PORT:-5432})/\${POSTGRES_DB:-fndeck}?sslmode=disable
      FNDECK_REDIS_URL: redis://:\${FNDECK_REDIS_PASSWORD:?请在 .env 中配置 FNDECK_REDIS_PASSWORD}@\${FNDECK_REDIS_HOST}:\${FNDECK_REDIS_PORT:-6379}/0
      FNDECK_ROLE: \${FNDECK_ROLE:-${input.role}}
      FNDECK_HUB_PEER_URL: \${FNDECK_HUB_PEER_URL}
      FNDECK_HUB_REPLICAS: \${FNDECK_HUB_REPLICAS:-${input.replicas}}
      FNDECK_HUB_SHUTDOWN_DRAIN_SEC: \${FNDECK_HUB_SHUTDOWN_DRAIN_SEC:-5}
      FNDECK_MASTER_KEY: \${FNDECK_MASTER_KEY:?请在 .env 中配置 FNDECK_MASTER_KEY}
      FNDECK_JWT_SECRET: \${FNDECK_JWT_SECRET:?请在 .env 中配置 FNDECK_JWT_SECRET}
      FNDECK_BASE_DOMAIN: \${FNDECK_BASE_DOMAIN}
      FNDECK_PUBLIC_SCHEME: \${FNDECK_PUBLIC_SCHEME:-${input.publicScheme}}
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

  const env = `# 新 Hub 副本手动配置（共享主库 PostgreSQL 与 Redis）
FNDECK_PORT=${port}
FNDECK_ROLE=${input.role}

FNDECK_PG_HOST=${input.pgHost}
FNDECK_PG_PORT=${input.pgPort}
POSTGRES_USER=${input.pgUser}
POSTGRES_DB=${input.pgDb}

FNDECK_REDIS_HOST=${input.redisHost}
FNDECK_REDIS_PORT=${input.redisPort}

FNDECK_HUB_PEER_URL=${input.peerUrl}
FNDECK_HUB_REPLICAS=${input.replicas}
FNDECK_HUB_SHUTDOWN_DRAIN_SEC=5

FNDECK_BASE_DOMAIN=${baseDomain}
FNDECK_PUBLIC_SCHEME=${input.publicScheme}
FNDECK_HUB_INTERNAL_URL=${pubUrl}
FNDECK_HUB_PUBLIC_URL=${pubUrl}

# 以下 4 项必须与已有主 Hub 的 .env 完全一致：
POSTGRES_PASSWORD=<与主Hub一致的PostgreSQL密码>
FNDECK_REDIS_PASSWORD=<与主Hub一致的Redis密码>
FNDECK_MASTER_KEY=<与主Hub一致的32字节主密钥>
FNDECK_JWT_SECRET=<与主Hub一致的JWT密钥>`;

  return { compose, env };
}
