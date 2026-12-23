package billing

import (
	"context"
	"net/http"
	"testing"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

func TestAntiAbuseIndependentOfBillingAndDualScope(t *testing.T) {
	// 强制隔离为无 Redis 内存降级模式，避免 CI 注入 FNDECK_REDIS_URL 时与并行集成测试共享 Redis 计数桶
	t.Setenv("FNDECK_REDIS_URL", "")
	t.Setenv("FNDECK_REDIS_ADDRS", "")
	redisclient.Reset()
	t.Cleanup(redisclient.Reset)

	origBill := CurrentConfig()
	origAA := CurrentAntiAbuseConfig()
	t.Cleanup(func() {
		ApplyConfig(origBill)
		ApplyAntiAbuseConfig(origAA)
	})

	// 即使彻底关闭计费总开关，系统防刷保护也必须独立采集与熔断
	billOff := DefaultConfig()
	billOff.Enabled = false
	ApplyConfig(billOff)

	ApplyAntiAbuseConfig(AntiAbuseConfig{
		Enabled: true,
		Global: AntiAbuseLimits{
			MaxQPS:           100,
			MaxDailyRequests: 10,
			MaxDailyEgressMB: 20,
			MaxDailyFnGBs:    100,
			MaxDailyDataOps:  1000,
		},
		PerUser: AntiAbuseLimits{
			MaxQPS:           2,
			MaxDailyRequests: 5,
			MaxDailyEgressMB: 10,
			MaxDailyFnGBs:    50,
			MaxDailyDataOps:  300,
		},
	})

	ctx := context.Background()
	m := NewMeter()

	// 1. 单用户 QPS 限流（前 2 次放行，第 3 次命中单用户 QPS 429，另一用户仍放行）
	if r := m.CheckAllowed(ctx, 101, 1, CheckKindFunction); r != nil {
		t.Fatalf("第 1 次请求应放行: %+v", r)
	}
	if r := m.CheckAllowed(ctx, 101, 1, CheckKindFunction); r != nil {
		t.Fatalf("第 2 次请求应放行: %+v", r)
	}
	if r := m.CheckAllowed(ctx, 101, 1, CheckKindFunction); r == nil || r.HTTPStatus != http.StatusTooManyRequests || r.Code != "ANTI_ABUSE_USER:qps" {
		t.Fatalf("第 3 次请求应命中单用户 QPS 防刷 429，实际=%+v", r)
	}
	if r := m.CheckAllowed(ctx, 102, 2, CheckKindFunction); r != nil {
		t.Fatalf("用户 102 未超 QPS 应放行: %+v", r)
	}

	// 2. 放宽 QPS，测试单用户与平台全局的每日防刷汇总（关闭计费开关下 Record* 仍写入防刷日桶）
	ApplyAntiAbuseConfig(AntiAbuseConfig{
		Enabled: true,
		Global: AntiAbuseLimits{
			MaxQPS:           0,
			MaxDailyRequests: 8,
			MaxDailyEgressMB: 20,
			MaxDailyFnGBs:    100,
			MaxDailyDataOps:  500,
		},
		PerUser: AntiAbuseLimits{
			MaxQPS:           0,
			MaxDailyRequests: 5,
			MaxDailyEgressMB: 10,
			MaxDailyFnGBs:    50,
			MaxDailyDataOps:  300,
		},
	})

	metaU1 := &AppOwnerMeta{AppID: 1, WorkspaceID: 1, OwnerUserID: 101, PoolID: 1}
	metaU2 := &AppOwnerMeta{AppID: 2, WorkspaceID: 2, OwnerUserID: 102, PoolID: 1}
	// 用户 101 发起 3 次函数调用 + 2 次静态请求 = 5 次请求（触达单用户每日请求上限 5）
	m.RecordFunctionUsage(ctx, metaU1, 3, 10, 0, 2*1024*1024)
	m.RecordStaticUsage(ctx, metaU1, 2, 1*1024*1024)
	if r := m.CheckAllowed(ctx, 101, 1, CheckKindFunction); r == nil || r.Code != "ANTI_ABUSE_USER:daily_requests" {
		t.Fatalf("用户 101 达到单用户每日请求上限应返回 ANTI_ABUSE_USER:daily_requests，实际=%+v", r)
	}
	// 数据读写与静态发布互不误杀
	if r := m.CheckAllowed(ctx, 101, 1, CheckKindDataRead); r != nil {
		t.Fatalf("数据读写未超 daily_data_ops 不应被日请求上限误杀: %+v", r)
	}
	if r := m.CheckCapacityIncoming(ctx, 101, 1, CheckKindStaticWrite, 1024); r != nil {
		t.Fatalf("静态发版写操作由套餐容量控制，不应被防刷误杀: %+v", r)
	}

	// 用户 102 再发起 3 次请求 -> 全站总计 5+3=8 触达平台全局日请求上限（8）
	m.RecordFunctionUsage(ctx, metaU2, 3, 5, 0, 1*1024*1024)
	if r := m.CheckAllowed(ctx, 102, 2, CheckKindFunction); r == nil || r.Code != "ANTI_ABUSE_GLOBAL:daily_requests" {
		t.Fatalf("全站达到全局每日请求上限应返回 ANTI_ABUSE_GLOBAL:daily_requests，实际=%+v", r)
	}

	// 校验平台今日全局实时统计准确
	stats := m.GetGlobalTodayStats(ctx)
	if stats.TotalRequests != 8 || stats.TotalEgressBytes != 4*1024*1024 || stats.TotalFnGBs != 15 {
		t.Fatalf("平台今日全局防刷统计不符: %+v", stats)
	}

	// 3. 验证单用户每日出网流量、算力 GBs 与数据读写量防刷纯函数
	const mb = int64(1024 * 1024)
	perUser := AntiAbuseLimits{MaxDailyEgressMB: 10, MaxDailyFnGBs: 50, MaxDailyDataOps: 300}
	if r := CheckAntiAbuseDaily(perUser, TodayUsageSnapshot{FnEgressBytes: 6 * mb, StaticEgressBytes: 4 * mb}, "USER", "单用户", CheckKindStaticRead); r == nil || r.Code != "ANTI_ABUSE_USER:daily_egress" {
		t.Fatalf("合计出网达到 10MB 应拦截: %+v", r)
	}
	if r := CheckAntiAbuseDaily(perUser, TodayUsageSnapshot{FnGBs: 50}, "USER", "单用户", CheckKindFunction); r == nil || r.Code != "ANTI_ABUSE_USER:daily_fn_gbs" {
		t.Fatalf("函数算力达到 50 GBs 应拦截: %+v", r)
	}
	if r := CheckAntiAbuseDaily(perUser, TodayUsageSnapshot{DBRU: 180, DBWU: 120}, "USER", "单用户", CheckKindDataWrite); r == nil || r.Code != "ANTI_ABUSE_USER:daily_data_ops" {
		t.Fatalf("数据读写 RU+WU 达到 300 应拦截: %+v", r)
	}

	// 4. 关闭防刷开关后立即放行
	ApplyAntiAbuseConfig(AntiAbuseConfig{Enabled: false})
	if r := m.CheckAllowed(ctx, 102, 2, CheckKindFunction); r != nil {
		t.Fatalf("关闭防刷保护开关后应全部放行: %+v", r)
	}
}
