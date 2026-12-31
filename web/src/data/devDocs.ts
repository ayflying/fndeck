// 公开开发者文档结构化内容（供首页文档速览与 /docs 完整开发文档页共用）

export interface DocCodeExample {
  title: string;
  lang: string;
  code: string;
}

export interface DocTable {
  caption?: string;
  headers: string[];
  rows: string[][];
}

export interface DocCallout {
  title: string;
  items: string[];
}

export interface DocSection {
  id: string;
  title: string;
  shortTitle: string;
  summary: string;
  badge: string;
  paragraphs?: string[];
  callout?: DocCallout;
  tables?: DocTable[];
  codes?: DocCodeExample[];
}

export interface HomeDocCard {
  sectionId: string;
  badge: string;
  title: string;
  desc: string;
  highlights: string[];
}

export const homeDocCards: HomeDocCard[] = [
  {
    sectionId: 'quickstart',
    badge: '入门',
    title: '快速开始与上线闭环',
    desc: '从创建应用、上传源码到获取泛域名 HTTPS 地址，3 分钟跑通完整云函数与全栈发布流程。',
    highlights: ['三步上线', 'Web / CLI / MCP', '单入口泛域名'],
  },
  {
    sectionId: 'mcp',
    badge: 'AI 原生',
    title: 'AI 编程助手 MCP 接入',
    desc: '签发个人访问令牌（PAT）并配置 Streamable HTTP 端点，让 AI 直接创建免费应用、部署代码与拉日志排障。',
    highlights: ['13 个核心工具', '全量分片上传', '免费版防误扣费'],
  },
  {
    sectionId: 'runtimes',
    badge: '运行时',
    title: '三轨运行形态与代码示例',
    desc: '涵盖 Node / Bun / Python 热加载、原生 WebSocket、自定义 OCI 容器镜像与零容器前端静态托管。',
    highlights: ['Fetch / Express / FastAPI', 'ESM 依赖缓存', '同域静态融合'],
  },
  {
    sectionId: 'kv-collections',
    badge: '内置数据',
    title: '原子 KV 与轻量集合 API',
    desc: '基于 O(1) Lua 原子并发的键值存储与 JSONB 集合接口，原生支持租约锁、乐观锁 CAS、字段合并与计数器。',
    highlights: ['NX 分布式锁', 'PATCH 局部合并', 'HTTP 409 冲突控制'],
  },
  {
    sectionId: 'postgres',
    badge: '关系数据库',
    title: 'PostgreSQL / Redis 纯代理与 Agent 就近加速',
    desc: '免驱动 HTTP SQL 事务代理与 O(1) Lua 原子 KV，由托管数据节点 Agent 就近承接，零 Hub 压力且精确计费。',
    highlights: ['/data/v1/sql 事务', 'Agent 就近代理', '100% 精确计量'],
  },
  {
    sectionId: 'scaling-billing',
    badge: '生产进阶',
    title: '多实例长连接、云存储与计费',
    desc: '了解 0→N 弹缩、粘性分房路由、/__drain 优雅排空、应用云存储、定时任务与透明计费防刷口径。',
    highlights: ['粘性分房路由', '零停机滚动更新', '并发去重计费'],
  },
];

export function buildDevDocSections(origin: string, siteTitle: string): DocSection[] {
  const baseOrigin = (origin || 'https://fn.example.com').replace(/\/+$/, '');
  const brand = siteTitle || 'fndeck';

  return [
    {
      id: 'quickstart',
      title: '1. 快速开始（3 分钟上线）',
      shortTitle: '快速开始',
      badge: '入门指南',
      summary: `${brand} 是面向全栈开发与 AI 协作的轻量异构云函数与弹性服务平台。全平台统一收敛至单一 HTTP / HTTPS / WebSocket 公网入口，开箱提供云函数、前端静态托管、内置 KV、独立 PostgreSQL Schema 与云存储。`,
      paragraphs: [
        '每个注册用户都会自动拥有一个独立个人工作空间（Workspace），也可创建或加入团队协作空间，甚至按单个应用精确邀请协作者（不暴露同空间其他应用）。',
        '新应用发布后，平台会自动分配单级泛域名地址 https://<app-slug>-<workspace-slug>.<默认泛域名>，并支持绑定自定义独立域名及上传 TLS 证书实现原生 SNI HTTPS 热加载。',
      ],
      tables: [
        {
          caption: '典型上线四步闭环',
          headers: ['步骤', '操作方式', '结果说明'],
          rows: [
            ['1. 创建应用', '在控制台点击「新建应用」选择套餐，或让 AI 调用 MCP 工具 create_app 创建免费版应用', '分配应用唯一短名、访问地址与内置数据令牌 FNDECK_DATA_TOKEN'],
            ['2. 编写与发布', '通过网页编辑器、拖拽压缩包、OCI 镜像或 MCP 工具 deploy_code / deploy_static 发布', '代码热加载依赖命中缓存后 1～2 秒完成零停机滚动上线'],
            ['3. 使用内置数据', '容器内直接凭 FNDECK_DATA_URL 与 FNDECK_DATA_TOKEN 访问 KV、集合、SQL 与云存储', '免自建数据库集群，天然支持多实例并发访问'],
            ['4. 观测与运维', '在应用详情页查看实时日志、调用/费用去向统计、资源用量并按需升配套餐或回滚版本', '日志自动脱敏密钥，支持按节点与副本维度精准排查'],
          ],
        },
      ],
    },
    {
      id: 'mcp',
      title: '2. AI 编程助手 MCP 接入指南',
      shortTitle: 'MCP 接入',
      badge: 'AI 协作',
      summary: `平台直接暴露标准 MCP（Model Context Protocol）Streamable HTTP 端点（${baseOrigin}/mcp），支持个人访问令牌（PAT）鉴权，同时可通过命令行工具 fndeckctl mcp stdio 桥接本地 Stdio 模式。`,
      paragraphs: [
        '前往「账号设置 → 空间与令牌」新建个人访问令牌（PAT，前缀 fnd_）。新建 PAT 默认覆盖当前账号有权访问的全部工作空间（含单应用直邀协作空间），也可随时在页面原地切换为单空间限定，无需重新生成令牌。',
        '安全防误操作护栏：MCP 的 create_app 工具强制绑定免费套餐并关闭超额按量计费（零意外扣费）；付费套餐选购、销毁应用、自定义域名与云存储高危管理收敛在 Web 控制台完成。',
      ],
      codes: [
        {
          title: 'AI 客户端 Streamable HTTP MCP 配置示例',
          lang: 'json',
          code: `{
  "mcpServers": {
    "fndeck": {
      "url": "${baseOrigin}/mcp",
      "headers": {
        "Authorization": "Bearer fnd_请替换为你的个人访问令牌"
      }
    }
  }
}`,
        },
      ],
      tables: [
        {
          caption: '13 个核心 MCP 工具速查',
          headers: ['工具名称', '核心用途', '关键说明'],
          rows: [
            ['list_workspaces', '列出有权访问的全部工作空间', '含所属空间角色与单应用直邀协作空间'],
            ['list_nodes', '查看可用计算节点池与在线状态', '自动按当前空间可见策略过滤'],
            ['list_apps', '查询应用列表、公网 URL 与运行状态', '全局 PAT 省略 workspace 时自动跨全部可见空间聚合'],
            ['create_app', '创建免费版应用', '强制绑定免费套餐且关闭超额按量，零扣费风险'],
            ['prepare_deploy_upload', '统一分片上传入口（签发/传片/合并）', '支持 code / static 压缩包与 file 任意单文件，支持 HTTP 分片直传与同工具 action=upload_part/complete（最大 64MB）'],
            ['deploy_code', '发布热加载后端源码与依赖', '支持内联 files、单文件分片 file_uploads 或归档 upload_id，自动命中依赖缓存'],
            ['deploy_image', '发布自定义 OCI 容器镜像', '支持指定容器端口与覆盖启动命令，自动拉取同标签最新镜像'],
            ['deploy_static', '部署前端静态网页站点', '支持 files / file_uploads / upload_id 与 patch 增量更新，边缘网关零容器直出'],
            ['set_env', '批量增删改加密环境变量', 'AES-256-GCM 落盘，默认保存后自动零停机滚动生效，永不回显明文'],
            ['query_kv', '调试读写或列举应用内置 KV', '自动适配 Redis / PG 双后端'],
            ['query_app_sql', '在独立 PG Schema 执行参数化 SQL', '支持单条查询、多语句事务批处理与自动补开 PG'],
            ['get_logs', '拉取最近运行日志或装包构建日志', '服务端自动脱敏环境变量密钥'],
            ['manage_cron', '管理标准 5 段定时任务并手动触发', '支持 list / create / update / delete / run'],
          ],
        },
      ],
    },
    {
      id: 'runtimes',
      title: '3. 三轨运行形态与代码示例',
      shortTitle: '三轨运行时',
      badge: '开发规范',
      summary: '无需绑定任何私有 SDK，通用热加载运行时自动识别主流无服务器函数与 Web 框架写法；重依赖或编译型后端可直接走自定义 OCI 镜像；纯前端构建产物走零容器静态托管。',
      codes: [
        {
          title: 'Node / Bun 热加载：Web Fetch + 原生 WebSocket（index.js）',
          lang: 'javascript',
          code: `export default {
  async fetch(request, envOrServer, ctx) {
    const url = new URL(request.url);

    // 1. WebSocket 升级（边缘网关原生 Hijack 零拷贝直通）
    if (url.pathname === '/ws') {
      const roomId = url.searchParams.get('room_id') || 'lobby';
      const upgraded = ctx?.upgrade?.(request, { data: { roomId } })
        ?? envOrServer?.upgrade?.(request, { data: { roomId } });
      if (upgraded) return;
      return new Response('Upgrade Required', { status: 426 });
    }

    // 2. 常规 HTTP JSON 接口
    if (url.pathname === '/api/ping') {
      return Response.json({
        ok: true,
        instance: process.env.FNDECK_INSTANCE_ID || 'local',
        node: process.env.FNDECK_NODE_UID || 'local',
      });
    }

    return new Response('Hello from ${brand}!', { status: 200 });
  },

  websocket: {
    open(ws) {
      ws.send(JSON.stringify({ event: 'welcome', room: ws.data?.roomId }));
    },
    message(ws, msg) {
      ws.send(msg);
    },
  },
};`,
        },
        {
          title: 'Python 热加载：标准 FastAPI (ASGI) 写法（main.py）',
          lang: 'python',
          code: `import os
from fastapi import FastAPI

app = FastAPI()

@app.get("/api/hello")
async def hello(name: str = "world"):
    return {
        "message": f"Hello, {name}",
        "instance": os.getenv("FNDECK_INSTANCE_ID", ""),
    }`,
        },
      ],
      callout: {
        title: '三轨轨道选型与注意事项',
        items: [
          '代码热加载轨道（Node / Bun / Python）：预装常用依赖，提交 package.json 或 requirements.txt 后按依赖清单哈希只读缓存；Node 轨道已做双路径挂载，原生 ESM import 与 CJS require 均可直接加载第三方包。',
          '自定义 OCI 镜像轨道：容器需监听 PORT 环境变量（默认 8080）；提供健康检查路由 /__health 或 /，每次发版自动执行先启新、健康就绪再停旧的零停机滚动替换。',
          '零容器前端静态托管：将 dist 构建产物发布到静态托管后由边缘网关内存 LRU 直接响应，不消耗云函数算力；与后端混合部署时，/api/* 与 WebSocket 升级握手自动透传后端服务。',
        ],
      },
    },
    {
      id: 'env',
      title: '4. 系统自动注入环境变量',
      shortTitle: '环境变量',
      badge: '运行上下文',
      summary: '容器启动时平台自动注入标准化系统环境变量（只读保留键，不可被覆盖）；自定义环境变量支持在值中通过 ${变量名} 引用下方任意系统变量做别名映射或自定义格式拼接（如 pgsql:${FNDECK_PG_USER}:${FNDECK_PG_PASS}@tcp(${FNDECK_PG_HOST}:${FNDECK_PG_PORT})/${FNDECK_PG_DATABASE}），发版时自动展开。',
      tables: [
        {
          caption: '自动注入的系统保留变量（一行一项，均可在自定义变量中以 ${变量名} 引用）',
          headers: ['变量名', '注入条件', '用途说明'],
          rows: [
            ['PORT', '始终注入', '容器内部统一监听端口（默认 8080）'],
            ['FNDECK_DATA_URL', '始终注入', '【方式一：HTTP 代理】内置数据代理 HTTP 基地址（就近 Agent :18081 或 Hub）'],
            ['FNDECK_DATA_TOKEN', '始终注入', '当前应用专属数据访问令牌（HTTP Bearer 鉴权及 PG/Redis 代理密码）'],
            ['DATABASE_URL', '开启独立 PG 且托管节点代理在线时注入', '【方式二：原生 PG 线协议代理】指向数据节点 Agent :15432，兼容标准 PG 驱动/ORM/第三方镜像'],
            ['FNDECK_PG_HOST', '开启独立 PG 且托管节点代理在线时注入', '【方式二：PG 拆散】PG 协议代理主机地址'],
            ['FNDECK_PG_PORT', '开启独立 PG 且托管节点代理在线时注入', '【方式二：PG 拆散】PG 协议代理端口（默认 15432）'],
            ['FNDECK_PG_USER', '开启独立 PG 且托管节点代理在线时注入', '【方式二：PG 拆散】应用专属低权限 PG 代理用户名'],
            ['FNDECK_PG_PASS', '开启独立 PG 且托管节点代理在线时注入', '【方式二：PG 拆散】PG 代理认证密码（复用 FNDECK_DATA_TOKEN）'],
            ['FNDECK_PG_DATABASE', '开启独立 PG 且托管节点代理在线时注入', '【方式二：PG 拆散】应用专属逻辑库/Schema 名称'],
            ['FNDECK_PG_SCHEMA', '开启独立 PG 且托管节点代理在线时注入', '【方式二：PG 拆散】应用专属 PostgreSQL Schema 名称'],
            ['REDIS_URL', '托管 Redis 节点代理在线时注入', '【方式二：原生 Redis RESP 协议代理】指向数据节点 Agent :16379，按应用前缀硬隔离'],
            ['FNDECK_REDIS_HOST', '托管 Redis 节点代理在线时注入', '【方式二：Redis 拆散】Redis 协议代理主机地址'],
            ['FNDECK_REDIS_PORT', '托管 Redis 节点代理在线时注入', '【方式二：Redis 拆散】Redis 协议代理端口（默认 16379）'],
            ['FNDECK_REDIS_PASS', '托管 Redis 节点代理在线时注入', '【方式二：Redis 拆散】Redis 代理认证密码（复用 FNDECK_DATA_TOKEN）'],
            ['FNDECK_REDIS_DB', '托管 Redis 节点代理在线时注入', '【方式二：Redis 拆散】默认逻辑库编号（支持 SELECT 0~15）'],
            ['FNDECK_APP_ID', '始终注入', '当前应用唯一数字 ID'],
            ['FNDECK_WORKSPACE_ID', '始终注入', '当前应用所属工作空间 ID'],
            ['FNDECK_RELEASE_ID', '始终注入', '当前运行发布版本 ID'],
            ['FNDECK_NODE_UID', '运行期注入', '所在算力节点唯一标识'],
            ['FNDECK_INSTANCE_ID', '运行期注入', '当前副本实例标识（Docker 为 r0/r1，K3s 为 Pod 名）'],
          ],
        },
      ],
    },
    {
      id: 'kv-collections',
      title: '5. 内置 KV（O(1) Lua 原子并发）与轻量集合',
      shortTitle: 'KV 与集合',
      badge: '内置数据层',
      summary: '内置 KV 面向缓存、配置、分布式租约锁、房间态字段更新与高并发计数器设计。底层优先使用 Redis / Valkey（4 段 O(1) Lua 原子脚本 1 次 RTT），按应用总字节容量与 RU/WU 计量，取消键数硬上限。',
      tables: [
        {
          caption: '内置 KV 与轻量集合 HTTP 接口一览（Header 携带 Authorization: Bearer $FNDECK_DATA_TOKEN）',
          headers: ['方法与路径', '功能说明', '并发与冲突语义'],
          rows: [
            ['GET /data/v1/kv/{key}', '读取单个键值', '返回 value、单调递增 version、expires_at、updated_at'],
            ['PUT /data/v1/kv/{key}', '写入 JSON 值（支持 ttl_seconds）', '支持 nx: true 分布式租约锁与 expected_version 乐观锁 CAS；冲突返回 HTTP 409'],
            ['PATCH /data/v1/kv/{key}', '原子合并/移除 JSON 顶层字段', '支持 fields、remove_fields、expected_version、ttl_seconds，避免多实例整块覆盖'],
            ['POST /data/v1/kv/{key}/incr', '原子整数增减计数器', '传入 delta（正负整数）与可选 ttl_seconds，返回最新数值与 version'],
            ['DELETE /data/v1/kv/{key}', '删除键或安全释放租约锁', '支持 ?expected_version=N 原子校验解锁，版本不匹配返回 HTTP 409'],
            ['GET /data/v1/kv?prefix=room:&limit=50', '按前缀分页列举键', '采用增量 SCAN，不阻塞主线程'],
            ['POST/GET/PATCH/DELETE /data/v1/collections/{col}/items[/{id}]', '轻量 JSONB 文档集合增删改查', '免建表，支持分页、排序与简单字段等值筛选 filter'],
          ],
        },
      ],
      codes: [
        {
          title: 'Node / Bun 内置 KV 原子锁与字段合并示例',
          lang: 'javascript',
          code: `const DATA_URL = process.env.FNDECK_DATA_URL;
const HEADERS = {
  Authorization: \`Bearer \${process.env.FNDECK_DATA_TOKEN}\`,
  'Content-Type': 'application/json',
};

// 1. 抢占 30 秒分布式租约锁（nx: true，已被占用时返回 HTTP 409）
const lockRes = await fetch(\`\${DATA_URL}/kv/lock:room-101\`, {
  method: 'PUT',
  headers: HEADERS,
  body: JSON.stringify({ value: { owner: process.env.FNDECK_INSTANCE_ID }, nx: true, ttl_seconds: 30 }),
});
if (lockRes.status === 409) {
  throw new Error('房间锁已被其他实例持有');
}
const { item: lockItem } = await lockRes.json();

// 2. 原子合并房间状态字段（不覆盖其他并发写入的顶层字段）
await fetch(\`\${DATA_URL}/kv/room:101\`, {
  method: 'PATCH',
  headers: HEADERS,
  body: JSON.stringify({
    fields: { status: 'playing', players: 4 },
    remove_fields: ['waiting_since'],
    ttl_seconds: 3600,
  }),
});

// 3. 原子递增在线人数计数器
await fetch(\`\${DATA_URL}/kv/online:count/incr\`, {
  method: 'POST',
  headers: HEADERS,
  body: JSON.stringify({ delta: 1 }),
});

// 4. 按版本号安全释放锁（防止误删他人续期后的锁）
await fetch(\`\${DATA_URL}/kv/lock:room-101?expected_version=\${lockItem.version}\`, {
  method: 'DELETE',
  headers: HEADERS,
});`,
        },
      ],
    },
    {
      id: 'postgres',
      title: '6. 内置 PostgreSQL 与 Redis（双代理模式：HTTP API / 原生线协议）',
      shortTitle: 'PG 与 Redis',
      badge: '双模式数据层',
      summary: '平台彻底隐藏底层真实 PG（5432）与 Redis（6379）端口及密码，统一由托管数据节点 Agent 就近提供两种纯代理接入方式，开发者与 AI 可按业务形态自由二选一（亦可混用）。',
      tables: [
        {
          caption: '两种内置数据接入方式对比（均可实时精确计量 RU/WU、欠费/迁移秒级强拦截，零 Hub 数据面压力）',
          headers: ['接入方式', '自动注入变量', '适用场景', '隔离与兼容性'],
          rows: [
            ['方式一：HTTP 数据代理（Agent :18081）', 'FNDECK_DATA_URL + FNDECK_DATA_TOKEN', '轻量云函数、单文件脚本、AI 迷你工具（免装数据库驱动）', '支持 /data/v1/sql（1-RTT 单条直跑 + 读写分离）、/sql/batch 原子事务、/kv/* O(1) Lua 原子锁/CAS'],
            ['方式二：原生 PG / Redis 线协议代理（Agent :15432 / :16379）', 'DATABASE_URL + FNDECK_PG_*；REDIS_URL + FNDECK_REDIS_*', 'ORM 框架（GoFrame/GORM/Prisma/SQLAlchemy）、高并发事务、第三方开源 Docker 镜像零改造', '兼容原生 PG v3（预处理/事务/COPY）与 Redis RESP2（Hash/List/Set/ZSet/Stream/PubSub/MULTI），按应用角色与键前缀强制隔离'],
          ],
        },
      ],
      codes: [
        {
          title: '方式一：免驱动 HTTP SQL 代理与原子事务批处理示例',
          lang: 'javascript',
          code: `const DATA_URL = process.env.FNDECK_DATA_URL;
const HEADERS = {
  Authorization: \`Bearer \${process.env.FNDECK_DATA_TOKEN}\`,
  'Content-Type': 'application/json',
};

// 1. 单条参数化 SQL 查询（严格使用 $1, $2 占位符防 SQL 注入）
const queryRes = await fetch(\`\${DATA_URL}/sql\`, {
  method: 'POST',
  headers: HEADERS,
  body: JSON.stringify({
    sql: 'SELECT id, player, score FROM highscores WHERE score >= $1 ORDER BY score DESC LIMIT $2',
    params: [100, 20],
  }),
}).then((r) => r.json());

// 2. 多语句原子事务批处理（任一条失败整体自动回滚）
await fetch(\`\${DATA_URL}/sql/batch\`, {
  method: 'POST',
  headers: HEADERS,
  body: JSON.stringify({
    statements: [
      { sql: 'UPDATE wallets SET balance = balance - $1 WHERE user_id = $2', params: [50, 1001] },
      { sql: 'INSERT INTO wallet_logs(user_id, delta) VALUES ($1, $2)', params: [1001, -50] },
    ],
  }),
});`,
        },
        {
          title: '方式二：原生 PG / Redis 协议代理接入示例（标准驱动零改造）',
          lang: 'javascript',
          code: `import pg from 'pg';
import Redis from 'ioredis';

// 1. 原生 PG 驱动直连 Agent :15432 代理（亦可读取 FNDECK_PG_HOST/PORT/USER/PASS/DATABASE/SCHEMA）
const pool = new pg.Pool({ connectionString: process.env.DATABASE_URL });
const { rows } = await pool.query('SELECT id, player FROM highscores ORDER BY id DESC LIMIT $1', [20]);

// 2. 原生 Redis 驱动直连 Agent :16379 代理（亦可读取 FNDECK_REDIS_HOST/PORT/PASS/DB）
// 代理自动隔离本应用键前缀并透明适配底层单机/哨兵/Cluster，支持 String/Hash/List/Set/ZSet/PubSub/MULTI
const redis = new Redis(process.env.REDIS_URL);
await redis.hset('room:101', { status: 'playing', players: '4' });
const room = await redis.hgetall('room:101');`,
        },
      ],
      callout: {
        title: '托管数据节点 Agent 就近三协议代理规则',
        items: [
          '底层数据库零直连暴露：无论走 HTTP（:18081）还是原生线协议（PG :15432 / Redis :16379），应用容器都只连接同机房数据节点 Agent，真实 PG 5432 / Redis 6379 端口与底层密码永不进入业务容器，宿主机防火墙仅放行受控代理端口。',
          '数据互通与隔离说明：PG 的 HTTP /data/v1/sql 与原生 DATABASE_URL 共享同一个应用独立 Schema（app_<ws_id>_<app_id>）；Redis 原生线协议代理使用独立应用前缀 fnd:r:{app:<id>}:*，与 HTTP KV 的 fnd:kv:{app:<id>}:* 隔离互不覆盖，且跨集群迁移与应用销毁会自动同步搬迁/清理。',
          '实时精确计量与秒级断连：Agent 本地按每条 SQL/命令字节与行数精准累计 RU/WU 随心跳上报 Hub；欠费、冻结、限额或迁移冻结态下发至 Agent 后，新请求实时拦截且活跃 PG/Redis 长连接立即强断。',
        ],
      },
    },
    {
      id: 'scaling-billing',
      title: '7. 多实例长连接、云存储、定时任务与计费边界',
      shortTitle: '多实例与计费',
      badge: '生产进阶',
      summary: '面向实时联机与中高并发业务，平台同时支持纯 Docker 与 K3s 双引擎 0→N 自动多实例、粘性分房路由、零停机优雅排空、内置云存储与透明并发去重计费。',
      codes: [
        {
          title: '优雅排空 /__drain 与运行期实例自发现 /data/v1/endpoints',
          lang: 'javascript',
          code: `// 1. 响应发版/缩容前的优雅排空通知，提前迁移或提醒长连接客户端重连
if (url.pathname === '/__drain' && request.method === 'POST') {
  markInstanceDraining(); // 停止接收新房间分配，通知在线玩家平滑切服
  return Response.json({ draining: true });
}

// 2. 运行期免 JWT 自发现本应用全部跨节点副本与实时连接负载
const epRes = await fetch(\`\${process.env.FNDECK_DATA_URL}/endpoints\`, {
  headers: { Authorization: \`Bearer \${process.env.FNDECK_DATA_TOKEN}\` },
}).then((r) => r.json());
// 返回: { routing_strategy, sticky_key, deployments: [{ node_uid, ready_replicas, active_conns, endpoints }], gateway_hosts }`,
        },
      ],
      tables: [
        {
          caption: '进阶能力与计费/状态码速查',
          headers: ['主题', '关键机制与使用说明'],
          rows: [
            ['多实例与粘性路由', '支持 least_conn、round_robin 与 consistent_hash（按 query:room_id / header:X-Room-ID / cookie:sid / client_ip 分房）；支持 X-Fndeck-Instance 或 ?instance_id= 定向；设置 min_scale == max_scale 可锁定固定副本防有状态房间抖动'],
            ['零停机滚动更新', '每次发版严格按 maxSurge=1、maxUnavailable=0 逐个启动新副本并通过健康探针后才切流下线旧副本；旧副本若有在途长连接，先收 /__drain 并按 drain_grace_sec（默认 30s）优雅排空；首副本失败自动回滚保留全部旧版本'],
            ['内置云存储与定时任务', '通过 /data/v1/files 上传或下载业务文件（支持公开直链与签名临时链接）；在控制台或 MCP manage_cron 配置标准 5 段 Cron 定时任务，集群模式下自动分布式防重触发'],
            ['透明并发去重计费', '云函数按 vCPU·秒 + 内存 GB·秒双维度计费，同一容器并发承载多条 HTTP / WebSocket 连接时严格并发去重、只计 1 份时长，并剔除冷启动唤醒等待；默认关闭「超额转按量」，套餐用满即拦 429 绝不产生意外扣费'],
            ['常见状态码排障', '401：缺少或无效访问令牌 · 402：账户欠费/冻结 · 409：KV 租约锁或乐观锁版本冲突 · 429：触发套餐额度上限或防刷限流 · 503：跨池数据迁移短暂冻结或网关排空中'],
          ],
        },
      ],
    },
  ];
}
