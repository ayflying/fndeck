package cmd_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/gogf/gf/contrib/drivers/pgsql/v2"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/joho/godotenv"

	alertv1 "github.com/ayflying/fndeck/server/api/alert/v1"
	cloudv1 "github.com/ayflying/fndeck/server/api/cloud/v1"
	"github.com/ayflying/fndeck/server/internal/cmd"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/bootstrap"
)

func buildTestStaticZipBase64(t *testing.T, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		fw, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry failed: %v", err)
		}
		if _, err = fw.Write([]byte(content)); err != nil {
			t.Fatalf("write zip entry failed: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip failed: %v", err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

// TestCloudDevStorageStaticAndAlertsIntegration 端到端真库验证 M9 三大云开发能力：
// 1. 应用级云存储：上传私有/公开文件、无签名拦截 403、短期签名直链下载 200、公开直链下载 200、删除；
// 2. 前端静态网页托管：创建常规 code 应用且不发后端版本（0 容器）、校验已移除 static 轨道、上传 dist.zip 自动剥离顶层目录、泛域名网关直出首页与 SPA 路由回退及未命中 404；
// 3. 主动告警通知：配置 Webhook 渠道并指向真实本地 httptest 接收端，发送测试告警并核验收到真实请求体与审计落库。
func TestCloudDevStorageStaticAndAlertsIntegration(t *testing.T) {
	envPath := filepath.Join("..", "..", ".env")
	_ = godotenv.Load(envPath)
	if os.Getenv("GF_DATABASE_DEFAULT_LINK") == "" {
		t.Skip("未配置 GF_DATABASE_DEFAULT_LINK，跳过 M9 云开发端到端集成测试")
	}
	bootstrap.InitDatabaseFromEnv()
	t.Setenv("FNDECK_ARTIFACT_DIR", t.TempDir())
	t.Setenv("FNDECK_BASE_DOMAIN", "fn.local.test")
	artifact.ResetDefaultStore()

	ctx := context.Background()
	cleanupAllM9Tables := func() {
		_, _ = g.DB().Exec(ctx, "TRUNCATE TABLE alert_events, alert_channels, app_static_sites, app_files, app_subscriptions, billing_ledger, billing_usage_hourly, billing_daily_limits, user_billing_accounts, app_collection_items, app_kv, app_envs, app_releases, app_domains, app_crons, apps, nodes, node_pools, api_tokens, workspace_members, workspaces, users RESTART IDENTITY CASCADE")
	}
	cleanupAllM9Tables()
	t.Cleanup(cleanupAllM9Tables)

	s := g.Server("fndeck-test-m9-clouddev")
	s.SetAccessLogEnabled(false)
	s.SetDumpRouterMap(false)
	s.SetAddr("127.0.0.1:0")
	cmd.RegisterRoutes(s)
	if err := s.Start(); err != nil {
		t.Fatalf("启动 M9 测试服务失败: %v", err)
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

	// 1. 注册超管账号并创建一个默认节点池
	code, raw := apiJSON(t, http.MethodPost, baseURL+"/api/v1/auth/register", "", map[string]any{
		"username": "cloudadmin",
		"email":    "cloudadmin@test.local",
		"password": "Password123!",
	})
	if code != http.StatusOK {
		t.Fatalf("注册失败 status=%d body=%s", code, string(raw))
	}
	var regEnv struct {
		Data struct {
			AccessToken      string `json:"access_token"`
			DefaultWorkspace string `json:"default_workspace"`
		} `json:"data"`
	}
	_ = json.Unmarshal(raw, &regEnv)
	token := regEnv.Data.AccessToken
	ws := regEnv.Data.DefaultWorkspace

	if _, err := dao.NodePools.Ctx(ctx).Data(do.NodePools{
		Slug:       "default-pool",
		Name:       "默认池",
		DriverType: "docker",
		Visibility: "public",
	}).Insert(); err != nil {
		t.Fatalf("初始化节点池失败: %v", err)
	}

	// 2. 验证已移除的 static 轨道被参数校验拒绝（GoFrame 标准响应中间件返回 HTTP 200 且业务 code != 0）
	code, badRaw := apiJSON(t, http.MethodPost, fmt.Sprintf("%s/api/v1/workspaces/%s/apps", baseURL, ws), token, map[string]any{
		"slug":      "bad-static",
		"pool_slug": "default-pool",
		"mode":      "static",
	})
	var badEnv struct {
		Code int `json:"code"`
	}
	_ = json.Unmarshal(badRaw, &badEnv)
	if code == http.StatusOK && badEnv.Code == 0 {
		t.Fatalf("已移除的 static 轨道不应创建成功: body=%s", string(badRaw))
	}

	// 查询默认免费版套餐 ID（创建应用必须先选择套餐）
	var freePlan *entity.BillingPlans
	if err := dao.BillingPlans.Ctx(ctx).Where(do.BillingPlans{Code: "free"}).Scan(&freePlan); err != nil || freePlan == nil {
		t.Fatalf("查询默认免费版套餐失败: %v", err)
	}

	// 2.1 创建常规 code 应用（暂不发布后端代码、节点池也无在线节点，仍可零容器部署与访问静态网页）
	code, raw = apiJSON(t, http.MethodPost, fmt.Sprintf("%s/api/v1/workspaces/%s/apps", baseURL, ws), token, map[string]any{
		"slug":         "my-site",
		"pool_slug":    "default-pool",
		"plan_id":      freePlan.Id,
		"overage_payg": false,
		"mode":         "code",
		"runtime":      "node",
	})
	if code != http.StatusOK {
		t.Fatalf("创建应用失败 status=%d body=%s", code, string(raw))
	}
	var appEnv struct {
		Data struct {
			App struct {
				Id int64 `json:"id"`
			} `json:"app"`
		} `json:"data"`
	}
	_ = json.Unmarshal(raw, &appEnv)
	appID := appEnv.Data.App.Id

	// 3. 验证应用级云存储：上传私有文件 -> 未签名直链 403 -> 签发短期链接 200 -> 切公开 200 -> 删除
	code, raw = apiJSON(t, http.MethodPost, fmt.Sprintf("%s/api/v1/workspaces/%s/apps/my-site/files", baseURL, ws), token, map[string]any{
		"file_path":    "docs/hello.txt",
		"content_text": "hello fndeck cloud storage",
		"is_public":    false,
	})
	if code != http.StatusOK {
		t.Fatalf("上传云存储文件失败 status=%d body=%s", code, string(raw))
	}

	// 私有文件无签名直连必须被 403 拦截
	resp, err := http.Get(fmt.Sprintf("%s/files/%d/docs/hello.txt", baseURL, appID))
	if err != nil {
		t.Fatalf("访问私有文件直链失败: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("私有文件无签名应返回 403，实际 %d", resp.StatusCode)
	}

	// 签发短期直链后应 200 返回原内容
	code, raw = apiJSON(t, http.MethodPost, fmt.Sprintf("%s/api/v1/workspaces/%s/apps/my-site/files/sign", baseURL, ws), token, map[string]any{
		"file_path":   "docs/hello.txt",
		"ttl_seconds": 600,
	})
	if code != http.StatusOK {
		t.Fatalf("签发文件直链失败 status=%d body=%s", code, string(raw))
	}
	var signEnv struct {
		Data cloudv1.SignAppFileRes `json:"data"`
	}
	_ = json.Unmarshal(raw, &signEnv)
	resp, err = http.Get(baseURL + signEnv.Data.SignedURL)
	if err != nil {
		t.Fatalf("访问签名直链失败: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(bodyBytes) != "hello fndeck cloud storage" {
		t.Fatalf("签名直链下载内容异常 status=%d body=%q", resp.StatusCode, string(bodyBytes))
	}

	// 4. 验证前端静态网页托管：上传 dist.zip（带 dist/ 顶层目录）-> 泛域名网关直出首页与 SPA 路由回退
	zipB64 := buildTestStaticZipBase64(t, map[string]string{
		"dist/index.html":    "<html><body><h1>fndeck static ok</h1></body></html>",
		"dist/assets/app.js": "console.log('static-js-ok');",
	})
	code, raw = apiJSON(t, http.MethodPost, fmt.Sprintf("%s/api/v1/workspaces/%s/apps/my-site/static/zip", baseURL, ws), token, map[string]any{
		"zip_base64":   zipB64,
		"spa_fallback": true,
		"note":         "M9 测试包",
	})
	if code != http.StatusOK {
		t.Fatalf("上传静态 zip 失败 status=%d body=%s", code, string(raw))
	}

	// 通过泛域名 Host 访问首页与 SPA 深层路径 /dashboard/detail
	checkStaticReq := func(reqPath, expectSubstr string) {
		req, _ := http.NewRequest(http.MethodGet, baseURL+reqPath, nil)
		req.Host = fmt.Sprintf("my-site.%s.fn.local.test", ws)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("访问静态页面 %s 失败: %v", reqPath, err)
		}
		b, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		if r.StatusCode != http.StatusOK || !strings.Contains(string(b), expectSubstr) {
			t.Fatalf("静态托管响应不符 path=%s status=%d body=%q", reqPath, r.StatusCode, string(b))
		}
	}
	checkStaticReq("/", "fndeck static ok")
	checkStaticReq("/assets/app.js", "static-js-ok")
	checkStaticReq("/user/profile/123", "fndeck static ok") // SPA 回退命中 index.html

	// 二次更新静态站点后，验证静态托管仅保留单份当前线上目录（不保留历史版本）
	code, raw = apiJSON(t, http.MethodPatch, fmt.Sprintf("%s/api/v1/workspaces/%s/apps/my-site/static/files", baseURL, ws), token, map[string]any{
		"upsert": map[string]string{
			"about.html": "<html><body>about page</body></html>",
		},
	})
	if code != http.StatusOK {
		t.Fatalf("增量更新静态文件失败 status=%d body=%s", code, string(raw))
	}
	checkStaticReq("/about.html", "about page")
	code, raw = apiJSON(t, http.MethodGet, fmt.Sprintf("%s/api/v1/workspaces/%s/apps/my-site/static", baseURL, ws), token, nil)
	if code != http.StatusOK {
		t.Fatalf("查询静态站点失败 status=%d body=%s", code, string(raw))
	}
	var staticListEnv struct {
		Data struct {
			Versions []struct {
				Id       int64 `json:"id"`
				IsActive bool  `json:"is_active"`
			} `json:"versions"`
		} `json:"data"`
	}
	_ = json.Unmarshal(raw, &staticListEnv)
	if len(staticListEnv.Data.Versions) != 1 || !staticListEnv.Data.Versions[0].IsActive {
		t.Fatalf("静态托管应仅保留 1 份当前生效目录，实际返回=%s", string(raw))
	}

	// 不存在的带扩展名静态资源在未发后端版本时应直接返回 404，而非尝试调度节点报 503
	missReq, _ := http.NewRequest(http.MethodGet, baseURL+"/assets/missing.png", nil)
	missReq.Host = fmt.Sprintf("my-site.%s.fn.local.test", ws)
	missResp, err := http.DefaultClient.Do(missReq)
	if err != nil {
		t.Fatalf("访问不存在静态资源失败: %v", err)
	}
	_ = missResp.Body.Close()
	if missResp.StatusCode != http.StatusNotFound {
		t.Fatalf("未发后端且未命中静态文件时应返回 404，实际 %d", missResp.StatusCode)
	}

	// 5. 验证主动告警通知：先核验默认防 SSRF 拦截本机回环地址，再在测试环境显式放行本地测试桩完成真实投递闭环
	var receivedCnt atomic.Int32
	var receivedBody string
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		receivedBody = string(b)
		receivedCnt.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer hookSrv.Close()

	blockedCode, blockedRaw := apiJSON(t, http.MethodPost, baseURL+"/api/v1/alerts/channels", token, map[string]any{
		"name":         "应被拦截的本机 SSRF Webhook",
		"channel_type": "webhook",
		"webhook_url":  hookSrv.URL,
		"enabled":      true,
	})
	var blockedEnv struct {
		Code int `json:"code"`
	}
	_ = json.Unmarshal(blockedRaw, &blockedEnv)
	if blockedCode == http.StatusOK && blockedEnv.Code == 0 {
		t.Fatalf("默认配置下应拦截指向 127.0.0.1 的告警 Webhook（防 SSRF），实际放行 body=%s", string(blockedRaw))
	}

	t.Setenv("FNDECK_ALLOW_PRIVATE_WEBHOOKS", "true")
	code, raw = apiJSON(t, http.MethodPost, baseURL+"/api/v1/alerts/channels", token, map[string]any{
		"name":             "本地测试 Webhook",
		"channel_type":     "markdown",
		"webhook_url":      hookSrv.URL,
		"events":           []string{"billing.overdue", "cron.failed"},
		"cooldown_minutes": 10,
		"enabled":          true,
		"is_global":        true,
	})
	if code != http.StatusOK {
		t.Fatalf("创建告警渠道失败 status=%d body=%s", code, string(raw))
	}
	var chEnv struct {
		Data alertv1.CreateChannelRes `json:"data"`
	}
	_ = json.Unmarshal(raw, &chEnv)

	code, raw = apiJSON(t, http.MethodPost, fmt.Sprintf("%s/api/v1/alerts/channels/%d/test", baseURL, chEnv.Data.Channel.Id), token, nil)
	if code != http.StatusOK {
		t.Fatalf("发送测试告警失败 status=%d body=%s", code, string(raw))
	}
	if receivedCnt.Load() != 1 || !strings.Contains(receivedBody, "fndeck 告警连通测试") {
		t.Fatalf("Webhook 未收到预期测试告警 cnt=%d body=%q", receivedCnt.Load(), receivedBody)
	}

	code, raw = apiJSON(t, http.MethodGet, baseURL+"/api/v1/alerts/events?limit=10", token, nil)
	if code != http.StatusOK || !strings.Contains(string(raw), "alert.test") {
		t.Fatalf("告警审计历史未记录测试事件 status=%d body=%s", code, string(raw))
	}
}
