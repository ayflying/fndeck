export interface DataNodeComposeResult {
  composeYaml: string;
  dsn: string;
  password: string;
  label: string;
}

/** 生成 URL 安全的强随机密码（不含易混淆或需 URL 转义字符，直接拼入 DSN 零出错） */
export function generateSafePassword(len = 22): string {
  const chars = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789';
  const buf = new Uint8Array(len);
  crypto.getRandomValues(buf);
  let out = '';
  for (let i = 0; i < len; i++) {
    out += chars[buf[i] % chars.length];
  }
  return out;
}

/**
 * 为 PG 或 Redis 用户数据节点生成可直接粘贴部署的标准 docker-compose.yml 编排，
 * 并同步生成对应连接串，方便手动部署后一键测试连通并入池。
 */
export function buildDataNodeCompose(opts: {
  engineType: 'pg' | 'redis';
  nodeName: string;
  host: string;
  port: number;
  password?: string;
  dbName?: string;
  maxMemoryMb?: number;
}): DataNodeComposeResult {
  const host = (opts.host || '<目标服务器IP>').trim();
  const safeName = (opts.nodeName || (opts.engineType === 'pg' ? 'pg-data-01' : 'redis-kv-01'))
    .toLowerCase()
    .replace(/[^a-z0-9-]/g, '-')
    .replace(/-+/g, '-')
    .replace(/^-|-$/g, '') || 'data-node';
  const pwd = opts.password || generateSafePassword(22);

  if (opts.engineType === 'pg') {
    const port = opts.port > 0 ? opts.port : 5435;
    const dbName = (opts.dbName || 'fndeck_apps').trim() || 'fndeck_apps';
    const user = 'fndeck_apps';
    const volName = `fndeck_${safeName.replace(/-/g, '_')}_data`;
    const composeYaml = [
      `services:`,
      `  ${safeName}:`,
      `    image: postgres:16-alpine`,
      `    container_name: fndeck-${safeName}`,
      `    restart: unless-stopped`,
      `    ports:`,
      `      - "${port}:5432"`,
      `    environment:`,
      `      TZ: Asia/Shanghai`,
      `      POSTGRES_USER: ${user}`,
      `      POSTGRES_PASSWORD: "${pwd}"`,
      `      POSTGRES_DB: ${dbName}`,
      `    volumes:`,
      `      - ${volName}:/var/lib/postgresql/data`,
      `    healthcheck:`,
      `      test: ["CMD-SHELL", "pg_isready -U ${user} -d ${dbName}"]`,
      `      interval: 5s`,
      `      timeout: 3s`,
      `      retries: 15`,
      ``,
      `volumes:`,
      `  ${volName}:`,
    ].join('\n');
    const dsn = `postgres://${user}:${pwd}@${host}:${port}/${dbName}?sslmode=disable`;
    return {
      composeYaml,
      dsn,
      password: pwd,
      label: 'PostgreSQL 数据节点编排 (docker-compose.yml)',
    };
  }

  const port = opts.port > 0 ? opts.port : 6380;
  const maxMem = opts.maxMemoryMb && opts.maxMemoryMb >= 64 ? opts.maxMemoryMb : 512;
  const volName = `fndeck_${safeName.replace(/-/g, '_')}_data`;
  const composeYaml = [
    `services:`,
    `  ${safeName}:`,
    `    image: redis:7-alpine`,
    `    container_name: fndeck-${safeName}`,
    `    restart: unless-stopped`,
    `    ports:`,
    `      - "${port}:6379"`,
    `    command:`,
    `      - redis-server`,
    `      - --requirepass`,
    `      - "${pwd}"`,
    `      - --appendonly`,
    `      - "yes"`,
    `      - --maxmemory`,
    `      - "${maxMem}mb"`,
    `      - --maxmemory-policy`,
    `      - allkeys-lru`,
    `    volumes:`,
    `      - ${volName}:/data`,
    `    healthcheck:`,
    `      test: ["CMD", "redis-cli", "-a", "${pwd}", "ping"]`,
    `      interval: 5s`,
    `      timeout: 3s`,
    `      retries: 15`,
    ``,
    `volumes:`,
    `  ${volName}:`,
  ].join('\n');
  const dsn = `redis://:${pwd}@${host}:${port}/0`;
  return {
    composeYaml,
    dsn,
    password: pwd,
    label: 'Redis 数据节点编排 (docker-compose.yml)',
  };
}
