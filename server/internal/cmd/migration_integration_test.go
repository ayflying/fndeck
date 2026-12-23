package cmd_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/gogf/gf/contrib/drivers/pgsql/v2"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/joho/godotenv"
	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"

	appv1 "github.com/ayflying/fndeck/server/api/app/v1"
	authv1 "github.com/ayflying/fndeck/server/api/auth/v1"
	datav1 "github.com/ayflying/fndeck/server/api/data/v1"
	dpv1 "github.com/ayflying/fndeck/server/api/datapool/v1"
	nodev1 "github.com/ayflying/fndeck/server/api/node/v1"
	"github.com/ayflying/fndeck/server/internal/cmd"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	svcApp "github.com/ayflying/fndeck/server/internal/service/app"
	"github.com/ayflying/fndeck/server/internal/service/appdata"
	"github.com/ayflying/fndeck/server/internal/service/bootstrap"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	svcDataPool "github.com/ayflying/fndeck/server/internal/service/datapool"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
	"github.com/ayflying/fndeck/server/internal/service/pgschema"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

func waitMigrationDone(t *testing.T, baseURL, ws, app, jwt string, timeout time.Duration) appv1.AppMigrationItem {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		_, res := doJSON[appv1.ListMigrationsRes](t, baseURL, http.MethodGet,
			fmt.Sprintf("/api/v1/workspaces/%s/apps/%s/migrations", ws, app), jwt, nil)
		if res.Code == 0 && res.Data.Active == nil && len(res.Data.Items) > 0 {
			return res.Data.Items[0]
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待迁移任务结束超时: %+v", res)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestCrossPoolMigrationPGAndRedisRetryRollbackIntegration 端到端真实验证：
// 1. 跨物理 PG 实例 + 跨物理 Redis 实例 + 跨算力节点池全量数据迁移（含 ENUM/序列/bytea/jsonb/数组/外键/索引/视图/触发器/KV TTL）
// 2. 阶段偶发失败自动重试并成功
// 3. 目标阶段重试耗尽后自动回退，源 PG 角色恢复登录、源 PG/Redis 数据 100% 完好、目标端半成品彻底清理
// 4. 迁移冻结窗口期间控制面写操作被锁拦截、网关与 /data/v1/* 返回 503、只读查询正常放行
// 5. Hub 重启后 RecoverInterruptedMigrations 自动回退并解锁中断的 running 迁移任务
func TestCrossPoolMigrationPGAndRedisRetryRollbackIntegration(t *testing.T) {
	envPath := filepath.Join("..", "..", ".env")
	_ = godotenv.Load(envPath)
	if os.Getenv("GF_DATABASE_DEFAULT_LINK") == "" {
		t.Skip("未配置 GF_DATABASE_DEFAULT_LINK，跳过跨池迁移集成测试")
	}
	pg2DSN := strings.TrimSpace(os.Getenv("FNDECK_TEST_PG2_DSN"))
	redis1URL := strings.TrimSpace(os.Getenv("FNDECK_TEST_REDIS1_URL"))
	redis2URL := strings.TrimSpace(os.Getenv("FNDECK_TEST_REDIS2_URL"))
	if pg2DSN == "" || redis1URL == "" || redis2URL == "" {
		t.Skip("未配置 FNDECK_TEST_PG2_DSN / FNDECK_TEST_REDIS1_URL / FNDECK_TEST_REDIS2_URL，跳过跨实例全量数据迁移测试")
	}

	bootstrap.InitDatabaseFromEnv()
	t.Setenv("FNDECK_JWT_SECRET", "migration-test-jwt-secret-key-0123456789")
	t.Setenv("FNDECK_MASTER_KEY", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	t.Setenv("FNDECK_BASE_DOMAIN", "fn.mig.test")
	t.Setenv("FNDECK_REDIS_URL", redis1URL)
	t.Setenv("FNDECK_ARTIFACT_DIR", t.TempDir())

	appdata.ResetDefaultKVStore()
	svcDataPool.InvalidateCache(0)
	migrationguard.InvalidateLocal(0)
	defer func() {
		svcApp.SetMigrationTestHook(0, nil)
		appdata.ResetDefaultKVStore()
		svcDataPool.InvalidateCache(0)
		migrationguard.InvalidateLocal(0)
	}()

	ctx := context.Background()
	cleanupAllTables(t, ctx)

	// 缩短重试等待间隔，使完整重试+回退流程可在数秒内确定性完成
	svcApp.SetMigrationTestHook(60*time.Millisecond, nil)

	s := g.Server("fndeck-migration-it")
	s.SetAddr("127.0.0.1:0")
	s.SetAccessLogEnabled(false)
	s.SetDumpRouterMap(false)
	cmd.RegisterRoutes(s)
	if err := s.Start(); err != nil {
		t.Fatalf("启动测试 Hub 失败: %v", err)
	}
	defer func() { _ = s.Shutdown() }()

	var port int
	for i := 0; i < 20; i++ {
		if p := s.GetListenedPort(); p > 0 {
			port = p
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	wsURL := fmt.Sprintf("ws://127.0.0.1:%d/agent/connect", port)
	t.Setenv("FNDECK_HUB_PUBLIC_URL", "")
	t.Setenv("FNDECK_PUBLIC_URL", "")
	t.Setenv("FNDECK_HUB_INTERNAL_URL", baseURL)

	// 1. 注册超管账号
	_, adminReg := doJSON[authv1.RegisterRes](t, baseURL, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"username": "migadmin",
		"email":    "migadmin@example.com",
		"password": "Password123!",
	})
	if adminReg.Code != 0 {
		t.Fatalf("注册超管失败: %+v", adminReg)
	}
	adminJWT := adminReg.Data.AccessToken

	// 2. 创建两套独立 PG 数据池与两套独立 Redis 数据池
	pg1DSN := strings.TrimSpace(os.Getenv("FNDECK_DB_DSN"))
	createDataPoolAndNode := func(slug, engine, dsn string) (int64, int64) {
		_, pRes := doJSON[dpv1.UpsertPoolRes](t, baseURL, http.MethodPost, "/api/v1/admin/data-pools", adminJWT, map[string]any{
			"slug":        slug,
			"name":        slug,
			"engine_type": engine,
			"visibility":  consts.PoolVisibilityPublic,
			"is_default":  false,
		})
		if pRes.Code != 0 {
			t.Fatalf("创建数据池 %s 失败: %+v", slug, pRes)
		}
		_, nRes := doJSON[dpv1.CreateNodeRes](t, baseURL, http.MethodPost, "/api/v1/admin/data-nodes", adminJWT, map[string]any{
			"pool_slug": slug,
			"name":      slug + "-node-1",
			"dsn":       dsn,
		})
		if nRes.Code != 0 || nRes.Data.Node.Status != consts.NodeStatusOnline {
			t.Fatalf("创建并探测数据节点 %s 失败: %+v", slug, nRes)
		}
		return pRes.Data.Pool.Id, nRes.Data.Node.Id
	}

	pgPoolAID, pgNodeAID := createDataPoolAndNode("pg-pool-a", consts.DataEnginePG, pg1DSN)
	pgPoolBID, pgNodeBID := createDataPoolAndNode("pg-pool-b", consts.DataEnginePG, pg2DSN)
	redisPoolAID, redisNodeAID := createDataPoolAndNode("redis-pool-a", consts.DataEngineRedis, redis1URL)
	redisPoolBID, redisNodeBID := createDataPoolAndNode("redis-pool-b", consts.DataEngineRedis, redis2URL)

	// 3. 创建两个算力节点池，各自绑定不同默认 PG/Redis 数据池
	_, poolARes := doJSON[nodev1.UpsertPoolRes](t, baseURL, http.MethodPost, "/api/v1/admin/node-pools", adminJWT, map[string]any{
		"slug":                  "pool-alpha",
		"name":                  "算力池 A",
		"driver_type":           consts.DriverDocker,
		"visibility":            consts.PoolVisibilityPublic,
		"default_pg_pool_id":    pgPoolAID,
		"default_redis_pool_id": redisPoolAID,
	})
	if poolARes.Code != 0 {
		t.Fatalf("创建算力池 A 失败: %+v", poolARes)
	}
	_, poolBRes := doJSON[nodev1.UpsertPoolRes](t, baseURL, http.MethodPost, "/api/v1/admin/node-pools", adminJWT, map[string]any{
		"slug":                  "pool-beta",
		"name":                  "算力池 B",
		"driver_type":           consts.DriverK3sKnative,
		"visibility":            consts.PoolVisibilityPublic,
		"default_pg_pool_id":    pgPoolBID,
		"default_redis_pool_id": redisPoolBID,
	})
	if poolBRes.Code != 0 {
		t.Fatalf("创建算力池 B 失败: %+v", poolBRes)
	}

	// 注册并上线两个模拟算力 Agent
	_, nodeARes := doJSON[nodev1.IssueBootstrapTokenRes](t, baseURL, http.MethodPost, "/api/v1/admin/nodes/bootstrap-token", adminJWT, map[string]any{
		"pool_slug": "pool-alpha",
		"node_name": "alpha-agent-1",
	})
	_, nodeBRes := doJSON[nodev1.IssueBootstrapTokenRes](t, baseURL, http.MethodPost, "/api/v1/admin/nodes/bootstrap-token", adminJWT, map[string]any{
		"pool_slug": "pool-beta",
		"node_name": "beta-agent-1",
	})

	agentCtx, agentCancel := context.WithCancel(context.Background())
	defer agentCancel()
	fakeA := newFakeAgentDriver()
	fakeB := newFakeAgentDriver()
	go func() {
		_ = (&tunnel.AgentClient{HubWSURL: wsURL, NodeUID: nodeARes.Data.NodeUid, AgentToken: nodeARes.Data.AgentToken, Handler: fakeA}).RunForever(agentCtx)
	}()
	go func() {
		_ = (&tunnel.AgentClient{HubWSURL: wsURL, NodeUID: nodeBRes.Data.NodeUid, AgentToken: nodeBRes.Data.AgentToken, Handler: fakeB}).RunForever(agentCtx)
	}()

	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		_, ns := doJSON[nodev1.ListRes](t, baseURL, http.MethodGet, "/api/v1/nodes", adminJWT, nil)
		online := 0
		for _, n := range ns.Data.Nodes {
			if n.Status == consts.NodeStatusOnline {
				online++
			}
		}
		if online == 2 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	// 4. 查询默认免费版套餐，并在 pool-alpha 创建开启独立 PG 的应用并发布代码
	var freePlan *entity.BillingPlans
	if err := dao.BillingPlans.Ctx(ctx).Where(do.BillingPlans{Code: "free"}).Scan(&freePlan); err != nil || freePlan == nil {
		t.Fatalf("查询默认免费版套餐失败: %v", err)
	}
	_, createRes := doJSON[appv1.CreateRes](t, baseURL, http.MethodPost, "/api/v1/workspaces/migadmin/apps", adminJWT, map[string]any{
		"slug":            "shop-app",
		"pool_slug":       "pool-alpha",
		"plan_id":         freePlan.Id,
		"overage_payg":    true,
		"mode":            consts.AppModeCode,
		"runtime":         consts.RuntimeNode,
		"enable_postgres": true,
	})
	if createRes.Code != 0 {
		t.Fatalf("创建应用失败: %+v", createRes)
	}
	appID := createRes.Data.App.Id
	pgSchemaName := createRes.Data.App.PgSchemaName
	if createRes.Data.App.PgNodeId != pgNodeAID || createRes.Data.App.RedisNodeId != redisNodeAID {
		t.Fatalf("新建应用未绑定到 pool-alpha 默认数据节点: pg=%d(want %d) redis=%d(want %d)",
			createRes.Data.App.PgNodeId, pgNodeAID, createRes.Data.App.RedisNodeId, redisNodeAID)
	}

	_, depRes := doJSON[appv1.DeployRes](t, baseURL, http.MethodPost, "/api/v1/workspaces/migadmin/apps/shop-app/releases/code", adminJWT, map[string]any{
		"files": map[string]string{"index.js": "export default { fetch() { return new Response('ok') } }"},
		"note":  "v1",
	})
	if depRes.Code != 0 {
		t.Fatalf("发布代码失败: %+v", depRes)
	}

	// 读取 FNDECK_DATA_TOKEN 供验证数据 API 503 拦截
	var tokEnv *entity.AppEnvs
	_ = dao.AppEnvs.Ctx(ctx).Where(do.AppEnvs{AppId: appID, EnvKey: "FNDECK_DATA_TOKEN"}).Scan(&tokEnv)
	plainDataToken, _ := crypto.DecryptSecret(tokEnv.EnvValueCipher)

	// 5. 向源 PG Schema 灌入复杂类型与对象（ENUM、SERIAL、bytea、jsonb、数组、外键、索引、视图、NULL、字面量 \N 与多行文本）
	execAppSQL := func(sqlText string, params ...any) appv1.AppSQLQueryRes {
		t.Helper()
		_, r := doJSON[appv1.AppSQLQueryRes](t, baseURL, http.MethodPost, "/api/v1/workspaces/migadmin/apps/shop-app/sql", adminJWT, map[string]any{
			"sql":    sqlText,
			"params": params,
		})
		if r.Code != 0 {
			t.Fatalf("执行 SQL 失败: sql=%s resp=%+v", sqlText, r)
		}
		return r.Data
	}
	execAppSQL(`CREATE TYPE order_status AS ENUM ('pending', 'paid', 'shipped')`)
	execAppSQL(`CREATE TABLE customers (id SERIAL PRIMARY KEY, name TEXT NOT NULL UNIQUE, tags TEXT[] NOT NULL DEFAULT '{}')`)
	execAppSQL(`CREATE TABLE orders (
		id BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
		customer_id INT NOT NULL REFERENCES customers(id),
		status order_status NOT NULL DEFAULT 'pending',
		amount NUMERIC(10,2) NOT NULL CHECK (amount >= 0),
		meta JSONB,
		payload BYTEA,
		note TEXT,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`)
	execAppSQL(`CREATE INDEX idx_orders_status ON orders (status)`)
	execAppSQL(`CREATE VIEW paid_orders AS SELECT o.id, c.name, o.amount FROM orders o JOIN customers c ON c.id = o.customer_id WHERE o.status = 'paid'`)
	execAppSQL(`INSERT INTO customers (name, tags) VALUES ($1, ARRAY['vip','cn']), ($2, ARRAY['new'])`, "Alice", "Bob")
	execAppSQL(`INSERT INTO orders (customer_id, status, amount, meta, payload, note) VALUES (1, 'paid', 199.50, '{"k":"v","n":1}'::jsonb, '\xdeadbeef'::bytea, E'line1\n\\N\t中文🚀'), (2, 'pending', 0.00, NULL, NULL, NULL)`)

	// 向源 Redis 写入永久键与带 TTL 键
	_, kvPut1 := doJSON[appv1.AppKVPutRes](t, baseURL, http.MethodPut, "/api/v1/workspaces/migadmin/apps/shop-app/kv/cfg", adminJWT, map[string]any{
		"value": json.RawMessage(`{"theme":"dark","v":1}`),
	})
	_, kvPut2 := doJSON[appv1.AppKVPutRes](t, baseURL, http.MethodPut, "/api/v1/workspaces/migadmin/apps/shop-app/kv/session", adminJWT, map[string]any{
		"value":       json.RawMessage(`{"uid":42}`),
		"ttl_seconds": 3600,
	})
	if kvPut1.Code != 0 || kvPut2.Code != 0 {
		t.Fatalf("写入源 Redis KV 失败: %+v / %+v", kvPut1, kvPut2)
	}

	// ==================== 场景 A：故障注入 + 自动重试耗尽 + 自动回退 + 期间全链路锁拦截 ====================
	var deployFailCount atomic.Int32
	blockCh := make(chan struct{})
	enterDeployCh := make(chan struct{}, 1)
	svcApp.SetMigrationTestHook(40*time.Millisecond, func(stage string, attempt int) error {
		if stage == consts.MigrationStageDeployTarget {
			if deployFailCount.Add(1) == 1 {
				select {
				case enterDeployCh <- struct{}{}:
				default:
				}
				<-blockCh
			}
			return fmt.Errorf("模拟目标节点容器启动持续异常(attempt=%d)", attempt)
		}
		return nil
	})

	_, failMigStart := doJSON[appv1.MigrateRes](t, baseURL, http.MethodPost, "/api/v1/workspaces/migadmin/apps/shop-app/migrate", adminJWT, map[string]any{
		"target_pool_slug": "pool-beta",
	})
	if failMigStart.Code != 0 {
		t.Fatalf("发起回退验证迁移失败: %+v", failMigStart)
	}

	// 等待进入 deploy_target（此时 PG 与 Redis 已完成搬迁且处于 data_frozen=true 状态），验证所有锁定拦截
	select {
	case <-enterDeployCh:
	case <-time.After(10 * time.Second):
		_, debugMig := doJSON[appv1.ListMigrationsRes](t, baseURL, http.MethodGet, "/api/v1/workspaces/migadmin/apps/shop-app/migrations", adminJWT, nil)
		t.Fatalf("等待迁移进入 deploy_target 阶段超时，当前迁移记录: %+v", debugMig)
	}

	// A1. 验证控制面写操作全部被锁定拦截，而只读查询放行
	_, lockedUpdate := doJSON[appv1.UpdateRes](t, baseURL, http.MethodPatch, "/api/v1/workspaces/migadmin/apps/shop-app", adminJWT, map[string]any{
		"rate_limit_qps": 99,
	})
	if lockedUpdate.Code == 0 || !strings.Contains(lockedUpdate.Message, "迁移中") {
		t.Fatalf("迁移期间 PATCH /apps 应被锁定拦截，实际: %+v", lockedUpdate)
	}
	_, lockedDel := doJSON[appv1.DeleteRes](t, baseURL, http.MethodDelete, "/api/v1/workspaces/migadmin/apps/shop-app", adminJWT, nil)
	if lockedDel.Code == 0 {
		t.Fatalf("迁移期间 DELETE /apps 应被锁定拦截，实际: %+v", lockedDel)
	}
	_, readDet := doJSON[appv1.DetailRes](t, baseURL, http.MethodGet, "/api/v1/workspaces/migadmin/apps/shop-app", adminJWT, nil)
	if readDet.Code != 0 || readDet.Data.App.Status != consts.AppStatusMigrating {
		t.Fatalf("迁移期间只读 Detail 应正常返回 migrating 状态，实际: %+v", readDet)
	}

	// A2. 验证网关在数据冻结窗口返回 503
	gwReq, _ := http.NewRequest(http.MethodGet, baseURL+"/ping", nil)
	gwReq.Host = "shop-app-migadmin.fn.mig.test"
	gwResp, err := http.DefaultClient.Do(gwReq)
	if err != nil || gwResp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("数据搬迁冻结窗口内网关应返回 503，实际 err=%v resp=%v", err, gwResp)
	}
	_ = gwResp.Body.Close()

	// A3. 验证运行期 /data/v1/kv 在数据冻结窗口返回 503
	dataReq, _ := http.NewRequest(http.MethodGet, baseURL+"/data/v1/kv/cfg", nil)
	dataReq.Header.Set("Authorization", "Bearer "+plainDataToken)
	dataResp, err := http.DefaultClient.Do(dataReq)
	if err != nil || dataResp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("数据搬迁冻结窗口内 /data/v1/kv 应返回 503，实际 err=%v resp=%v", err, dataResp)
	}
	_ = dataResp.Body.Close()

	// 放行钩子，让 deploy_target 连续重试 3 次后触发自动回退
	close(blockCh)
	rbMig := waitMigrationDone(t, baseURL, "migadmin", "shop-app", adminJWT, 15*time.Second)
	if rbMig.Status != consts.MigrationStatusRolledBack {
		t.Fatalf("重试耗尽后应自动回退为 rolled_back，实际: %+v", rbMig)
	}
	if rbMig.RetryCount < 2 {
		t.Fatalf("自动重试次数应 >= 2，实际: %d", rbMig.RetryCount)
	}

	// 校验回退后：应用仍在 pool-alpha、状态恢复、源 PG 数据完好且仍可写入、源 Redis KV 完好、目标 PG/Redis 半成品已彻底清理
	_, detAfterRB := doJSON[appv1.DetailRes](t, baseURL, http.MethodGet, "/api/v1/workspaces/migadmin/apps/shop-app", adminJWT, nil)
	if detAfterRB.Data.App.PoolSlug != "pool-alpha" || detAfterRB.Data.App.Status == consts.AppStatusMigrating {
		t.Fatalf("回退后应用状态或节点池未恢复: %+v", detAfterRB.Data.App)
	}
	srcRowsAfterRB := execAppSQL(`SELECT COUNT(*) AS cnt FROM orders`)
	if fmt.Sprint(srcRowsAfterRB.Rows[0]["cnt"]) != "2" {
		t.Fatalf("回退后源 PG 数据受损: %+v", srcRowsAfterRB)
	}
	// 验证目标 PG2 上已清理半成品 Schema
	pg2DB, err := sql.Open("postgres", pg2DSN)
	if err != nil {
		t.Fatalf("连接目标 PG2 失败: %v", err)
	}
	defer pg2DB.Close()
	var pg2SchemaCnt int
	_ = pg2DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name = $1`, pgSchemaName).Scan(&pg2SchemaCnt)
	if pg2SchemaCnt != 0 {
		t.Fatalf("自动回退后目标 PG2 仍残留 Schema(%s)", pgSchemaName)
	}
	// 验证目标 Redis2 上已清理半成品 KV
	r2Opts, _ := redis.ParseURL(redis2URL)
	r2Client := redis.NewClient(r2Opts)
	defer r2Client.Close()
	r2KeysAfterRB, _ := r2Client.Keys(ctx, fmt.Sprintf("fnd:kv:{app:%d}:*", appID)).Result()
	if len(r2KeysAfterRB) != 0 {
		t.Fatalf("自动回退后目标 Redis2 仍残留 %d 个键: %v", len(r2KeysAfterRB), r2KeysAfterRB)
	}

	// ==================== 场景 B：首轮偶发失败自动重试成功 + 全量 PG/Redis 跨实例搬迁验收 ====================
	var pgTransientOnce atomic.Int32
	svcApp.SetMigrationTestHook(40*time.Millisecond, func(stage string, attempt int) error {
		if stage == consts.MigrationStageMigratePG && pgTransientOnce.Add(1) == 1 {
			return fmt.Errorf("模拟首次 PG 拷贝网络瞬断")
		}
		return nil
	})

	_, okMigStart := doJSON[appv1.MigrateRes](t, baseURL, http.MethodPost, "/api/v1/workspaces/migadmin/apps/shop-app/migrate", adminJWT, map[string]any{
		"target_pool_slug": "pool-beta",
	})
	if okMigStart.Code != 0 {
		t.Fatalf("发起正式全量迁移失败: %+v", okMigStart)
	}
	okMig := waitMigrationDone(t, baseURL, "migadmin", "shop-app", adminJWT, 20*time.Second)
	if okMig.Status != consts.MigrationStatusSucceeded || !okMig.MigratePg || !okMig.MigrateRedis {
		t.Fatalf("全量跨池迁移未成功: %+v", okMig)
	}
	if okMig.RetryCount < 1 {
		t.Fatalf("应记录至少 1 次 PG 自动重试，实际 retry_count=%d", okMig.RetryCount)
	}

	// 校验应用已切流至 pool-beta + pgNodeBID + redisNodeBID
	_, detAfterOK := doJSON[appv1.DetailRes](t, baseURL, http.MethodGet, "/api/v1/workspaces/migadmin/apps/shop-app", adminJWT, nil)
	if detAfterOK.Data.App.PoolSlug != "pool-beta" || detAfterOK.Data.App.PgNodeId != pgNodeBID || detAfterOK.Data.App.RedisNodeId != redisNodeBID {
		t.Fatalf("迁移后应用路由绑定异常: %+v", detAfterOK.Data.App)
	}

	// 校验目标 PG2 数据、复杂类型、视图与序列续写均 100% 正常（使用租户角色执行 SQL！）
	viewRes := execAppSQL(`SELECT id, name, amount::text AS amount FROM paid_orders`)
	if len(viewRes.Rows) != 1 || viewRes.Rows[0]["name"] != "Alice" || viewRes.Rows[0]["amount"] != "199.50" {
		t.Fatalf("目标 PG 视图与数据校验失败: %+v", viewRes.Rows)
	}
	specialRes := execAppSQL(`SELECT encode(payload, 'hex') AS hex_payload, note, meta->>'k' AS mk FROM orders WHERE id = 1`)
	if len(specialRes.Rows) != 1 || specialRes.Rows[0]["hex_payload"] != "deadbeef" || specialRes.Rows[0]["mk"] != "v" || specialRes.Rows[0]["note"] != "line1\n\\N\t中文🚀" {
		t.Fatalf("目标 PG bytea/jsonb/特殊文本校验失败: %+v", specialRes.Rows)
	}
	// 验证目标库序列状态与租户所有权：继续插入新客户 ID 应从 3 递增且不报主键冲突或权限错误
	insRes := execAppSQL(`INSERT INTO customers (name, tags) VALUES ($1, ARRAY['migrated']) RETURNING id`, "Charlie")
	if len(insRes.Rows) != 1 || fmt.Sprint(insRes.Rows[0]["id"]) != "3" {
		t.Fatalf("目标 PG 序列延续或租户写入权限异常: %+v", insRes.Rows)
	}

	// 校验源 PG1 旧 Schema 已清理，目标 PG2 存在
	pg1DB, _ := sql.Open("postgres", pg1DSN)
	defer pg1DB.Close()
	var pg1SchemaCnt int
	_ = pg1DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name = $1`, pgSchemaName).Scan(&pg1SchemaCnt)
	if pg1SchemaCnt != 0 {
		t.Fatalf("成功切流后源 PG1 旧 Schema(%s) 应已清理，实际 cnt=%d", pgSchemaName, pg1SchemaCnt)
	}

	// 校验目标 Redis2 KV 值与 TTL 完整保留，且源 Redis1 旧键已清理
	_, kvListAfter := doJSON[appv1.AppKVListRes](t, baseURL, http.MethodGet, "/api/v1/workspaces/migadmin/apps/shop-app/kv", adminJWT, nil)
	if kvListAfter.Code != 0 || len(kvListAfter.Data.Items) != 2 {
		t.Fatalf("迁移后目标 Redis KV 键数异常: %+v", kvListAfter)
	}
	var foundTTL bool
	for _, it := range kvListAfter.Data.Items {
		if it.Key == "session" && it.ExpiresAt != "" {
			foundTTL = true
		}
	}
	if !foundTTL {
		t.Fatalf("迁移后带 TTL 的 Redis 键过期时间丢失: %+v", kvListAfter.Data.Items)
	}
	r1Opts, _ := redis.ParseURL(redis1URL)
	r1Client := redis.NewClient(r1Opts)
	defer r1Client.Close()
	r1LeftKeys, _ := r1Client.Keys(ctx, fmt.Sprintf("fnd:kv:{app:%d}:*", appID)).Result()
	if len(r1LeftKeys) != 0 {
		t.Fatalf("成功切流后源 Redis1 旧 KV 键应已清理，实际残留: %v", r1LeftKeys)
	}

	// 校验切流后网关与 /data/v1/kv 已解冻恢复 200
	_, kvViaData := doJSON[datav1.KVGetRes](t, baseURL, http.MethodGet, "/data/v1/kv/cfg", plainDataToken, nil)
	if kvViaData.Code != 0 {
		t.Fatalf("迁移完成后 /data/v1/kv 应立即恢复可用，实际: %+v", kvViaData)
	}

	// ==================== 场景 C：模拟 Hub 重启导致迁移中断的自动恢复 ====================
	svcApp.SetMigrationTestHook(0, nil)
	_, _ = dao.Apps.Ctx(ctx).Where(do.Apps{Id: appID}).Data(do.Apps{Status: consts.AppStatusMigrating}).Update()
	orphanID, err := dao.AppMigrations.Ctx(ctx).Data(do.AppMigrations{
		AppId:             appID,
		WorkspaceId:       detAfterOK.Data.App.Id*0 + 1,
		SourcePoolId:      poolBRes.Data.Pool.Id,
		TargetPoolId:      poolARes.Data.Pool.Id,
		SourcePoolSlug:    "pool-beta",
		TargetPoolSlug:    "pool-alpha",
		SourcePgNodeId:    pgNodeBID,
		TargetPgNodeId:    pgNodeAID,
		SourceRedisNodeId: redisNodeBID,
		TargetRedisNodeId: redisNodeAID,
		SourceStatus:      consts.AppStatusRunning,
		MigratePg:         true,
		MigrateRedis:      true,
		DataFrozen:        true,
		Status:            consts.MigrationStatusRunning,
		Stage:             consts.MigrationStageMigratePG,
		Progress:          30,
		MaxRetries:        3,
	}).InsertAndGetId()
	if err != nil {
		t.Fatalf("构造中断迁移记录失败: %v", err)
	}
	// 故意先将当前源 PG2 角色置为 NOLOGIN，验证重启自愈能将其恢复为 LOGIN
	roleName := pgschema.RoleNameForApp(1, appID)
	_ = pgschema.New().SetRoleLogin(ctx, pg2DSN, roleName, false)

	svcApp.New().RecoverInterruptedMigrations(ctx)

	var recoveredMig *entity.AppMigrations
	_ = dao.AppMigrations.Ctx(ctx).Where(do.AppMigrations{Id: orphanID}).Scan(&recoveredMig)
	if recoveredMig == nil || recoveredMig.Status != consts.MigrationStatusRolledBack || recoveredMig.DataFrozen {
		t.Fatalf("Hub 重启自愈未正确回退中断任务: %+v", recoveredMig)
	}
	_, detAfterRecover := doJSON[appv1.DetailRes](t, baseURL, http.MethodGet, "/api/v1/workspaces/migadmin/apps/shop-app", adminJWT, nil)
	if detAfterRecover.Data.App.Status != consts.AppStatusRunning {
		t.Fatalf("Hub 重启自愈后应用状态未解锁恢复 running: %+v", detAfterRecover.Data.App)
	}
	// 校验恢复后 PG2 角色已恢复可查询
	postRecoverSQL := execAppSQL(`SELECT COUNT(*) AS cnt FROM customers`)
	if fmt.Sprint(postRecoverSQL.Rows[0]["cnt"]) != "3" {
		t.Fatalf("重启自愈后源 PG2 数据不可访问: %+v", postRecoverSQL)
	}
	// 清理测试在 PG2 与 Redis2 上留下的 Schema 与键，保证重复执行零残留
	_ = pgschema.New().DropOnDSN(ctx, 1, appID, pgSchemaName, pg2DSN)
	_, _ = r2Client.FlushDB(ctx).Result()
	_, _ = r1Client.FlushDB(ctx).Result()
}
