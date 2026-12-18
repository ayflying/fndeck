package cmd_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/gogf/gf/contrib/drivers/pgsql/v2"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/joho/godotenv"

	authv1 "github.com/ayflying/fndeck/server/api/auth/v1"
	tokenv1 "github.com/ayflying/fndeck/server/api/token/v1"
	wsv1 "github.com/ayflying/fndeck/server/api/workspace/v1"
	"github.com/ayflying/fndeck/server/internal/cmd"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/bootstrap"
)

type apiResp[T any] struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    T      `json:"data"`
}

func doJSON[T any](t *testing.T, baseURL, method, path, bearer string, payload any) (int, apiResp[T]) {
	t.Helper()
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("序列化请求体失败: %v", err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, baseURL+path, body)
	if err != nil {
		t.Fatalf("创建 HTTP 请求失败: %v", err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求 %s %s 失败: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)

	var out apiResp[T]
	if err = json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("解析 %s %s 响应 JSON 失败 (status=%d, raw=%s): %v", method, path, resp.StatusCode, string(raw), err)
	}
	return resp.StatusCode, out
}

func cleanupAuthTables(t *testing.T, ctx context.Context) {
	t.Helper()
	_, err := g.DB().Exec(ctx, "TRUNCATE TABLE api_tokens, workspace_members, workspaces, users RESTART IDENTITY CASCADE")
	if err != nil {
		t.Fatalf("清理测试数据库表失败: %v", err)
	}
}

func TestAuthWorkspaceRBACAndPATIntegration(t *testing.T) {
	// 优先加载 server/.env，无数据库连接时跳过集成测试
	envPath := filepath.Join("..", "..", ".env")
	_ = godotenv.Load(envPath)
	if os.Getenv("GF_DATABASE_DEFAULT_LINK") == "" {
		t.Skip("未配置 GF_DATABASE_DEFAULT_LINK，跳过 PostgreSQL 端到端集成测试")
	}
	bootstrap.InitDatabaseFromEnv()

	ctx := context.Background()
	cleanupAuthTables(t, ctx)
	t.Cleanup(func() {
		cleanupAuthTables(t, ctx)
	})

	// 启动临时本地 HTTP 测试服务（使用与主程序完全相同的 RegisterRoutes）
	s := g.Server("fndeck-test-auth")
	s.SetAccessLogEnabled(false)
	s.SetDumpRouterMap(false)
	s.SetAddr("127.0.0.1:0")
	cmd.RegisterRoutes(s)
	if err := s.Start(); err != nil {
		t.Fatalf("启动测试 HTTP 服务失败: %v", err)
	}
	defer func() {
		_ = s.Shutdown()
	}()

	var baseURL string
	for i := 0; i < 20; i++ {
		if port := s.GetListenedPort(); port > 0 {
			baseURL = fmt.Sprintf("http://127.0.0.1:%d", port)
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if baseURL == "" {
		t.Fatalf("未能获取测试服务监听端口")
	}

	// 1. 健康检查与未授权拦截
	resp, err := http.Get(baseURL + "/health")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("健康检查失败: err=%v, resp=%v", err, resp)
	}
	_ = resp.Body.Close()

	status, _ := doJSON[authv1.MeRes](t, baseURL, http.MethodGet, "/api/v1/auth/me", "", nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("未携带令牌调用 /auth/me 应返回 401，实际=%d", status)
	}

	// 2. 首个用户 alice 注册：应自动成为 super_admin 并创建默认空间
	_, regAlice := doJSON[authv1.RegisterRes](t, baseURL, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"username":     "alice",
		"email":        "alice@fndeck.test",
		"password":     "AlicePass#2026",
		"display_name": "Alice",
	})
	if regAlice.Code != 0 {
		t.Fatalf("alice 注册失败: %+v", regAlice)
	}
	if regAlice.Data.User.SystemRole != consts.SystemRoleSuperAdmin {
		t.Fatalf("首个用户应为 super_admin，实际=%s", regAlice.Data.User.SystemRole)
	}
	if regAlice.Data.DefaultWorkspace != "alice" || regAlice.Data.AccessToken == "" {
		t.Fatalf("alice 注册返回空间或令牌异常: %+v", regAlice.Data)
	}

	// 重复注册应被拒绝
	_, dupReg := doJSON[authv1.RegisterRes](t, baseURL, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"username": "alice",
		"email":    "alice2@fndeck.test",
		"password": "AlicePass#2026",
	})
	if dupReg.Code == 0 {
		t.Fatalf("重复用户名注册应被拒绝")
	}

	// 3. 第二个用户 bob 注册：应为普通 user，支持邮箱登录
	_, regBob := doJSON[authv1.RegisterRes](t, baseURL, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"username": "bob",
		"email":    "bob@fndeck.test",
		"password": "BobPass#2026",
	})
	if regBob.Code != 0 || regBob.Data.User.SystemRole != consts.SystemRoleUser {
		t.Fatalf("bob 注册结果异常: %+v", regBob)
	}
	_, loginBob := doJSON[authv1.LoginRes](t, baseURL, http.MethodPost, "/api/v1/auth/login", "", map[string]any{
		"account":  "bob@fndeck.test",
		"password": "BobPass#2026",
	})
	if loginBob.Code != 0 || loginBob.Data.AccessToken == "" {
		t.Fatalf("bob 邮箱登录失败: %+v", loginBob)
	}
	bobJWT := loginBob.Data.AccessToken
	aliceJWT := regAlice.Data.AccessToken

	// 4. 工作空间 RBAC 隔离测试：bob 初始无权读取 alice 空间成员
	_, bobReadAlice := doJSON[wsv1.ListMembersRes](t, baseURL, http.MethodGet, "/api/v1/workspaces/alice/members", bobJWT, nil)
	if bobReadAlice.Code == 0 {
		t.Fatalf("bob 未加入空间时不应能读取 alice 空间成员")
	}

	// alice 邀请 bob 成为 viewer
	_, addBob := doJSON[wsv1.UpsertMemberRes](t, baseURL, http.MethodPost, "/api/v1/workspaces/alice/members", aliceJWT, map[string]any{
		"account": "bob",
		"role":    consts.WorkspaceRoleViewer,
	})
	if addBob.Code != 0 || addBob.Data.Member.Role != consts.WorkspaceRoleViewer {
		t.Fatalf("alice 邀请 bob 失败: %+v", addBob)
	}

	// bob 成为 viewer 后可读取成员，但无权添加成员
	_, bobReadAfter := doJSON[wsv1.ListMembersRes](t, baseURL, http.MethodGet, "/api/v1/workspaces/alice/members", bobJWT, nil)
	if bobReadAfter.Code != 0 || len(bobReadAfter.Data.Items) != 2 {
		t.Fatalf("bob 作为 viewer 读取成员失败: %+v", bobReadAfter)
	}
	_, bobInviteAttempt := doJSON[wsv1.UpsertMemberRes](t, baseURL, http.MethodPost, "/api/v1/workspaces/alice/members", bobJWT, map[string]any{
		"account": "alice",
		"role":    consts.WorkspaceRoleViewer,
	})
	if bobInviteAttempt.Code == 0 {
		t.Fatalf("viewer 角色不应拥有邀请/修改成员权限")
	}

	// 5. bob 创建独立空间 bob-lab
	_, createLab := doJSON[wsv1.CreateRes](t, baseURL, http.MethodPost, "/api/v1/workspaces", bobJWT, map[string]any{
		"slug": "bob-lab",
		"name": "Bob 实验室",
	})
	if createLab.Code != 0 || createLab.Data.Workspace.Slug != "bob-lab" {
		t.Fatalf("bob 创建工作空间失败: %+v", createLab)
	}

	// 6. PAT 作用域与单空间强隔离测试：alice（即使为超管）签发限定在 alice 空间且仅有 apps:read 的 PAT
	_, createPAT := doJSON[tokenv1.CreateRes](t, baseURL, http.MethodPost, "/api/v1/tokens", aliceJWT, map[string]any{
		"name":           "readonly-mcp",
		"workspace_slug": "alice",
		"scopes":         []string{consts.ScopeAppsRead},
		"expires_days":   30,
	})
	if createPAT.Code != 0 || createPAT.Data.PlainToken == "" {
		t.Fatalf("签发 PAT 失败: %+v", createPAT)
	}
	alicePAT := createPAT.Data.PlainToken
	patId := createPAT.Data.Token.Id

	// 用 PAT 调 /auth/me 验证身份与边界字段
	_, mePAT := doJSON[authv1.MeRes](t, baseURL, http.MethodGet, "/api/v1/auth/me", alicePAT, nil)
	if mePAT.Code != 0 || mePAT.Data.AuthType != consts.AuthTypePAT || mePAT.Data.PATWorkspaceId <= 0 {
		t.Fatalf("PAT 调 /auth/me 异常: %+v", mePAT)
	}

	// 允许：读取 alice 空间成员
	_, patReadAlice := doJSON[wsv1.ListMembersRes](t, baseURL, http.MethodGet, "/api/v1/workspaces/alice/members", alicePAT, nil)
	if patReadAlice.Code != 0 {
		t.Fatalf("限定 alice 空间的只读 PAT 读取 alice 空间应成功: %+v", patReadAlice)
	}

	// 拒绝：跨空间读取 bob-lab
	_, patCrossWs := doJSON[wsv1.ListMembersRes](t, baseURL, http.MethodGet, "/api/v1/workspaces/bob-lab/members", alicePAT, nil)
	if patCrossWs.Code == 0 {
		t.Fatalf("限定单空间的 PAT 不应跨空间访问 bob-lab")
	}

	// 拒绝：缺少 apps:write scope 的写操作
	_, patWriteAttempt := doJSON[wsv1.UpsertMemberRes](t, baseURL, http.MethodPost, "/api/v1/workspaces/alice/members", alicePAT, map[string]any{
		"account": "bob",
		"role":    consts.WorkspaceRoleDev,
	})
	if patWriteAttempt.Code == 0 {
		t.Fatalf("仅含 apps:read 的 PAT 不应执行写操作")
	}

	// 7. 吊销 PAT 后立刻返回 401
	_, revokeRes := doJSON[tokenv1.RevokeRes](t, baseURL, http.MethodDelete, fmt.Sprintf("/api/v1/tokens/%d", patId), aliceJWT, nil)
	if revokeRes.Code != 0 || !revokeRes.Data.Revoked {
		t.Fatalf("吊销 PAT 失败: %+v", revokeRes)
	}
	revokedStatus, _ := doJSON[authv1.MeRes](t, baseURL, http.MethodGet, "/api/v1/auth/me", alicePAT, nil)
	if revokedStatus != http.StatusUnauthorized {
		t.Fatalf("吊销后的 PAT 应立刻返回 401，实际=%d", revokedStatus)
	}
}
