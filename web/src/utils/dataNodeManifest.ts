export interface DataNodeComposeResult {
  composeYaml: string;
  dsn: string;
  password: string;
  label: string;
  hint: string;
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
 * 按引擎类型与部署形态生成可直接粘贴部署的标准 docker-compose.yml，
 * 并同步生成对应连接串，确保新建单机、主从哨兵或分片集群首个种子节点开箱即用。
 */
export function buildDataNodeCompose(opts: {
  engineType: 'pg' | 'redis';
  mode?: string;
  nodeName: string;
  host: string;
  port: number;
  sentinelPort?: number;
  masterName?: string;
  password?: string;
  dbName?: string;
  maxMemoryMb?: number;
}): DataNodeComposeResult {
  const host = (opts.host || '<目标服务器IP>').trim();
  const mode = (opts.mode || 'standalone').trim();
  const safeName =
    (opts.nodeName || (opts.engineType === 'pg' ? 'pg-data-01' : 'redis-kv-01'))
      .toLowerCase()
      .replace(/[^a-z0-9-]/g, '-')
      .replace(/-+/g, '-')
      .replace(/^-|-$/g, '') || 'data-node';
  const pwd = opts.password || generateSafePassword(22);

  if (opts.engineType === 'pg') {
    const port = opts.port > 0 ? opts.port : 5435;
    const dbName = (opts.dbName || 'fndeck_apps').trim() || 'fndeck_apps';
    // 容器与服务名直接跟随数据库名（格式 fndeck-<数据库名>，如 fndeck-fndeck_apps）
    const safeDbSlug =
      dbName
        .toLowerCase()
        .replace(/[^a-z0-9_-]/g, '_')
        .replace(/_+/g, '_')
        .replace(/^[_-]+|[_-]+$/g, '') || 'fndeck_apps';
    const pgSvcName = `fndeck-${safeDbSlug}`;
    const user = 'fndeck_apps';
    const volName = `fndeck_${safeDbSlug.replace(/-/g, '_')}_data`;
    // 默认开启流复制与 replication 放行，哪怕初始为单机模式，后续点「+ 加从库」也无需重建主库
    const composeYaml = [
      `services:`,
      `  ${pgSvcName}:`,
      `    image: postgres:19-alpine`,
      `    container_name: ${pgSvcName}`,
      `    restart: unless-stopped`,
      `    ports:`,
      `      - "${port}:5432"`,
      `    environment:`,
      `      TZ: Asia/Shanghai`,
      `      POSTGRES_USER: ${user}`,
      `      POSTGRES_PASSWORD: "${pwd}"`,
      `      POSTGRES_DB: ${dbName}`,
      `      PGDATA: /var/lib/postgresql/19/docker`,
      `    entrypoint:`,
      `      - /bin/sh`,
      `      - -c`,
      `      - |`,
      `        mkdir -p /docker-entrypoint-initdb.d`,
      `        printf '%s\\n' 'grep -q "host replication all all" "/var/lib/postgresql/19/docker/pg_hba.conf" || echo "host replication all all scram-sha-256" >> "/var/lib/postgresql/19/docker/pg_hba.conf"' > /docker-entrypoint-initdb.d/99-enable-repl.sh`,
      `        chmod +x /docker-entrypoint-initdb.d/99-enable-repl.sh`,
      `        if [ -f "/var/lib/postgresql/19/docker/pg_hba.conf" ] && ! grep -q "host replication all all" "/var/lib/postgresql/19/docker/pg_hba.conf"; then`,
      `          echo "host replication all all scram-sha-256" >> "/var/lib/postgresql/19/docker/pg_hba.conf"`,
      `        fi`,
      `        exec docker-entrypoint.sh postgres -c wal_level=replica -c max_wal_senders=10 -c max_replication_slots=10 -c hot_standby=on`,
      `    volumes:`,
      `      - ${volName}:/var/lib/postgresql`,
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
      label: `PostgreSQL 主库编排 · ${pgSvcName}（已预开流复制，随时可加只读从库）`,
      hint: '修改上方 IP、端口或数据库名后，编排与下方连接串均会自动实时更新；部署后测试连通并保存即可。',
    };
  }

  const port = opts.port > 0 ? opts.port : 6380;
  const maxMem = opts.maxMemoryMb && opts.maxMemoryMb >= 64 ? opts.maxMemoryMb : 512;
  const volName = `fndeck_${safeName.replace(/-/g, '_')}_data`;

  // Redis 哨兵高可用：首个节点包含 主库 + 哨兵，后续直接点「+ 加成员」加从库与哨兵
  if (mode === 'sentinel') {
    const sentinelPort = opts.sentinelPort && opts.sentinelPort > 0 ? opts.sentinelPort : 26380;
    const masterName = (opts.masterName || 'mymaster').trim() || 'mymaster';
    const sentinelSvc = `${safeName}-sentinel`;
    const sentinelVol = `fndeck_${sentinelSvc.replace(/-/g, '_')}_data`;
    const composeYaml = [
      `services:`,
      `  ${safeName}:`,
      `    image: redis:8-alpine`,
      `    container_name: fndeck-${safeName}`,
      `    restart: unless-stopped`,
      `    ports:`,
      `      - "${port}:${port}"`,
      `    command:`,
      `      - redis-server`,
      `      - --port`,
      `      - "${port}"`,
      `      - --requirepass`,
      `      - "${pwd}"`,
      `      - --masterauth`,
      `      - "${pwd}"`,
      `      - --replica-announce-ip`,
      `      - "${host}"`,
      `      - --replica-announce-port`,
      `      - "${port}"`,
      `      - --appendonly`,
      `      - "yes"`,
      `      - --maxmemory`,
      `      - "${maxMem}mb"`,
      `      - --maxmemory-policy`,
      `      - allkeys-lru`,
      `    volumes:`,
      `      - ${volName}:/data`,
      `    healthcheck:`,
      `      test: ["CMD", "redis-cli", "-p", "${port}", "-a", "${pwd}", "ping"]`,
      `      interval: 5s`,
      `      timeout: 3s`,
      `      retries: 15`,
      ``,
      `  ${sentinelSvc}:`,
      `    image: redis:8-alpine`,
      `    container_name: fndeck-${sentinelSvc}`,
      `    restart: unless-stopped`,
      `    ports:`,
      `      - "${sentinelPort}:${sentinelPort}"`,
      `    command:`,
      `      - /bin/sh`,
      `      - -c`,
      `      - |`,
      `        if [ ! -f /data/sentinel.conf ]; then`,
      `          echo "port ${sentinelPort}" > /data/sentinel.conf`,
      `          echo "sentinel announce-ip ${host}" >> /data/sentinel.conf`,
      `          echo "sentinel announce-port ${sentinelPort}" >> /data/sentinel.conf`,
      `          echo "sentinel monitor ${masterName} ${host} ${port} 2" >> /data/sentinel.conf`,
      `          echo "sentinel auth-pass ${masterName} ${pwd}" >> /data/sentinel.conf`,
      `          echo "sentinel down-after-milliseconds ${masterName} 5000" >> /data/sentinel.conf`,
      `          echo "sentinel failover-timeout ${masterName} 15000" >> /data/sentinel.conf`,
      `          echo "sentinel parallel-syncs ${masterName} 1" >> /data/sentinel.conf`,
      `        fi`,
      `        exec redis-sentinel /data/sentinel.conf`,
      `    volumes:`,
      `      - ${sentinelVol}:/data`,
      ``,
      `volumes:`,
      `  ${volName}:`,
      `  ${sentinelVol}:`,
    ].join('\n');
    const dsn = `redis://:${pwd}@${host}:${sentinelPort}`;
    return {
      composeYaml,
      dsn,
      password: pwd,
      label: `Redis 主库 + 哨兵首节点编排（数据 ${port} / 哨兵 ${sentinelPort}）`,
      hint: '启动首节点并保存入池后，直接点列表行的「+ 加成员」往其他机器加从库与哨兵，无需再手填密码或连接串。',
    };
  }

  // Redis Cluster 分片集群：首个种子节点开启 cluster-enabled + announce-ip + 总线端口
  if (mode === 'cluster') {
    const safePort = port > 55535 ? 6380 : port;
    const busPort = safePort + 10000;
    const composeYaml = [
      `services:`,
      `  ${safeName}:`,
      `    image: redis:8-alpine`,
      `    container_name: fndeck-${safeName}`,
      `    restart: unless-stopped`,
      `    ports:`,
      `      - "${safePort}:${safePort}"`,
      `      - "${busPort}:${busPort}"`,
      `    command:`,
      `      - redis-server`,
      `      - --port`,
      `      - "${safePort}"`,
      `      - --cluster-enabled`,
      `      - "yes"`,
      `      - --cluster-config-file`,
      `      - /data/nodes.conf`,
      `      - --cluster-node-timeout`,
      `      - "5000"`,
      `      - --cluster-announce-ip`,
      `      - "${host}"`,
      `      - --cluster-announce-port`,
      `      - "${safePort}"`,
      `      - --cluster-announce-bus-port`,
      `      - "${busPort}"`,
      `      - --requirepass`,
      `      - "${pwd}"`,
      `      - --masterauth`,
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
      `      test: ["CMD", "redis-cli", "-p", "${safePort}", "-a", "${pwd}", "ping"]`,
      `      interval: 5s`,
      `      timeout: 3s`,
      `      retries: 15`,
      ``,
      `volumes:`,
      `  ${volName}:`,
    ].join('\n');
    const dsn = `redis://:${pwd}@${host}:${safePort}`;
    return {
      composeYaml,
      dsn,
      password: pwd,
      label: `Redis Cluster 首个种子节点编排（端口 ${safePort} / 总线 ${busPort}）`,
      hint: '保存首节点后，直接点「+ 加成员」继续添加第 2、3 个主分片（系统会自动握手并分配 16384 槽，无需手敲命令行）。',
    };
  }

  // Redis 单机模式
  const composeYaml = [
    `services:`,
    `  ${safeName}:`,
    `    image: redis:8-alpine`,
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
    label: 'Redis 单机数据节点编排 (docker-compose.yml)',
    hint: '复制编排到目标服务器启动后，直接点击「测试连通性」验证通过即可保存入池。',
  };
}
