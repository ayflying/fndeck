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
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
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
	_, err := g.DB().Exec(ctx, "TRUNCATE TABLE alert_events, alert_channels, app_static_sites, app_files, app_subscriptions, billing_ledger, billing_usage_hourly, billing_daily_limits, user_billing_accounts, app_collection_items, app_kv, app_envs, app_releases, app_domains, app_crons, apps, nodes, node_pools, user_group_members, user_groups, api_tokens, workspace_members, workspaces, users RESTART IDENTITY CASCADE")
	if err != nil {
		t.Fatalf("清理计费集成测试表失败: %v", err)
	}
	// 同步清理 Redis 中残留的计费小时/日桶、结算幂等标记与防刷计数键，保证同小时内可重复执行测试
	if rdb := redisclient.Default(); rdb != nil {
		for _, pat := range []string{"fnd:bill:*", "fnd:aa:*"} {
			if keys, scanErr := redisclient.ScanKeys(ctx, rdb, pat, 2000, 100); scanErr == nil && len(keys) > 0 {
				_ = rdb.Del(ctx, keys...).Err()
			}
		}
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
		_, _ = g.DB().Exec(ctx, "DELETE FROM system_settings WHERE setting_key IN ('billing', 'anti_abuse')")
		billing.ApplyConfig(billing.DefaultConfig())
		billing.ApplyAntiAbuseConfig(billing.DefaultAntiAbuseConfig())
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

	// 为普通测试用户分配用户组（未分组账号默认禁止创建应用）
	grpID, err := dao.UserGroups.Ctx(ctx).Data(do.UserGroups{
		Slug:           "bill-test-group",
		Name:           "计费测试组",
		QuotaJson:      `{"max_apps":5,"max_replicas":2,"max_cpu_cores":1,"max_memory_mb":512,"allow_postgres":true,"allow_custom_image":false}`,
		AllowedPoolIds: `[]`,
	}).InsertAndGetId()
	if err != nil {
		t.Fatalf("创建计费测试用户组失败: %v", err)
	}
	if _, err = dao.UserGroupMembers.Ctx(ctx).Data(do.UserGroupMembers{
		GroupId: grpID,
		UserId:  userID,
	}).Insert(); err != nil {
		t.Fatalf("加入计费测试用户组失败: %v", err)
	}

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

	// 1.1 验证历史未选套餐应用自动兜底为「免费版」，再由超管分配 0 配额测试套餐并开启「超额转按量」以验证按量出账与欠费拦截
	var zeroPlan *entity.BillingPlans
	_ = dao.BillingPlans.Ctx(ctx).Where(do.BillingPlans{Code: "test_zero_quota"}).Scan(&zeroPlan)
	var zeroPlanID int64
	if zeroPlan != nil {
		zeroPlanID = zeroPlan.Id
	} else {
		code, planRaw := apiJSON(t, http.MethodPost, baseURL+"/api/v1/admin/billing/plans", adminToken, map[string]any{
			"id": 0, "code": "test_zero_quota", "name": "集成测试零配额档", "description": "仅用于测试超额按量结算",
			"price_month_micro": 0, "sort_order": 999, "is_public": false, "is_enabled": true,
		})
		if code != http.StatusOK {
			t.Fatalf("创建测试套餐模板失败 status=%d body=%s", code, string(planRaw))
		}
		var planEnv struct {
			Data billingv1.AdminSavePlanRes `json:"data"`
		}
		_ = json.Unmarshal(planRaw, &planEnv)
		zeroPlanID = planEnv.Data.Plan.Id
	}
	code, assignRaw := apiJSON(t, http.MethodPost, fmt.Sprintf("%s/api/v1/admin/billing/apps/%d/subscription", baseURL, appID), adminToken, map[string]any{
		"plan_id":       zeroPlanID,
		"duration_days": 30,
		"overage_payg":  true,
		"remark":        "集成测试验证超额按量扣费",
	})
	if code != http.StatusOK {
		t.Fatalf("超管分配应用测试套餐失败 status=%d body=%s", code, string(assignRaw))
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
		CPUCores:    1.0,
		MemoryMB:    512,
	}
	meter.RecordFunctionComputeUsage(ctx, meta, 6, 3.0, 0, 1.5, 0, 1024*1024)
	meter.RecordDataUsage(ctx, appID, 20, 10)
	meter.RecordStorageUpload(ctx, appID, 2)
	meter.RecordStorageDownload(ctx, appID, 3, 512*1024)
	meter.RecordStaticUsage(ctx, meta, 4, 256*1024)

	// 5. 超管通过系统管理配置统一单用户防刷每日请求上限为 5，验证 CheckAllowed 立即返回 429，随后恢复默认宽松防刷配置
	code, raw = apiJSON(t, http.MethodPut, baseURL+"/api/v1/admin/settings/anti-abuse", adminToken, map[string]any{
		"enabled": true,
		"global": map[string]any{
			"max_qps": 0, "max_daily_requests": 100000, "max_daily_egress_mb": 0, "max_daily_fn_gbs": 0, "max_daily_data_ops": 0,
		},
		"per_user": map[string]any{
			"max_qps": 0, "max_daily_requests": 5, "max_daily_egress_mb": 0, "max_daily_fn_gbs": 0, "max_daily_data_ops": 0,
		},
	})
	if code != http.StatusOK {
		t.Fatalf("超管设置系统防刷保护失败 status=%d body=%s", code, string(raw))
	}
	if reason := meter.CheckAllowed(ctx, userID, appID, billing.CheckKindFunction); reason == nil || reason.HTTPStatus != http.StatusTooManyRequests {
		t.Fatalf("超过系统防刷单用户每日请求上限应返回 429，实际: %+v", reason)
	}
	_, _ = apiJSON(t, http.MethodPut, baseURL+"/api/v1/admin/settings/anti-abuse", adminToken, map[string]any{
		"enabled": true,
		"global": map[string]any{
			"max_qps": 0, "max_daily_requests": 0, "max_daily_egress_mb": 0, "max_daily_fn_gbs": 0, "max_daily_data_ops": 0,
		},
		"per_user": map[string]any{
			"max_qps": 0, "max_daily_requests": 0, "max_daily_egress_mb": 0, "max_daily_fn_gbs": 0, "max_daily_data_ops": 0,
		},
	})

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
	if ov.FnMonthInvocations != 6 || ov.FnMonthVCPUSec < 2.99 || ov.FnMonthGBs < 1.49 || ov.DBTodayRU != 20 || ov.DBTodayWU != 10 ||
		ov.StorageMonthUploadOps != 2 || ov.StorageMonthDownloadOps != 3 || ov.StorageMonthEgressBytes != 512*1024 ||
		ov.StaticMonthRequests != 4 || ov.StaticMonthEgressBytes != 256*1024 ||
		ov.Limits.Scope != "plan" || ov.Limits.CeilingPlanName != "集成测试零配额档" ||
		ov.ActivePlan == nil || ov.ActivePlan.PlanCode != "test_zero_quota" || !ov.ActivePlan.OveragePayg {
		t.Fatalf("应用资源概况分域数据不符合预期: %+v", ov)
	}

	// 11. 验证应用级套餐独立生命周期：默认免费版 -> 关闭/开启超额转按量开关 -> 升配高档 -> 直接降配低档退差额 -> 退订切回免费版
	var freePlan *entity.BillingPlans
	var basicPlan *entity.BillingPlans
	var standardPlan *entity.BillingPlans
	_ = dao.BillingPlans.Ctx(ctx).Where(do.BillingPlans{Code: "free"}).Scan(&freePlan)
	_ = dao.BillingPlans.Ctx(ctx).Where(do.BillingPlans{Code: "basic"}).Scan(&basicPlan)
	_ = dao.BillingPlans.Ctx(ctx).Where(do.BillingPlans{Code: "standard"}).Scan(&standardPlan)
	if freePlan == nil || basicPlan == nil || standardPlan == nil {
		t.Fatalf("未找到预置 free/basic/standard 套餐模板")
	}

	// 新建第二个应用（选免费版，默认关闭超额转按量）
	code, cRaw := apiJSON(t, http.MethodPost, fmt.Sprintf("%s/api/v1/workspaces/%s/apps", baseURL, userWS.Slug), userToken, map[string]any{
		"slug":         "plan-app",
		"pool_slug":    "bill-pool",
		"plan_id":      freePlan.Id,
		"overage_payg": false,
		"mode":         "code",
		"runtime":      "node",
	})
	if code != http.StatusOK {
		t.Fatalf("网站选免费版创建应用失败 status=%d body=%s", code, string(cRaw))
	}
	var cEnv struct {
		Code int `json:"code"`
		Data struct {
			App struct {
				Id         int64                    `json:"id"`
				ActivePlan *billing.ActivePlanBrief `json:"active_plan"`
			} `json:"app"`
		} `json:"data"`
	}
	_ = json.Unmarshal(cRaw, &cEnv)
	if cEnv.Code != 0 || cEnv.Data.App.Id <= 0 || cEnv.Data.App.ActivePlan == nil || cEnv.Data.App.ActivePlan.PlanCode != "free" || cEnv.Data.App.ActivePlan.OveragePayg {
		t.Fatalf("新建免费应用套餐信息不符: body=%s", string(cRaw))
	}
	planAppID := cEnv.Data.App.Id

	// 用完免费版云函数调用额度（15000 次）-> 关闭超额转按量时立即 429 拦截
	planMeta := &billing.AppOwnerMeta{AppID: planAppID, WorkspaceID: userWS.Id, OwnerUserID: userID, PoolID: poolID, MemoryMB: 256}
	meter.RecordFunctionUsage(ctx, planMeta, freePlan.QuotaMonthlyInvocations, 1, 0, 0)
	if reason := meter.CheckAllowed(ctx, userID, planAppID, billing.CheckKindFunction); reason == nil || reason.HTTPStatus != http.StatusTooManyRequests {
		t.Fatalf("关闭超额转按量时用完免费额度应返回 429，实际=%+v", reason)
	}

	// 实时开启该应用的「超额转按量」开关 -> 立即放行
	code, pRaw := apiJSON(t, http.MethodPatch, fmt.Sprintf("%s/api/v1/billing/apps/%d/subscription", baseURL, planAppID), userToken, map[string]any{
		"overage_payg": true,
		"auto_renew":   true,
	})
	if code != http.StatusOK {
		t.Fatalf("开启应用超额转按量开关失败 status=%d body=%s", code, string(pRaw))
	}
	if reason := meter.CheckAllowed(ctx, userID, planAppID, billing.CheckKindFunction); reason != nil {
		t.Fatalf("开启超额转按量开关后应放行请求，实际拦截=%+v", reason)
	}

	// 超管补款 50 元，先升级至标准版，再直接降级至基础版（验证退还差额），最后退订切回免费版
	_, _ = apiJSON(t, http.MethodPost, fmt.Sprintf("%s/api/v1/admin/billing/accounts/%d/adjust", baseURL, userID), adminToken, map[string]any{
		"entry_type": "admin_adjust", "amount_micro": 50_000_000, "remark": "升降级测试补款",
	})
	code, upRaw := apiJSON(t, http.MethodPost, fmt.Sprintf("%s/api/v1/billing/apps/%d/subscription", baseURL, planAppID), userToken, map[string]any{
		"plan_id": standardPlan.Id, "overage_payg": true, "auto_renew": false,
	})
	if code != http.StatusOK {
		t.Fatalf("升级应用至标准版失败 status=%d body=%s", code, string(upRaw))
	}
	var upEnv struct {
		Code int `json:"code"`
		Data billingv1.SubscribeAppPlanRes `json:"data"`
	}
	_ = json.Unmarshal(upRaw, &upEnv)
	if upEnv.Code != 0 || upEnv.Data.Subscription.PlanCode != "standard" || upEnv.Data.ChargedMicro <= 0 {
		t.Fatalf("升级标准版响应不符: %s", string(upRaw))
	}

	// 直接降级至基础版（标准版剩余残值 > 基础版价格，应差额退还至余额）
	code, downPlanRaw := apiJSON(t, http.MethodPost, fmt.Sprintf("%s/api/v1/billing/apps/%d/subscription", baseURL, planAppID), userToken, map[string]any{
		"plan_id": basicPlan.Id, "overage_payg": true, "auto_renew": false,
	})
	if code != http.StatusOK {
		t.Fatalf("直接降级应用至基础版失败 status=%d body=%s", code, string(downPlanRaw))
	}
	var downPlanEnv struct {
		Code int `json:"code"`
		Data billingv1.SubscribeAppPlanRes `json:"data"`
	}
	_ = json.Unmarshal(downPlanRaw, &downPlanEnv)
	if downPlanEnv.Code != 0 || downPlanEnv.Data.Subscription.PlanCode != "basic" || downPlanEnv.Data.RefundMicro <= 0 {
		t.Fatalf("直接降级至基础版应生效并退还差额: %s", string(downPlanRaw))
	}

	code, dgRaw := apiJSON(t, http.MethodDelete, fmt.Sprintf("%s/api/v1/billing/apps/%d/subscription", baseURL, planAppID), userToken, nil)
	if code != http.StatusOK {
		t.Fatalf("退订切回免费版失败 status=%d body=%s", code, string(dgRaw))
	}
	var dgEnv struct {
		Code int `json:"code"`
		Data billingv1.DowngradeAppSubscriptionRes `json:"data"`
	}
	_ = json.Unmarshal(dgRaw, &dgEnv)
	if dgEnv.Code != 0 || dgEnv.Data.RefundMicro <= 0 || dgEnv.Data.Subscription == nil || dgEnv.Data.Subscription.PlanCode != "free" {
		t.Fatalf("退订后应折算退费并立即切回免费版，实际=%s", string(dgRaw))
	}
}
