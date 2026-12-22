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

	billingv1 "github.com/ayflying/fndeck/server/api/billing/v1"
	"github.com/ayflying/fndeck/server/internal/cmd"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/bootstrap"
)

func apiJSON(t *testing.T, method, url, bearer string, body any) (int, []byte) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body failed: %v", err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		t.Fatalf("new request failed: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("http do %s %s failed: %v", method, url, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func cleanupBillingAndCoreTables(t *testing.T, ctx context.Context) {
	t.Helper()
	_, err := g.DB().Exec(ctx, "TRUNCATE TABLE alert_events, alert_channels, app_static_sites, app_files, billing_ledger, billing_usage_hourly, billing_daily_limits, user_billing_accounts, app_collection_items, app_kv, app_envs, app_releases, app_domains, app_crons, apps, nodes, node_pools, api_tokens, workspace_members, workspaces, users RESTART IDENTITY CASCADE")
	if err != nil {
		t.Fatalf("清理计费集成测试表失败: %v", err)
	}
}

// TestBillingEndToEndMeterSettleLimitAndEnforce 端到端验证个人账号按量计费、每日上限熔断、小时幂等出账与欠费拦截恢复。
func TestBillingEndToEndMeterSettleLimitAndEnforce(t *testing.T) {
	envPath := filepath.Join("..", "..", ".env")
	_ = godotenv.Load(envPath)
	if os.Getenv("GF_DATABASE_DEFAULT_LINK") == "" {
		t.Skip("未配置 GF_DATABASE_DEFAULT_LINK，跳过计费端到端集成测试")
	}
	bootstrap.InitDatabaseFromEnv()
	t.Setenv("FNDECK_BASE_DOMAIN", "fn.local.test")

	ctx := context.Background()
	cleanupBillingAndCoreTables(t, ctx)
	t.Cleanup(func() {
		cleanupBillingAndCoreTables(t, ctx)
		billing.ApplyConfig(billing.DefaultConfig())
	})

	s := g.Server("fndeck-test-billing")
	s.SetAccessLogEnabled(false)
	s.SetDumpRouterMap(false)
	s.SetAddr("127.0.0.1:0")
	cmd.RegisterRoutes(s)
	if err := s.Start(); err != nil {
		t.Fatalf("启动计费测试服务失败: %v", err)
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

	// 1. 注册首个用户（自动为 super_admin）与第二个普通用户
	register := func(username, email string) (string, int64) {
		code, raw := apiJSON(t, http.MethodPost, baseURL+"/api/v1/auth/register", "", map[string]any{
			"username": username,
			"email":    email,
			"password": "Password123!",
		})
		if code != http.StatusOK {
			t.Fatalf("注册 %s 失败 status=%d body=%s", username, code, string(raw))
		}
		var env struct {
			Code int `json:"code"`
			Data struct {
				AccessToken string `json:"access_token"`
				User        struct {
					Id int64 `json:"id"`
				} `json:"user"`
			} `json:"data"`
		}
		if err := json.Unmarshal(raw, &env); err != nil || env.Code != 0 {
			t.Fatalf("解析注册响应失败: %s", string(raw))
		}
		return env.Data.AccessToken, env.Data.User.Id
	}

	adminToken, _ := register("billadmin", "billadmin@test.local")
	userToken, userID := register("billuser", "billuser@test.local")

	// 查询普通用户个人工作空间并造一条测试节点池与应用记录，用于归属与计量验证
	var userWS *entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{OwnerUserId: userID}).Scan(&userWS); err != nil || userWS == nil {
		t.Fatalf("查询普通用户默认空间失败: %v", err)
	}
	poolID, err := dao.NodePools.Ctx(ctx).Data(do.NodePools{
		Slug:       "bill-pool",
		Name:       "计费测试池",
		DriverType: "docker",
		Visibility: "public",
	}).InsertAndGetId()
	if err != nil {
		t.Fatalf("创建节点池失败: %v", err)
	}
	appID, err := dao.Apps.Ctx(ctx).Data(do.Apps{
		WorkspaceId:     userWS.Id,
		PoolId:          poolID,
		Slug:            "demo-fn",
		Mode:            "code",
		Runtime:         "node",
		AuthMode:        "public",
		DataTokenHash:   "dummy_hash_for_billing_test",
		ScaleConfigJson: `{"min_scale":0,"max_scale":1,"memory_mb":512}`,
		Status:          "running",
	}).InsertAndGetId()
	if err != nil {
		t.Fatalf("创建测试应用失败: %v", err)
	}

	// 2. 超管保存按量计费配置：开启计费、设为 enforce 欠费拦截模式、设定单价
	cfg := billing.DefaultConfig()
	cfg.Enabled = true
	cfg.EnforceMode = billing.EnforceModeEnforce
	cfg.FnInvocPricePer10kYuan = 100.0 // 故意调高便于验证整数微元扣款（1 次 = 0.01 元 = 10000 微元）
	code, raw := apiJSON(t, http.MethodPut, baseURL+"/api/v1/admin/billing/config", adminToken, map[string]any{
		"config": cfg,
	})
	if code != http.StatusOK {
		t.Fatalf("超管保存计费配置失败 status=%d body=%s", code, string(raw))
	}

	// 3. 超管给普通用户发放 0.05 元体验金（50,000 微元）
	code, raw = apiJSON(t, http.MethodPost, fmt.Sprintf("%s/api/v1/admin/billing/accounts/%d/adjust", baseURL, userID), adminToken, map[string]any{
		"entry_type":   "grant_credit",
		"amount_micro": 50000,
		"remark":       "集成测试体验金",
	})
	if code != http.StatusOK {
		t.Fatalf("超管发放体验金失败 status=%d body=%s", code, string(raw))
	}

	// 4. 模拟该应用在当前小时发生 6 次调用（应扣 60,000 微元，超过 50,000 体验金 -> 余额变为 -10,000 微元并触发 overdue）
	meter := billing.DefaultMeter()
	meta := &billing.AppOwnerMeta{
		AppID:       appID,
		WorkspaceID: userWS.Id,
		OwnerUserID: userID,
		PoolID:      poolID,
		MemoryMB:    512,
	}
	meter.RecordFunctionUsage(ctx, meta, 6, 1.5, 0, 1024*1024)
	meter.RecordDataUsage(ctx, appID, 20, 10)
	meter.RecordStorageUpload(ctx, appID, 2)
	meter.RecordStorageDownload(ctx, appID, 3, 512*1024)
	meter.RecordStaticUsage(ctx, meta, 4, 256*1024)

	// 5. 普通用户设置每日调用次数上限为 5，验证 CheckAllowed 立即返回 429
	code, raw = apiJSON(t, http.MethodPut, baseURL+"/api/v1/billing/limits", userToken, map[string]any{
		"app_id":                appID,
		"max_daily_invocations": 5,
		"enabled":               true,
	})
	if code != http.StatusOK {
		t.Fatalf("用户设置每日上限失败 status=%d body=%s", code, string(raw))
	}
	if reason := meter.CheckAllowed(ctx, userID, appID, billing.CheckKindFunction); reason == nil || reason.HTTPStatus != http.StatusTooManyRequests {
		t.Fatalf("超过每日调用上限应返回 429，实际: %+v", reason)
	}

	// 6. 超管手动触发当前小时结算，验证幂等出账与体验金优先扣减
	code, raw = apiJSON(t, http.MethodPost, baseURL+"/api/v1/admin/billing/settle-now", adminToken, map[string]any{
		"include_current": true,
	})
	if code != http.StatusOK {
		t.Fatalf("手动结算失败 status=%d body=%s", code, string(raw))
	}
	var settleEnv struct {
		Data billingv1.AdminSettleNowRes `json:"data"`
	}
	_ = json.Unmarshal(raw, &settleEnv)
	if settleEnv.Data.Result.SettledApps < 1 || settleEnv.Data.Result.TotalCostMicro < 60000 {
		t.Fatalf("结算结果不符合预期: %+v", settleEnv.Data.Result)
	}

	// 二次结算同一小时必须幂等不重复扣费
	_, raw2 := apiJSON(t, http.MethodPost, baseURL+"/api/v1/admin/billing/settle-now", adminToken, map[string]any{
		"include_current": true,
	})
	var settleEnv2 struct {
		Data billingv1.AdminSettleNowRes `json:"data"`
	}
	_ = json.Unmarshal(raw2, &settleEnv2)
	if settleEnv2.Data.Result.TotalCostMicro != 0 {
		t.Fatalf("同一小时二次结算不应重复计费: %+v", settleEnv2.Data.Result)
	}

	// 7. 核验个人账户已进入 overdue，且欠费拦截返回 402
	_, acctRaw := apiJSON(t, http.MethodGet, baseURL+"/api/v1/billing/account", userToken, nil)
	var acctEnv struct {
		Data billingv1.GetAccountRes `json:"data"`
	}
	_ = json.Unmarshal(acctRaw, &acctEnv)
	if acctEnv.Data.Account.Status != billing.AccountStatusOverdue || acctEnv.Data.Account.FreeCreditMicro != 0 || acctEnv.Data.Account.BalanceMicro >= 0 {
		t.Fatalf("结算后账户状态应为 overdue 且余额为负: %+v", acctEnv.Data.Account)
	}
	if reason := meter.CheckAllowed(ctx, userID, appID, billing.CheckKindFunction); reason == nil || reason.HTTPStatus != http.StatusPaymentRequired {
		t.Fatalf("enforce 欠费状态下应返回 402，实际: %+v", reason)
	}

	// 8. 超管人工加款 1 元（1,000,000 微元），验证自动恢复 active
	code, raw = apiJSON(t, http.MethodPost, fmt.Sprintf("%s/api/v1/admin/billing/accounts/%d/adjust", baseURL, userID), adminToken, map[string]any{
		"entry_type":   "admin_adjust",
		"amount_micro": 1000000,
		"remark":       "人工补款解封",
	})
	if code != http.StatusOK {
		t.Fatalf("超管人工加款失败 status=%d body=%s", code, string(raw))
	}
	var adjEnv struct {
		Data billingv1.AdminAdjustAccountRes `json:"data"`
	}
	_ = json.Unmarshal(raw, &adjEnv)
	if adjEnv.Data.Account.Status != billing.AccountStatusActive || adjEnv.Data.Account.AvailableMicro <= 0 {
		t.Fatalf("补款后账户应自动恢复 active: %+v", adjEnv.Data.Account)
	}

	// 9. 验证个人账单查询、资金流水与超管总览接口全部正常返回
	code, _ = apiJSON(t, http.MethodGet, baseURL+"/api/v1/billing/usage?granularity=day&days=7", userToken, nil)
	if code != http.StatusOK {
		t.Fatalf("查询个人用量账单失败 status=%d", code)
	}
	code, _ = apiJSON(t, http.MethodGet, baseURL+"/api/v1/billing/ledger", userToken, nil)
	if code != http.StatusOK {
		t.Fatalf("查询个人资金流水失败 status=%d", code)
	}
	code, _ = apiJSON(t, http.MethodGet, baseURL+"/api/v1/admin/billing/overview?days=30", adminToken, nil)
	if code != http.StatusOK {
		t.Fatalf("查询超管总览失败 status=%d", code)
	}

	// 10. 验证应用详情“资源概况”四栏统计接口正确返回自然月累计、今日 RU/WU、独立云存储与静态托管指标及生效上限
	code, ovRaw := apiJSON(t, http.MethodGet, fmt.Sprintf("%s/api/v1/workspaces/%s/apps/%s/usage-overview", baseURL, userWS.Slug, "demo-fn"), userToken, nil)
	if code != http.StatusOK {
		t.Fatalf("查询应用资源概况失败 status=%d body=%s", code, string(ovRaw))
	}
	var ovEnv struct {
		Data struct {
			Overview billing.AppUsageOverview `json:"overview"`
		} `json:"data"`
	}
	if err := json.Unmarshal(ovRaw, &ovEnv); err != nil {
		t.Fatalf("解析应用资源概况响应失败: %v body=%s", err, string(ovRaw))
	}
	ov := ovEnv.Data.Overview
	if ov.FnMonthInvocations != 6 || ov.DBTodayRU != 20 || ov.DBTodayWU != 10 ||
		ov.StorageMonthUploadOps != 2 || ov.StorageMonthDownloadOps != 3 || ov.StorageMonthEgressBytes != 512*1024 ||
		ov.StaticMonthRequests != 4 || ov.StaticMonthEgressBytes != 256*1024 ||
		ov.Limits.Scope != "app" || ov.Limits.MaxDailyInvocations != 5 {
		t.Fatalf("应用资源概况分域数据不符合预期: %+v", ov)
	}
}
