package billing

import (
	"net/http"
	"testing"
	"time"

	"github.com/ayflying/fndeck/server/internal/model/entity"
)

func TestSubscriptionQuotaDeductionWithinAndOverQuota(t *testing.T) {
	const mb = int64(1024 * 1024)
	basicQuota := PlanQuota{
		QuotaMonthlyVCPUSec:            20000,
		QuotaMonthlyGBs:                10000,
		QuotaMonthlyInvocations:        150000,
		QuotaMonthlyFnEgressMB:         1024,
		QuotaDBStorageMB:               2048,
		QuotaDailyRU:                   50000,
		QuotaDailyWU:                   30000,
		QuotaDBCollections:             100,
		QuotaDBIndexes:                 400,
		QuotaCloudStorageMB:            8192,
		QuotaMonthlyStorageDownloadOps: 100000,
		QuotaMonthlyStorageUploadOps:   50000,
		QuotaMonthlyStorageEgressMB:    2048,
		QuotaStaticStorageMB:           8192,
		QuotaMonthlyStaticEgressMB:     2048,
	}

	// 1. 此前已用 18000 vCPUs、9000 GBs、140000 次调用、45000 RU
	rem := BuildRemainingAllowance(basicQuota, UsageMetrics{
		FnVCPUSec:          18000,
		FnGBs:              9000,
		FnInvocations:      140000,
		FnEgressBytes:      500 * mb,
		StorageUploadOps:   50000, // 已用完
		StorageDownloadOps: 10000,
		StorageEgressBytes: 1000 * mb,
		StaticEgressBytes:  1000 * mb,
	}, 45000, 29000)

	// 应用 A 消耗在剩余额度内 -> 应付费用必须为 0
	billA := ConsumeRemainingAllowance(&rem, UsageMetrics{
		FnVCPUSec:          1600,
		FnGBs:              800,
		FnInvocations:      5000,
		FnEgressBytes:      200 * mb,
		DBStorageBytes:     1024 * mb,
		DBRU:               4000,
		DBWU:               500,
		StorageBytes:       2048 * mb,
		StorageDownloadOps: 1000,
		StorageEgressBytes: 100 * mb,
		StaticBytes:        1024 * mb,
		StaticEgressBytes:  100 * mb,
	})
	costA := CalculateHourlyCost(billA, DefaultConfig(), 1.0)
	if costA.CostTotalMicro != 0 {
		t.Fatalf("套餐剩余额度内应免费抵扣（0微元），实际=%+v billable=%+v", costA, billA)
	}

	// 应用 B 触发部分超额：剩余 vCPUs=400，GBs=200，调用=5000，RU=1000，上传=0 -> 仅超额部分计费
	billB := ConsumeRemainingAllowance(&rem, UsageMetrics{
		FnVCPUSec:        2400,  // 超 2000 vCPUs
		FnGBs:            1200,  // 超 1000 GBs
		FnInvocations:    15000, // 超 10000 次
		DBRU:             11000, // 超 10000 RU
		StorageUploadOps: 10000, // 超 10000 次
	})
	if billB.FnVCPUSec != 2000 || billB.FnGBs != 1000 || billB.FnInvocations != 10000 || billB.DBRU != 10000 || billB.StorageUploadOps != 10000 {
		t.Fatalf("超额部分计算不准确: %+v", billB)
	}
	costB := CalculateHourlyCost(billB, DefaultConfig(), 1.0)
	// 2000 vCPUs (96000) + 1000 GBs (16000) + 1万次 (13300) = 125300; 1万RU (15000) + 1万上传 (10000) = 25000
	if costB.CostFnMicro != 125300 || costB.CostDBMicro != 25000 {
		t.Fatalf("超额按量计费结果不符: %+v", costB)
	}
}

func TestSubscriptionOveragePaygSwitch(t *testing.T) {
	const mb = int64(1024 * 1024)
	quota := PlanQuota{
		QuotaMonthlyInvocations:        15000,
		QuotaDailyRU:                   500,
		QuotaCloudStorageMB:            5120,
		QuotaMonthlyStorageDownloadOps: 2000,
		QuotaMonthlyStaticEgressMB:     1024,
	}
	today := TodayUsageSnapshot{DBRU: 500}
	period := MonthUsageSnapshot{
		FnInvocations:      15000,
		StorageBytes:       5100 * mb,
		StorageDownloadOps: 2000,
		StaticEgressBytes:  1024 * mb,
	}

	// 开启超额转按量 -> 不拦截，放行按量计费
	if r := CheckSubscriptionOverageRule("免费版", true, quota, today, period, CheckKindFunction, 0); r != nil {
		t.Fatalf("开启超额转按量时不应拦截函数请求: %+v", r)
	}

	// 关闭超额转按量 -> 各项超额均准确返回 429
	if r := CheckSubscriptionOverageRule("免费版", false, quota, today, period, CheckKindFunction, 0); r == nil || r.HTTPStatus != http.StatusTooManyRequests || r.Code != "PLAN_QUOTA_EXCEEDED:fn_invocations" {
		t.Fatalf("关闭超额转按量时超函数调用应 429: %+v", r)
	}
	// 单独验证 CPU vCPUs 超额拦截（即便调用次数和内存 GBs 均未超）
	vcpuQuota := PlanQuota{QuotaMonthlyVCPUSec: 2000, QuotaMonthlyGBs: 1000}
	if r := CheckSubscriptionOverageRule("免费版", false, vcpuQuota, today, MonthUsageSnapshot{FnVCPUSec: 2000, FnGBs: 100}, CheckKindFunction, 0); r == nil || r.Code != "PLAN_QUOTA_EXCEEDED:fn_vcpu_sec" {
		t.Fatalf("关闭超额转按量时超 CPU 算力应返回 PLAN_QUOTA_EXCEEDED:fn_vcpu_sec: %+v", r)
	}
	if r := CheckSubscriptionOverageRule("免费版", false, quota, today, period, CheckKindDataRead, 0); r == nil || r.Code != "PLAN_QUOTA_EXCEEDED:db_ru" {
		t.Fatalf("关闭超额转按量时超每日 RU 应 429: %+v", r)
	}
	if r := CheckSubscriptionOverageRule("免费版", false, quota, today, period, CheckKindStorageUpload, 30*mb); r == nil || r.Code != "PLAN_QUOTA_EXCEEDED:cloud_storage" {
		t.Fatalf("关闭超额转按量时云存储写入超容应 429: %+v", r)
	}
	if r := CheckSubscriptionOverageRule("免费版", false, quota, today, period, CheckKindStorageDownload, 0); r == nil || r.Code != "PLAN_QUOTA_EXCEEDED:storage_download_ops" {
		t.Fatalf("关闭超额转按量时云存储下载次数超额应 429: %+v", r)
	}
	if r := CheckSubscriptionOverageRule("免费版", false, quota, today, period, CheckKindStaticRead, 0); r == nil || r.Code != "PLAN_QUOTA_EXCEEDED:static_egress" {
		t.Fatalf("关闭超额转按量时静态托管流量超额应 429: %+v", r)
	}
}

func TestDefaultAntiAbuseLimitMatchesHighestPlan(t *testing.T) {
	ceiling := HighestPlanCeiling{
		PlanCode: "flagship",
		PlanName: "旗舰版",
		Quota:    DefaultHighestPlanQuota(),
	}

	// 1. 未配置自定义防刷上限时，默认全量对齐最高套餐（旗舰版）十四项配额
	effDefault := MergeLimitRuleWithCeiling(nil, ceiling.Quota)
	if !effDefault.Enabled ||
		effDefault.MaxMonthlyInvocations != ceiling.Quota.QuotaMonthlyInvocations ||
		effDefault.MaxMonthlyGbs != ceiling.Quota.QuotaMonthlyGBs ||
		effDefault.MaxDailyRu != ceiling.Quota.QuotaDailyRU ||
		effDefault.MaxCloudStorageMb != ceiling.Quota.QuotaCloudStorageMB ||
		effDefault.MaxStaticStorageMb != ceiling.Quota.QuotaStaticStorageMB {
		t.Fatalf("默认防刷上限应与最高套餐完全一致: got=%+v want=%+v", effDefault, ceiling.Quota)
	}
	if r := CheckFullRule(effDefault, TodayUsageSnapshot{}, MonthUsageSnapshot{FnInvocations: ceiling.Quota.QuotaMonthlyInvocations}, CheckKindFunction); r == nil || r.HTTPStatus != http.StatusTooManyRequests {
		t.Fatalf("达到最高套餐默认防刷上限应返回 429: %+v", r)
	}

	// 2. 自定义更严格阈值优先生效，填 0 或高于最高套餐的维度自动回落至最高套餐上限
	custom := &entity.BillingDailyLimits{
		Enabled:               true,
		MaxMonthlyInvocations: 1000,                             // 更严格 -> 保留 1000
		MaxDailyRu:            0,                                // 未填 -> 沿用最高套餐 5,000,000
		MaxCloudStorageMb:     ceiling.Quota.QuotaCloudStorageMB + 9999, // 超高 -> 钳制到最高套餐
	}
	effMerged := MergeLimitRuleWithCeiling(custom, ceiling.Quota)
	if effMerged.MaxMonthlyInvocations != 1000 ||
		effMerged.MaxDailyRu != ceiling.Quota.QuotaDailyRU ||
		effMerged.MaxCloudStorageMb != ceiling.Quota.QuotaCloudStorageMB {
		t.Fatalf("合并自定义与最高套餐防刷上限不符: %+v", effMerged)
	}

	// 3. 保存防刷上限校验：填 0 或小于等于最高套餐通过，超过最高套餐拒绝
	if err := ValidateLimitInputAgainstCeiling(SaveLimitInput{
		MaxMonthlyInvocations: ceiling.Quota.QuotaMonthlyInvocations,
		MaxDailyRU:            0,
	}, ceiling); err != nil {
		t.Fatalf("不超过最高套餐的防刷配置应通过校验: %v", err)
	}
	if err := ValidateLimitInputAgainstCeiling(SaveLimitInput{
		MaxMonthlyInvocations: ceiling.Quota.QuotaMonthlyInvocations + 1,
	}, ceiling); err == nil {
		t.Fatalf("超过最高套餐的防刷配置应被拒绝")
	}
}

func TestPlanUpgradeAndDowngradeSettlement(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 30) // 30 天周期
	halfway := start.AddDate(0, 0, 15)
	late := start.AddDate(0, 0, 25) // 剩余 5 天（1/6 周期）

	// 1. 免费版（0元）升级标准版（19元）：残值 0，实付 19 元，退费 0
	res, charge, refund := CalcPlanChangeSettlement(0, start, end, halfway, 19_000_000)
	if res != 0 || charge != 19_000_000 || refund != 0 {
		t.Fatalf("免费版升级结算不符: residual=%d charge=%d refund=%d", res, charge, refund)
	}

	// 2. 基础版（6元）用过半周期（残值 3元）升级专业版（39元）：实付 36 元，退费 0
	res, charge, refund = CalcPlanChangeSettlement(6_000_000, start, end, halfway, 39_000_000)
	if res != 3_000_000 || charge != 36_000_000 || refund != 0 {
		t.Fatalf("付费版升级抵扣不符: residual=%d charge=%d refund=%d", res, charge, refund)
	}

	// 3. 专业版（39元）刚过半周期（残值 19.5元）直接降级基础版（6元）：实付 0，退费 13.5 元
	res, charge, refund = CalcPlanChangeSettlement(39_000_000, start, end, halfway, 6_000_000)
	if res != 19_500_000 || charge != 0 || refund != 13_500_000 {
		t.Fatalf("高档降级退差额不符: residual=%d charge=%d refund=%d", res, charge, refund)
	}

	// 4. 专业版（30元）仅剩 5 天（残值 5元）降级标准版（19元，开启新30天）：实付 14 元，退费 0
	res, charge, refund = CalcPlanChangeSettlement(30_000_000, start, end, late, 19_000_000)
	if res != 5_000_000 || charge != 14_000_000 || refund != 0 {
		t.Fatalf("临期降级重开周期差额不符: residual=%d charge=%d refund=%d", res, charge, refund)
	}

	// 5. 付费版（39元）过半周期直接降级免费版（0元）：实付 0，退还全部残值 19.5 元
	res, charge, refund = CalcPlanChangeSettlement(39_000_000, start, end, halfway, 0)
	if res != 19_500_000 || charge != 0 || refund != 19_500_000 {
		t.Fatalf("付费版直接降级免费版结算不符: residual=%d charge=%d refund=%d", res, charge, refund)
	}
}
