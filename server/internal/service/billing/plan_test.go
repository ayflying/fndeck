package billing

import (
	"net/http"
	"testing"
)

func TestSubscriptionQuotaDeductionWithinAndOverQuota(t *testing.T) {
	const mb = int64(1024 * 1024)
	basicQuota := PlanQuota{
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

	// 1. 此前已用 9000 GBs、140000 次调用、45000 RU，本小时产生 2000 GBs、20000 次调用、8000 RU
	rem := BuildRemainingAllowance(basicQuota, UsageMetrics{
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

	// 应用 B 触发部分超额：剩余 GBs=200，调用=5000，RU=1000，上传=0 -> 仅超额部分计费
	billB := ConsumeRemainingAllowance(&rem, UsageMetrics{
		FnGBs:            1200, // 超 1000 GBs
		FnInvocations:    15000, // 超 10000 次
		DBRU:             11000, // 超 10000 RU
		StorageUploadOps: 10000, // 超 10000 次
	})
	if billB.FnGBs != 1000 || billB.FnInvocations != 10000 || billB.DBRU != 10000 || billB.StorageUploadOps != 10000 {
		t.Fatalf("超额部分计算不准确: %+v", billB)
	}
	costB := CalculateHourlyCost(billB, DefaultConfig(), 1.0)
	// 1000 GBs (110592) + 1万次 (13300) = 123892; 1万RU (15000) + 1万上传 (10000) = 25000
	if costB.CostFnMicro != 123892 || costB.CostDBMicro != 25000 {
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
