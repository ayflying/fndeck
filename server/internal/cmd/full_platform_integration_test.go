package cmd_test

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/gogf/gf/contrib/drivers/pgsql/v2"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/joho/godotenv"
	_ "github.com/lib/pq"

	adminv1 "github.com/ayflying/fndeck/server/api/admin/v1"
	appv1 "github.com/ayflying/fndeck/server/api/app/v1"
	authv1 "github.com/ayflying/fndeck/server/api/auth/v1"
	datav1 "github.com/ayflying/fndeck/server/api/data/v1"
	nodev1 "github.com/ayflying/fndeck/server/api/node/v1"
	tokenv1 "github.com/ayflying/fndeck/server/api/token/v1"
	"github.com/ayflying/fndeck/server/internal/cmd"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/bootstrap"
	"github.com/ayflying/fndeck/server/internal/service/sysconfig"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// fakeAgentDriver 用于在不依赖本机 Docker Daemon 的环境下，真实测试 WSS+yamux 隧道控制流与流量穿透。
type fakeAgentDriver struct {
	mu           sync.Mutex
	lastSpecs    map[int64]tunnel.ReleaseSpec
	deletedApps  map[int64]bool
	seenDepsHash map[string]bool
	rawLogs      map[int64][]string
}

func newFakeAgentDriver() *fakeAgentDriver {
	return &fakeAgentDriver{
		lastSpecs:    make(map[int64]tunnel.ReleaseSpec),
		deletedApps:  make(map[int64]bool),
		seenDepsHash: make(map[string]bool),
		rawLogs:      make(map[int64][]string),
	}
}

func (f *fakeAgentDriver) HandleApplyRelease(_ context.Context, spec tunnel.ReleaseSpec) (*tunnel.ApplyReleaseResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastSpecs[spec.AppID] = spec
	hit := false
	if spec.DepsHash != "" {
		if f.seenDepsHash[spec.DepsHash] {
			hit = true
		} else {
			f.seenDepsHash[spec.DepsHash] = true
		}
	}
	secretVal := spec.EnvVars["OPENAI_API_KEY"]
	f.rawLogs[spec.AppID] = []string{
		fmt.Sprintf("boot app=%s release=%d", spec.AppSlug, spec.ReleaseID),
		fmt.Sprintf("debug leaked_key=%s", secretVal),
	}
	return &tunnel.ApplyReleaseResult{
		Status:       consts.AppStatusRunning,
		Replicas:     1,
		DepsCacheHit: hit,
		BuildLogs:    "mock apply ok",
	}, nil
}

func (f *fakeAgentDriver) HandleDeleteApp(_ context.Context, req tunnel.DeleteAppRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletedApps[req.AppID] = true
	delete(f.lastSpecs, req.AppID)
	return nil
}

func (f *fakeAgentDriver) HandleGetLogs(_ context.Context, req tunnel.GetLogsRequest) (*tunnel.GetLogsResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return &tunnel.GetLogsResult{Lines: append([]string{}, f.rawLogs[req.AppID]...)}, nil
}

func (f *fakeAgentDriver) HandleProxyStream(_ context.Context, hdr tunnel.ProxyHeader, stream net.Conn, buffered io.Reader) error {
	req, err := http.ReadRequest(bufio.NewReader(buffered))
	if err != nil {
		return err
	}
	body := fmt.Sprintf(`{"proxied":true,"workspace":"%s","app":"%s","path":"%s"}`, hdr.WorkspaceSlug, hdr.AppSlug, req.URL.Path)
	respText := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
	_, err = stream.Write([]byte(respText))
	return err
}

func (f *fakeAgentDriver) CollectHeartbeat(_ context.Context) tunnel.HeartbeatPayload {
	f.mu.Lock()
	defer f.mu.Unlock()
	reps := make(map[int64]int, len(f.lastSpecs))
	for id := range f.lastSpecs {
		reps[id] = 1
	}
	return tunnel.HeartbeatPayload{
		Arch:        "amd64",
		ActiveApps:  len(f.lastSpecs),
		AppReplicas: reps,
	}
}

func cleanupAllTables(t *testing.T, ctx context.Context) {
	t.Helper()
	_, err := g.DB().Exec(ctx, "TRUNCATE TABLE app_migrations, alert_events, alert_channels, app_static_sites, app_files, app_subscriptions, billing_ledger, billing_usage_hourly, billing_daily_limits, user_billing_accounts, app_collection_items, app_kv, app_envs, app_releases, apps, nodes, node_pools, data_nodes, data_pools, user_group_members, user_groups, api_tokens, workspace_members, workspaces, users RESTART IDENTITY CASCADE")
	if err != nil {
		t.Fatalf("清理全量测试表失败: %v", err)
	}
}

func callMCP(t *testing.T, baseURL, bearer, method string, params any) map[string]any {
	t.Helper()
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
		"params":  params,
	}
	b, _ := json.Marshal(payload)
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/mcp", strings.NewReader(string(b)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+bearer)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求 /mcp %s 失败: %v", method, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/mcp %s 状态码异常=%d, body=%s", method, resp.StatusCode, string(raw))
	}
	var out map[string]any
	if err = json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("解析 /mcp 响应失败: %v, raw=%s", err, string(raw))
	}
	return out
}

func TestFullPlatformTunnelGatewayMCPAndPGSchemaIntegration(t *testing.T) {
	envPath := filepath.Join("..", "..", ".env")
	_ = godotenv.Load(envPath)
	if os.Getenv("GF_DATABASE_DEFAULT_LINK") == "" {
		t.Skip("未配置 GF_DATABASE_DEFAULT_LINK，跳过全链路端到端集成测试")
	}
	bootstrap.InitDatabaseFromEnv()
	t.Setenv("FNDECK_ARTIFACT_DIR", t.TempDir())
	t.Setenv("FNDECK_BASE_DOMAIN", "fn.local.test")

	ctx := context.Background()
	cleanupAllTables(t, ctx)
	t.Cleanup(func() {
		cleanupAllTables(t, ctx)
	})

	s := g.Server("fndeck-test-full")
	s.SetAccessLogEnabled(false)
	s.SetDumpRouterMap(false)
	s.SetAddr("127.0.0.1:0")
	cmd.RegisterRoutes(s)
	if err := s.Start(); err != nil {
		t.Fatalf("启动测试服务失败: %v", err)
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
	wsBaseURL := fmt.Sprintf("ws://127.0.0.1:%d/agent/connect", port)
	// 隔离宿主机/CI 的公网 Hub 配置，集成测试必须使用本次随机监听端口。
	t.Setenv("FNDECK_HUB_PUBLIC_URL", "")
	t.Setenv("FNDECK_PUBLIC_URL", "")
	t.Setenv("FNDECK_HUB_INTERNAL_URL", baseURL)

	// 1. 注册超管 alice 与普通用户 bob
	_, regAlice := doJSON[authv1.RegisterRes](t, baseURL, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"username": "alice", "email": "alice@fndeck.test", "password": "AlicePass#2026",
	})
	_, regBob := doJSON[authv1.RegisterRes](t, baseURL, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"username": "bob", "email": "bob@fndeck.test", "password": "BobPass#2026",
	})
	aliceJWT := regAlice.Data.AccessToken
	bobJWT := regBob.Data.AccessToken

	// 2. 创建私有 Docker 池（仅超管）与公开 K3s 池，验证普通用户无法看到私有池
	_, privPool := doJSON[nodev1.UpsertPoolRes](t, baseURL, http.MethodPost, "/api/v1/admin/node-pools", aliceJWT, map[string]any{
		"slug": "private-docker", "name": "私有 Docker 池", "driver_type": consts.DriverDocker, "visibility": consts.PoolVisibilityAdminOnly,
	})
	_, pubPool := doJSON[nodev1.UpsertPoolRes](t, baseURL, http.MethodPost, "/api/v1/admin/node-pools", aliceJWT, map[string]any{
		"slug": "public-k3s", "name": "公共 K3s 弹性池", "driver_type": consts.DriverK3sKnative, "visibility": consts.PoolVisibilityPublic,
	})
	if privPool.Code != 0 || pubPool.Code != 0 {
		t.Fatalf("创建节点池失败: priv=%+v pub=%+v", privPool, pubPool)
	}

	_, bobNodes := doJSON[nodev1.ListRes](t, baseURL, http.MethodGet, "/api/v1/nodes?workspace=bob", bobJWT, nil)
	if len(bobNodes.Data.Pools) != 1 || bobNodes.Data.Pools[0].Slug != "public-k3s" {
		t.Fatalf("普通用户只能看到 public-k3s，实际=%+v", bobNodes.Data.Pools)
	}
	_, bobPrivApp := doJSON[appv1.CreateRes](t, baseURL, http.MethodPost, "/api/v1/workspaces/bob/apps", bobJWT, map[string]any{
		"slug": "bad-app", "pool_slug": "private-docker", "plan_id": 1, "mode": "code", "runtime": "node",
	})
	if bobPrivApp.Code == 0 {
		t.Fatalf("普通用户不应被允许在 admin_only 节点池创建应用")
	}

	// 3. 签发两个 Agent 凭据并通过真实 WSS+yamux 隧道接入 Hub
	_, dockerCred := doJSON[nodev1.IssueBootstrapTokenRes](t, baseURL, http.MethodPost, "/api/v1/admin/nodes/bootstrap-token", aliceJWT, map[string]any{
		"pool_slug": "private-docker", "node_name": "edge-docker-01",
	})
	_, k3sCred := doJSON[nodev1.IssueBootstrapTokenRes](t, baseURL, http.MethodPost, "/api/v1/admin/nodes/bootstrap-token", aliceJWT, map[string]any{
		"pool_slug": "public-k3s", "node_name": "k3s-cluster-01",
	})

	agentCtx, cancelAgents := context.WithCancel(context.Background())
	defer cancelAgents()

	dockerFake := newFakeAgentDriver()
	k3sFake := newFakeAgentDriver()
	go func() {
		_ = (&tunnel.AgentClient{HubWSURL: wsBaseURL, NodeUID: dockerCred.Data.NodeUid, AgentToken: dockerCred.Data.AgentToken, Handler: dockerFake}).RunForever(agentCtx)
	}()
	go func() {
		_ = (&tunnel.AgentClient{HubWSURL: wsBaseURL, NodeUID: k3sCred.Data.NodeUid, AgentToken: k3sCred.Data.AgentToken, Handler: k3sFake}).RunForever(agentCtx)
	}()

	// 等待两个 Agent 隧道上线
	for i := 0; i < 40; i++ {
		if tunnel.DefaultHub().IsOnline(dockerCred.Data.NodeUid) && tunnel.DefaultHub().IsOnline(k3sCred.Data.NodeUid) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !tunnel.DefaultHub().IsOnline(dockerCred.Data.NodeUid) || !tunnel.DefaultHub().IsOnline(k3sCred.Data.NodeUid) {
		t.Fatalf("模拟 Agent 隧道未能成功连上 Hub")
	}

	// 经真实鉴权和路由校验资源查询，普通用户不能通过指定 UID 读取私有池。
	resourceURL := "/api/v1/dashboard?resource_minutes=1440&resource_uid=" + dockerCred.Data.NodeUid
	_, overview := doJSON[adminv1.DashboardRes](t, baseURL, http.MethodGet, resourceURL+"&ws=alice", aliceJWT, nil)
	if overview.Code != 0 || len(overview.Data.ResourceSeries) != 180 || len(overview.Data.Resources) < 2 {
		t.Fatalf("仪表盘资源查询失败，响应码 %d", overview.Code)
	}
	_, denied := doJSON[adminv1.DashboardRes](t, baseURL, http.MethodGet, resourceURL+"&ws=bob", bobJWT, nil)
	if denied.Code == 0 {
		t.Fatal("未获授权的节点历史不应可见")
	}
	// 节点与池管理页及物理节点明细仅平台超管可见：普通用户调 /api/v1/nodes 不返回物理节点明细，调 /api/v1/data-pools 被拒
	_, bobNodesAfterJoin := doJSON[nodev1.ListRes](t, baseURL, http.MethodGet, "/api/v1/nodes?workspace=bob", bobJWT, nil)
	if bobNodesAfterJoin.Code != 0 || len(bobNodesAfterJoin.Data.Pools) != 1 || len(bobNodesAfterJoin.Data.Nodes) != 0 {
		t.Fatalf("普通用户仅应拿到可调度节点池且不暴露物理节点明细，实际=%+v", bobNodesAfterJoin.Data)
	}
	_, bobDataPools := doJSON[map[string]any](t, baseURL, http.MethodGet, "/api/v1/data-pools?workspace=bob", bobJWT, nil)
	if bobDataPools.Code == 0 {
		t.Fatalf("普通用户不应有权限访问数据池管理列表")
	}

	// 4. 签发全权 PAT，通过标准 MCP 协议跑完 13 工具闭环（含 list_workspaces 与仅限免费版的 create_app）
	_, patRes := doJSON[tokenv1.CreateRes](t, baseURL, http.MethodPost, "/api/v1/tokens", aliceJWT, map[string]any{
		"name": "ai-agent", "workspace_slug": "alice", "scopes": []string{consts.ScopeAll},
	})
	aiPAT := patRes.Data.PlainToken

	initResp := callMCP(t, baseURL, aiPAT, "initialize", map[string]any{})
	if initResp["error"] != nil {
		t.Fatalf("MCP initialize 失败: %+v", initResp)
	}
	toolsResp := callMCP(t, baseURL, aiPAT, "tools/list", map[string]any{})
	tools := toolsResp["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 13 {
		t.Fatalf("MCP 工具数量应为 13，实际=%d", len(tools))
	}
	wsCall := callMCP(t, baseURL, aiPAT, "tools/call", map[string]any{
		"name":      "list_workspaces",
		"arguments": map[string]any{},
	})
	if resObj, ok := wsCall["result"].(map[string]any); !ok || resObj["isError"] == true {
		t.Fatalf("MCP list_workspaces 调用失败: %+v", wsCall)
	}

	// 验证 MCP create_app 可新建免费版应用（强制绑定免费套餐且关闭超额按量）
	mcpCreateCall := callMCP(t, baseURL, aiPAT, "tools/call", map[string]any{
		"name": "create_app",
		"arguments": map[string]any{
			"slug": "mcp-free-app", "mode": "code", "runtime": "node", "pool_slug": "private-docker",
		},
	})
	if resObj, ok := mcpCreateCall["result"].(map[string]any); !ok || resObj["isError"] == true {
		t.Fatalf("MCP create_app 创建免费应用失败: %+v", mcpCreateCall)
	}
	if sc, ok := mcpCreateCall["result"].(map[string]any)["structuredContent"].(map[string]any); ok {
		appObj, _ := sc["app"].(map[string]any)
		planObj, _ := appObj["active_plan"].(map[string]any)
		if planObj == nil || planObj["plan_code"] != "free" || planObj["overage_payg"] == true {
			t.Fatalf("MCP create_app 必须绑定免费套餐且关闭超额按量: %+v", sc)
		}
	}

	// 查询可选套餐列表获取免费版与付费版 plan_id
	_, plansRes := doJSON[map[string]any](t, baseURL, http.MethodGet, "/api/v1/billing/plans", aliceJWT, nil)
	if plansRes.Code != 0 {
		t.Fatalf("查询套餐列表失败: %+v", plansRes)
	}
	rawPlans, _ := plansRes.Data["plans"].([]any)
	var freePlanID, paidPlanID int64
	for _, rp := range rawPlans {
		m, _ := rp.(map[string]any)
		if m["code"] == "free" {
			freePlanID = int64(m["id"].(float64))
		} else if price, ok := m["price_month_micro"].(float64); ok && price > 0 && paidPlanID == 0 {
			paidPlanID = int64(m["id"].(float64))
		}
	}
	if freePlanID <= 0 {
		t.Fatalf("未找到默认免费版套餐: %+v", plansRes.Data)
	}

	// 验证未选套餐（Web JWT）、PAT 开启超额按量或 PAT 选付费套餐均被拒绝
	_, noPlanRes := doJSON[appv1.CreateRes](t, baseURL, http.MethodPost, "/api/v1/workspaces/alice/apps", aliceJWT, map[string]any{
		"slug": "no-plan-app", "pool_slug": "private-docker", "mode": "code", "runtime": "node",
	})
	if noPlanRes.Code == 0 {
		t.Fatalf("未选择套餐时不应允许创建应用")
	}
	_, patOverageRes := doJSON[appv1.CreateRes](t, baseURL, http.MethodPost, "/api/v1/workspaces/alice/apps", aiPAT, map[string]any{
		"slug": "pat-overage-app", "pool_slug": "private-docker", "plan_id": freePlanID, "overage_payg": true, "mode": "code", "runtime": "node",
	})
	if patOverageRes.Code == 0 {
		t.Fatalf("PAT 不应允许开启超额按量创建应用")
	}
	if paidPlanID > 0 {
		_, patPaidRes := doJSON[appv1.CreateRes](t, baseURL, http.MethodPost, "/api/v1/workspaces/alice/apps", aiPAT, map[string]any{
			"slug": "pat-paid-app", "pool_slug": "private-docker", "plan_id": paidPlanID, "mode": "code", "runtime": "node",
		})
		if patPaidRes.Code == 0 {
			t.Fatalf("PAT 不应允许创建付费套餐应用")
		}
	}

	// 通过网站登录态 JWT 选择免费版套餐创建开启独立 PG Schema 且 token 保护的应用
	_, createAppRes := doJSON[appv1.CreateRes](t, baseURL, http.MethodPost, "/api/v1/workspaces/alice/apps", aliceJWT, map[string]any{
		"slug": "score-board", "pool_slug": "private-docker", "plan_id": freePlanID, "overage_payg": true,
		"mode": "code", "runtime": "node", "auth_mode": "token", "enable_postgres": true,
	})
	if createAppRes.Code != 0 {
		t.Fatalf("网站端选套餐创建应用失败: %+v", createAppRes)
	}
	appAccessToken := createAppRes.Data.AccessToken
	appID := createAppRes.Data.App.Id
	pgSchemaName := createAppRes.Data.App.PgSchemaName
	if pgSchemaName == "" || appAccessToken == "" || createAppRes.Data.App.ActivePlan == nil || createAppRes.Data.App.ActivePlan.PlanCode != "free" {
		t.Fatalf("未返回独立 PG Schema、访问令牌或生效免费套餐: %+v", createAppRes.Data)
	}

	// 验证按应用唯一 ID 查询详情（/api/v1/apps/{id}）及跨租户隔离
	_, byIdOK := doJSON[appv1.DetailByIdRes](t, baseURL, http.MethodGet, fmt.Sprintf("/api/v1/apps/%d", appID), aliceJWT, nil)
	if byIdOK.Code != 0 || byIdOK.Data.App.Id != appID || byIdOK.Data.App.WorkspaceSlug != "alice" || byIdOK.Data.App.Slug != "score-board" {
		t.Fatalf("按应用唯一 ID 查询详情失败: %+v", byIdOK)
	}
	_, byIdDenied := doJSON[appv1.DetailByIdRes](t, baseURL, http.MethodGet, fmt.Sprintf("/api/v1/apps/%d", appID), bobJWT, nil)
	if byIdDenied.Code == 0 {
		t.Fatalf("跨租户普通用户不应按 ID 查看到他人空间应用详情")
	}

	// 验证单应用协作者（app_members）可通过 PAT 绑定协作空间与 MCP 省略 workspace 控制协作应用，且无法越权建应用
	_, addCollabRes := doJSON[appv1.UpsertMemberRes](t, baseURL, http.MethodPost, "/api/v1/workspaces/alice/apps/score-board/members", aliceJWT, map[string]any{
		"user_id": regBob.Data.User.Id,
		"role":    consts.WorkspaceRoleDev,
	})
	if addCollabRes.Code != 0 {
		t.Fatalf("添加单应用协作者 bob 失败: %+v", addCollabRes)
	}
	_, bobScopedPAT := doJSON[tokenv1.CreateRes](t, baseURL, http.MethodPost, "/api/v1/tokens", bobJWT, map[string]any{
		"name": "bob-collab-scoped", "workspace_slug": "alice", "scopes": []string{consts.ScopeAll},
	})
	if bobScopedPAT.Code != 0 || bobScopedPAT.Data.PlainToken == "" {
		t.Fatalf("单应用协作者应允许签发限定至协作空间的 PAT: %+v", bobScopedPAT)
	}
	_, bobGlobalPAT := doJSON[tokenv1.CreateRes](t, baseURL, http.MethodPost, "/api/v1/tokens", bobJWT, map[string]any{
		"name": "bob-collab-global", "scopes": []string{consts.ScopeAll},
	})
	if bobGlobalPAT.Code != 0 || bobGlobalPAT.Data.PlainToken == "" {
		t.Fatalf("签发 bob 全局 PAT 失败: %+v", bobGlobalPAT)
	}
	// 全局 PAT 省略 workspace 参数应能自动定位协作应用 score-board 并写入环境变量
	collabEnvCall := callMCP(t, baseURL, bobGlobalPAT.Data.PlainToken, "tools/call", map[string]any{
		"name":      "set_env",
		"arguments": map[string]any{"app": "score-board", "vars": map[string]any{"COLLAB_CHECK": "ok"}},
	})
	if resObj, ok := collabEnvCall["result"].(map[string]any); !ok || resObj["isError"] == true {
		t.Fatalf("单应用协作者通过 MCP 省略 workspace 控制协作应用失败: %+v", collabEnvCall)
	}
	// 单应用协作者在协作空间中无权新建应用
	collabCreateDenied := callMCP(t, baseURL, bobScopedPAT.Data.PlainToken, "tools/call", map[string]any{
		"name":      "create_app",
		"arguments": map[string]any{"workspace": "alice", "slug": "collab-forbidden", "mode": "code", "runtime": "node"},
	})
	if resObj, ok := collabCreateDenied["result"].(map[string]any); !ok || resObj["isError"] != true {
		t.Fatalf("单应用协作者不应被允许在协作空间新建应用: %+v", collabCreateDenied)
	}
	// 清理测试协作者与临时环境变量，保持后续隔离断言状态一致
	_, _ = doJSON[appv1.RemoveMemberRes](t, baseURL, http.MethodDelete, fmt.Sprintf("/api/v1/workspaces/alice/apps/score-board/members/%d", regBob.Data.User.Id), aliceJWT, nil)
	_ = callMCP(t, baseURL, aiPAT, "tools/call", map[string]any{
		"name":      "set_env",
		"arguments": map[string]any{"app": "score-board", "vars": map[string]any{"COLLAB_CHECK": nil}},
	})

	// 验证未分配任何用户组的普通用户 bob 禁止创建应用
	_, bobNoGroupApp := doJSON[appv1.CreateRes](t, baseURL, http.MethodPost, "/api/v1/workspaces/bob/apps", bobJWT, map[string]any{
		"slug": "bob-nogroup", "pool_slug": "public-k3s", "plan_id": freePlanID, "mode": "code", "runtime": "node",
	})
	if bobNoGroupApp.Code == 0 {
		t.Fatalf("未加入任何用户组的普通用户不应允许创建应用: %+v", bobNoGroupApp)
	}

	// 超管创建默认用户组（并将 bob 加入），同时在基础策略中配置「新注册用户默认用户组」
	_, grpRes := doJSON[adminv1.CreateGroupRes](t, baseURL, http.MethodPost, "/api/v1/admin/groups", aliceJWT, map[string]any{
		"slug":            "default-users",
		"name":            "默认普通用户组",
		"quota":           map[string]any{"max_apps": 5, "max_replicas": 2, "max_cpu_cores": 1.0, "max_memory_mb": 512, "allow_postgres": true, "allow_custom_image": false},
		"member_user_ids": []int64{regBob.Data.User.Id},
	})
	if grpRes.Code != 0 || grpRes.Data.Group.Id <= 0 {
		t.Fatalf("超管创建默认用户组失败: %+v", grpRes)
	}
	defaultGroupID := grpRes.Data.Group.Id
	_, saveGenRes := doJSON[adminv1.SaveGeneralRes](t, baseURL, http.MethodPut, "/api/v1/admin/settings/general", aliceJWT, map[string]any{
		"allow_register":        true,
		"site_title":            "fndeck",
		"default_domain":        "fn.local.test",
		"enable_https":          false,
		"default_user_group_id": defaultGroupID,
	})
	if saveGenRes.Code != 0 || saveGenRes.Data.Settings.General.DefaultUserGroupID != defaultGroupID {
		t.Fatalf("保存默认注册用户组配置失败: %+v", saveGenRes)
	}
	t.Cleanup(func() {
		_, _ = g.DB().Exec(ctx, "DELETE FROM system_settings WHERE setting_key = 'general'")
		_, _ = sysconfig.New().SaveGeneral(ctx, 0, sysconfig.GeneralConfig{
			AllowRegister:      true,
			SiteTitle:          "fndeck",
			DefaultDomain:      "fn.local.test",
			EnableHTTPS:        false,
			DefaultUserGroupID: 0,
		})
	})

	// 验证配置默认注册用户组后，新注册用户 charlie 自动加入该组并可直接创建应用
	_, regCharlie := doJSON[authv1.RegisterRes](t, baseURL, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"username": "charlie", "email": "charlie@fndeck.test", "password": "CharliePass#2026",
	})
	if regCharlie.Code != 0 || regCharlie.Data.AccessToken == "" {
		t.Fatalf("注册 charlie 失败: %+v", regCharlie)
	}
	_, charlieApp := doJSON[appv1.CreateRes](t, baseURL, http.MethodPost, "/api/v1/workspaces/charlie/apps", regCharlie.Data.AccessToken, map[string]any{
		"slug": "charlie-demo", "pool_slug": "public-k3s", "plan_id": freePlanID, "mode": "code", "runtime": "node",
	})
	if charlieApp.Code != 0 {
		t.Fatalf("自动加入默认用户组的新用户 charlie 创建应用失败: %+v", charlieApp)
	}

	// 验证修改用户名时自动同步个人默认空间标识与应用访问地址
	_, bobAppRes := doJSON[appv1.CreateRes](t, baseURL, http.MethodPost, "/api/v1/workspaces/bob/apps", bobJWT, map[string]any{
		"slug": "bob-demo", "pool_slug": "public-k3s", "plan_id": freePlanID, "mode": "code", "runtime": "node",
	})
	if bobAppRes.Code != 0 {
		t.Fatalf("普通用户 bob 创建测试应用失败: %+v", bobAppRes)
	}
	bobAppID := bobAppRes.Data.App.Id
	_, renameBob := doJSON[authv1.UpdateProfileRes](t, baseURL, http.MethodPatch, "/api/v1/auth/me", bobJWT, map[string]any{
		"username": "bobnew",
	})
	if renameBob.Code != 0 || renameBob.Data.DefaultWorkspace != "bobnew" || renameBob.Data.PreviousWorkspace != "bob" || renameBob.Data.AccessToken == "" {
		t.Fatalf("修改用户名同步默认空间失败: %+v", renameBob)
	}
	bobJWT = renameBob.Data.AccessToken
	_, bobAppAfter := doJSON[appv1.DetailByIdRes](t, baseURL, http.MethodGet, fmt.Sprintf("/api/v1/apps/%d", bobAppID), bobJWT, nil)
	if bobAppAfter.Code != 0 || bobAppAfter.Data.App.WorkspaceSlug != "bobnew" || !strings.Contains(bobAppAfter.Data.App.Url, "bob-demo-bobnew.fn.local.test") {
		t.Fatalf("修改用户名后应用访问地址未自动同步更新: %+v", bobAppAfter)
	}

	// 设置加密环境变量（OPENAI_API_KEY）
	secretKey := "sk-super-secret-value-9988"
	_ = callMCP(t, baseURL, aiPAT, "tools/call", map[string]any{
		"name": "set_env",
		"arguments": map[string]any{
			"app":  "score-board",
			"vars": map[string]any{"OPENAI_API_KEY": secretKey},
		},
	})

	// 首次 deploy_code（含依赖）→ 应未命中缓存；修改业务代码不改依赖再次 deploy_code → 应命中缓存！
	d1 := callMCP(t, baseURL, aiPAT, "tools/call", map[string]any{
		"name": "deploy_code",
		"arguments": map[string]any{
			"app":          "score-board",
			"files":        map[string]string{"index.js": "export default (req,res)=>res.end('v1')"},
			"dependencies": `{"dependencies":{"nanoid":"^5.0.0"}}`,
			"note":         "v1",
		},
	})["result"].(map[string]any)["structuredContent"].(map[string]any)
	if d1["deps_cache_hit"].(bool) {
		t.Fatalf("首次带依赖发版不应命中缓存")
	}

	d2 := callMCP(t, baseURL, aiPAT, "tools/call", map[string]any{
		"name": "deploy_code",
		"arguments": map[string]any{
			"app":          "score-board",
			"files":        map[string]string{"index.js": "export default (req,res)=>res.end('v2')"},
			"dependencies": `{"dependencies":{"nanoid":"^5.0.0"}}`,
			"note":         "v2",
		},
	})["result"].(map[string]any)["structuredContent"].(map[string]any)
	if !d2["deps_cache_hit"].(bool) {
		t.Fatalf("相同依赖清单二次发版应命中 deps_cache_hit=true")
	}

	// 验证 get_logs 自动脱敏 OPENAI_API_KEY（绝不能返回明文）
	logsCall := callMCP(t, baseURL, aiPAT, "tools/call", map[string]any{
		"name": "get_logs", "arguments": map[string]any{"app": "score-board", "type": "runtime"},
	})["result"].(map[string]any)["structuredContent"].(map[string]any)
	logsJSON, _ := json.Marshal(logsCall)
	if strings.Contains(string(logsJSON), secretKey) || !strings.Contains(string(logsJSON), "***REDACTED***") {
		t.Fatalf("日志密钥脱敏未生效: %s", string(logsJSON))
	}

	// 验证代码包签名下载地址真实可用
	dockerFake.mu.Lock()
	dispatchedSpec := dockerFake.lastSpecs[appID]
	dockerFake.mu.Unlock()
	artResp, err := http.Get(dispatchedSpec.ArtifactURL)
	if err != nil || artResp.StatusCode != http.StatusOK {
		t.Fatalf("Agent 签名下载代码包失败: err=%v, resp=%v", err, artResp)
	}
	_ = artResp.Body.Close()

	// 5. 验证独立 PostgreSQL 直连套餐门禁 + 权限隔离 + 原生增量计量 + 欠费封号解锁闭环
	// 5.1 免费版套餐默认关闭 PG 直连，不应向容器注入 DATABASE_URL 及拆散后的 FNDECK_PG_* 变量
	if freeDSN := dispatchedSpec.EnvVars["DATABASE_URL"]; freeDSN != "" {
		t.Fatalf("免费版套餐默认不应注入 DATABASE_URL，实际=%q", freeDSN)
	}
	if freePGHost := dispatchedSpec.EnvVars["FNDECK_PG_HOST"]; freePGHost != "" {
		t.Fatalf("免费版套餐默认不应注入 FNDECK_PG_HOST，实际=%q", freePGHost)
	}
	if paidPlanID <= 0 {
		t.Fatalf("未找到可用付费套餐验证 PG 直连能力")
	}
	// 5.2 切换至开启 allow_pg_direct 的付费套餐后重新发版，应注入隔离 DATABASE_URL
	_, assignPaidRes := doJSON[map[string]any](t, baseURL, http.MethodPost, fmt.Sprintf("/api/v1/admin/billing/apps/%d/subscription", appID), aliceJWT, map[string]any{
		"plan_id": paidPlanID, "duration_days": 30, "overage_payg": true, "remark": "集成测试开启 PG 直连",
	})
	if assignPaidRes.Code != 0 {
		t.Fatalf("超管为测试应用分配付费套餐失败: %+v", assignPaidRes)
	}
	d3 := callMCP(t, baseURL, aiPAT, "tools/call", map[string]any{
		"name": "deploy_code",
		"arguments": map[string]any{
			"app":          "score-board",
			"files":        map[string]string{"index.js": "export default (req,res)=>res.end('v3')"},
			"dependencies": `{"dependencies":{"nanoid":"^5.0.0"}}`,
			"note":         "v3-paid-pg-direct",
		},
	})["result"].(map[string]any)["structuredContent"].(map[string]any)
	if d3["release"] == nil {
		t.Fatalf("升级付费套餐后重发失败: %+v", d3)
	}
	dockerFake.mu.Lock()
	dispatchedSpec = dockerFake.lastSpecs[appID]
	dockerFake.mu.Unlock()
	tenantDSN := dispatchedSpec.EnvVars["DATABASE_URL"]
	if tenantDSN == "" {
		t.Fatalf("付费套餐开启 enable_postgres 后未注入 DATABASE_URL")
	}
	for _, k := range []string{"FNDECK_PG_HOST", "FNDECK_PG_PORT", "FNDECK_PG_USER", "FNDECK_PG_PASSWORD", "FNDECK_PG_DATABASE", "FNDECK_PG_SCHEMA", "FNDECK_PG_SSLMODE"} {
		if dispatchedSpec.EnvVars[k] == "" {
			t.Fatalf("付费套餐开启 enable_postgres 后未注入拆散 PG 变量 %s", k)
		}
	}
	tenantDB, err := sql.Open("postgres", tenantDSN)
	if err != nil {
		t.Fatalf("打开租户独立 PG 连接失败: %v", err)
	}
	defer tenantDB.Close()
	if _, err = tenantDB.Exec(`CREATE TABLE highscores (id SERIAL PRIMARY KEY, player TEXT)`); err != nil {
		t.Fatalf("租户在专属 Schema 建表失败: %v", err)
	}
	if _, err = tenantDB.Exec(`SELECT id FROM public.users LIMIT 1`); err == nil {
		t.Fatalf("安全红线失效：租户低权限账号竟然能读取 public.users！")
	}
	// 5.3 验证 PG 原生增量计量：先建基线，再经 DATABASE_URL 直连写入并强制统计落盘，二次采样应计入今日 WU
	billSvc := billing.New()
	billSvc.SampleAllAppPGDirectUsage(ctx)
	beforeUsage := billing.DefaultMeter().GetTodayUsage(ctx, regAlice.Data.User.Id, appID)
	for i := 0; i < 15; i++ {
		if _, err = tenantDB.Exec(`INSERT INTO highscores (player) VALUES ($1)`, fmt.Sprintf("p-%d", i)); err != nil {
			t.Fatalf("租户直连写入 highscores 失败: %v", err)
		}
	}
	_, _ = tenantDB.Exec(`SELECT pg_stat_force_next_flush()`)
	// 等待 PG 统计收集器刷新（通常毫秒级，最多轮询 1.5s）
	var afterUsage billing.TodayUsageSnapshot
	for retry := 0; retry < 15; retry++ {
		billSvc.SampleAllAppPGDirectUsage(ctx)
		afterUsage = billing.DefaultMeter().GetTodayUsage(ctx, regAlice.Data.User.Id, appID)
		if afterUsage.DBWU > beforeUsage.DBWU {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if afterUsage.DBWU <= beforeUsage.DBWU {
		t.Fatalf("PG 直连写入未计入原生增量 WU: before=%d after=%d", beforeUsage.DBWU, afterUsage.DBWU)
	}
	// 5.4 验证账户冻结/强制欠费自动封禁 PG 角色登录（NOLOGIN），解冻后自动解锁恢复直连
	prevCfg := billing.CurrentConfig()
	enforceCfg := prevCfg
	enforceCfg.Enabled = true
	enforceCfg.EnforceMode = billing.EnforceModeEnforce
	billing.ApplyConfig(enforceCfg)
	t.Cleanup(func() { billing.ApplyConfig(prevCfg) })

	if _, err = billSvc.AdminAdjustAccount(ctx, regAlice.Data.User.Id, billing.AdjustInput{
		EntryType:      billing.LedgerTypeAdminAdjust,
		AmountMicro:    0,
		Status:         billing.AccountStatusFrozen,
		OperatorUserID: regAlice.Data.User.Id,
		Remark:         "集成测试冻结验证 PG 封号",
	}); err != nil {
		t.Fatalf("冻结测试账户失败: %v", err)
	}
	blockedDB, _ := sql.Open("postgres", tenantDSN)
	if pingErr := blockedDB.Ping(); pingErr == nil {
		_ = blockedDB.Close()
		t.Fatalf("账户冻结后 PG 专属角色应已切换 NOLOGIN 并拒绝直连登录")
	}
	_ = blockedDB.Close()

	// 解冻并补充余额后应自动恢复 LOGIN 允许直连
	if _, err = billSvc.AdminAdjustAccount(ctx, regAlice.Data.User.Id, billing.AdjustInput{
		EntryType:      billing.LedgerTypeAdminAdjust,
		AmountMicro:    10 * billing.MicroPerYuan,
		Status:         billing.AccountStatusActive,
		OperatorUserID: regAlice.Data.User.Id,
		Remark:         "集成测试恢复账户验证 PG 解锁",
	}); err != nil {
		t.Fatalf("恢复测试账户失败: %v", err)
	}
	unblockedDB, err := sql.Open("postgres", tenantDSN)
	if err != nil {
		t.Fatalf("打开恢复后的租户 PG 连接失败: %v", err)
	}
	if pingErr := unblockedDB.Ping(); pingErr != nil {
		_ = unblockedDB.Close()
		t.Fatalf("账户恢复后 PG 专属角色应已自动解锁 LOGIN，实际错误: %v", pingErr)
	}
	_ = unblockedDB.Close()
	billing.ApplyConfig(prevCfg)

	// 6. 验证内置轻量 Data API（KV + Collection）与跨应用隔离
	appADataToken := dispatchedSpec.EnvVars["FNDECK_DATA_TOKEN"]
	_, kvPut := doJSON[datav1.KVPutRes](t, baseURL, http.MethodPut, "/data/v1/kv/top-score", appADataToken, map[string]any{
		"value": map[string]any{"player": "alice", "score": 999}, "ttl_seconds": 300,
	})
	if kvPut.Code != 0 || kvPut.Data.Item.Version != 1 {
		t.Fatalf("Data API 写 KV 失败或版本号异常: %+v", kvPut)
	}
	// 校验原子并发接口：NX 冲突返回 409、PATCH 局部字段合并递增 version、INCR 原子递增
	nxStatus, nxRes := doJSON[datav1.KVPutRes](t, baseURL, http.MethodPut, "/data/v1/kv/top-score", appADataToken, map[string]any{
		"value": map[string]any{"player": "bob"}, "nx": true,
	})
	if nxStatus != http.StatusConflict || nxRes.Code != http.StatusConflict {
		t.Fatalf("重复 NX 写入应返回 HTTP 409，实际 status=%d res=%+v", nxStatus, nxRes)
	}
	_, kvPatch := doJSON[datav1.KVPatchRes](t, baseURL, http.MethodPatch, "/data/v1/kv/top-score", appADataToken, map[string]any{
		"fields": map[string]any{"score": 1024, "rank": 1}, "expected_version": 1,
	})
	if kvPatch.Code != 0 || kvPatch.Data.Item.Version != 2 {
		t.Fatalf("Data API PATCH 局部更新 KV 失败: %+v", kvPatch)
	}
	_, kvIncr := doJSON[datav1.KVIncrRes](t, baseURL, http.MethodPost, "/data/v1/kv/online-cnt/incr", appADataToken, map[string]any{
		"delta": 3, "ttl_seconds": 300,
	})
	if kvIncr.Code != 0 || kvIncr.Data.Value != 3 || kvIncr.Data.Item.Version != 1 {
		t.Fatalf("Data API INCR 原子递增失败: %+v", kvIncr)
	}
	_, colCreate := doJSON[datav1.CollectionCreateRes](t, baseURL, http.MethodPost, "/data/v1/collections/scores/items", appADataToken, map[string]any{
		"doc": map[string]any{"player": "alice", "mode": "hard", "score": 999},
	})
	if colCreate.Code != 0 {
		t.Fatalf("Data API 写集合文档失败: %+v", colCreate)
	}
	_, colList := doJSON[datav1.CollectionListRes](t, baseURL, http.MethodGet, `/data/v1/collections/scores/items?filter=%7B%22mode%22%3A%22hard%22%7D`, appADataToken, nil)
	if colList.Code != 0 || colList.Data.Total != 1 {
		t.Fatalf("Data API JSONB 筛选查询失败: %+v", colList)
	}

	// 通过 MCP query_kv 也能读到刚写入的数据
	kvMCP := callMCP(t, baseURL, aiPAT, "tools/call", map[string]any{
		"name": "query_kv", "arguments": map[string]any{"app": "score-board", "action": "get", "key": "top-score"},
	})["result"].(map[string]any)
	if kvMCP["isError"].(bool) {
		t.Fatalf("MCP query_kv 读取失败: %+v", kvMCP)
	}

	// 7. 验证泛域名网关访问控制 + 经由 yamux 加密隧道真实转发 HTTP 流量
	gwReqNoTok, _ := http.NewRequest(http.MethodGet, baseURL+"/api/ping", nil)
	gwReqNoTok.Host = "score-board.alice.fn.local.test"
	gwRespNoTok, err := http.DefaultClient.Do(gwReqNoTok)
	if err != nil || gwRespNoTok.StatusCode != http.StatusUnauthorized {
		t.Fatalf("开启 token 保护的应用未带令牌应返回 401，实际 err=%v resp=%v", err, gwRespNoTok)
	}
	_ = gwRespNoTok.Body.Close()

	gwReqOK, _ := http.NewRequest(http.MethodGet, baseURL+"/api/ping", nil)
	gwReqOK.Host = "score-board.alice.fn.local.test"
	gwReqOK.Header.Set("X-Fndeck-Token", appAccessToken)
	gwRespOK, err := http.DefaultClient.Do(gwReqOK)
	if err != nil || gwRespOK.StatusCode != http.StatusOK {
		t.Fatalf("经由加密隧道访问泛域名应用失败: err=%v resp=%v", err, gwRespOK)
	}
	gwBody, _ := io.ReadAll(gwRespOK.Body)
	_ = gwRespOK.Body.Close()
	if !strings.Contains(string(gwBody), `"proxied":true`) || !strings.Contains(string(gwBody), `"/api/ping"`) {
		t.Fatalf("隧道穿透返回响应体不符合预期: %s", string(gwBody))
	}

	// 8. 跨节点池安全迁移：禁止通过旧 PATCH 直接改 pool_slug，统一走专用 POST /migrate 异步迁移并轮询直至完成
	_, patchPoolRes := doJSON[appv1.UpdateRes](t, baseURL, http.MethodPatch, "/api/v1/workspaces/alice/apps/score-board", aliceJWT, map[string]any{
		"pool_slug": "public-k3s",
	})
	if patchPoolRes.Code == 0 {
		t.Fatalf("PATCH /apps 不应允许直接切换 pool_slug，应引导使用专用迁移接口: %+v", patchPoolRes)
	}
	_, startMigRes := doJSON[appv1.MigrateRes](t, baseURL, http.MethodPost, "/api/v1/workspaces/alice/apps/score-board/migrate", aliceJWT, map[string]any{
		"target_pool_slug": "public-k3s",
	})
	if startMigRes.Code != 0 || startMigRes.Data.Migration.Id <= 0 {
		t.Fatalf("发起跨节点池迁移失败: %+v", startMigRes)
	}
	migDeadline := time.Now().Add(15 * time.Second)
	for {
		_, listMigRes := doJSON[appv1.ListMigrationsRes](t, baseURL, http.MethodGet, "/api/v1/workspaces/alice/apps/score-board/migrations", aliceJWT, nil)
		if listMigRes.Code == 0 && listMigRes.Data.Active == nil && len(listMigRes.Data.Items) > 0 {
			if listMigRes.Data.Items[0].Status != consts.MigrationStatusSucceeded {
				t.Fatalf("跨节点池迁移未成功: %+v", listMigRes.Data.Items[0])
			}
			break
		}
		if time.Now().After(migDeadline) {
			t.Fatalf("等待跨节点池迁移完成超时")
		}
		time.Sleep(150 * time.Millisecond)
	}
	_, detAfterMig := doJSON[appv1.DetailRes](t, baseURL, http.MethodGet, "/api/v1/workspaces/alice/apps/score-board", aliceJWT, nil)
	if detAfterMig.Code != 0 || detAfterMig.Data.App.PoolSlug != "public-k3s" {
		t.Fatalf("迁移完成后应用目标池校验失败: %+v", detAfterMig)
	}
	k3sFake.mu.Lock()
	_, onK3s := k3sFake.lastSpecs[appID]
	k3sFake.mu.Unlock()
	dockerFake.mu.Lock()
	removedFromDocker := dockerFake.deletedApps[appID]
	dockerFake.mu.Unlock()
	if !onK3s || !removedFromDocker {
		t.Fatalf("迁移联动异常: onK3s=%v removedFromDocker=%v", onK3s, removedFromDocker)
	}

	// 9. 通过 REST API 回滚与销毁应用（默认自动彻底清理全部关联数据与独立 PG Schema/角色）
	_, rbRes := doJSON[appv1.RollbackRes](t, baseURL, http.MethodPost, "/api/v1/workspaces/alice/apps/score-board/rollback", aliceJWT, map[string]any{})
	if rbRes.Code != 0 {
		t.Fatalf("回滚应用失败: %+v", rbRes)
	}

	// 关闭租户连接后直接调用 DELETE（不传 keep_data），验证全部关联表与独立 Schema/角色均无残留
	_ = tenantDB.Close()
	_, delRes := doJSON[appv1.DeleteRes](t, baseURL, http.MethodDelete, "/api/v1/workspaces/alice/apps/score-board", aliceJWT, nil)
	if delRes.Code != 0 {
		t.Fatalf("删除应用失败: %+v", delRes)
	}
	for _, tbl := range []string{"app_envs", "app_releases", "app_migrations", "app_kv", "app_collection_items", "app_files", "app_static_sites", "app_domains", "app_crons", "billing_daily_limits"} {
		left, qErr := g.DB().Ctx(ctx).Model(tbl).Where("app_id", appID).Count()
		if qErr != nil {
			t.Fatalf("校验清理后表 %s 失败: %v", tbl, qErr)
		}
		if left != 0 {
			t.Fatalf("销毁应用后表 %s 仍残留 %d 条记录", tbl, left)
		}
	}
	schemaVal, qErr := g.DB().GetValue(ctx, "SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name = ?", pgSchemaName)
	if qErr != nil || schemaVal.Int() != 0 {
		t.Fatalf("销毁应用后独立 PG Schema %s 未被清理: count=%v err=%v", pgSchemaName, schemaVal, qErr)
	}
}
