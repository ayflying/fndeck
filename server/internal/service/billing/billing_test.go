package billing

import (
	"context"
	"testing"
	"time"

	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

func TestCalculateHourlyCostPrecisionAndMultiplier(t *testing.T) {
	cfg := DefaultConfig()
	usage := UsageMetrics{
		FnInvocations:  10000,                   // 1 万次 -> 0.0133 元 = 13300 微元
		FnVCPUSec:      2000,                    // 2000 vCPUs -> 0.0960 元 = 96000 微元
		FnIdleVCPUSec:  200,                     // 200 vCPUs -> 0.0010 元 = 1000 微元
		FnGBs:          1000,                    // 1000 GBs -> 0.0160 元 = 16000 微元
		FnIdleGBs:      100,                     // 100 GBs -> 0.0002 元 = 200 微元
		FnEgressBytes:  1024 * 1024 * 1024,      // 1 GB -> 0.80 元 = 800000 微元
		DBStorageBytes: 24 * 1024 * 1024 * 1024, // 24 GB * 1小时 = 1 GB·天 -> 0.07 元 = 70000 微元
		DBRU:           10000,                   // 1 万 RU -> 0.015 元 = 15000 微元
		DBWU:           10000,                   // 1 万 WU -> 0.05 元 = 50000 微元
	}

	cost := CalculateHourlyCost(usage, cfg, 1.0)
	wantFn := int64(13300 + 96000 + 1000 + 16000 + 200 + 800000) // 926500
	wantDB := int64(70000 + 15000 + 50000)                       // 135000
	if cost.CostFnMicro != wantFn {
		t.Fatalf("云函数微元费用不符: got=%d want=%d", cost.CostFnMicro, wantFn)
	}
	if cost.CostDBMicro != wantDB {
		t.Fatalf("数据层微元费用不符: got=%d want=%d", cost.CostDBMicro, wantDB)
	}
	if cost.CostTotalMicro != wantFn+wantDB {
		t.Fatalf("总费用不符: got=%d want=%d", cost.CostTotalMicro, wantFn+wantDB)
	}

	// 免费节点池倍率 0.0 仅免除云函数部分，数据层按统一单价计费
	freePoolCost := CalculateHourlyCost(usage, cfg, 0.0)
	if freePoolCost.CostFnMicro != 0 || freePoolCost.CostDBMicro != wantDB {
		t.Fatalf("免费节点池倍率计算异常: %+v", freePoolCost)
	}

	// 可选每小时最低保底 GBs（默认 0 不生效，开启 90 后低用量按 90 GBs 计收）
	cfg.MinHourlyGBs = 90
	tinyUsage := UsageMetrics{FnInvocations: 1, FnVCPUSec: 0.5, FnGBs: 0.25}
	minCost := CalculateHourlyCost(tinyUsage, cfg, 1.0)
	// 0.5*48(24) + 90*16(1440) + 1/10000*13300(1.33) = 1465 微元
	if minCost.CostFnMicro < 1460 {
		t.Fatalf("开启 min_hourly_gbs=90 后费用应不低于 1460 微元，got=%d", minCost.CostFnMicro)
	}
}

func TestUnmarshalConfigWithLegacyMigration(t *testing.T) {
	// 1. 升级前的旧单维度配置（无 fn_vcpu_sec_price_yuan 字段，且内存单价为旧综合价 0.000110592）
	legacyJSON := `{"enabled":true,"enforce_mode":"enforce","fn_gbs_price_yuan":0.000110592,"fn_idle_gbs_price_yuan":0.000011,"fn_invoc_price_per_10k_yuan":0.02}`
	cfg, err := UnmarshalConfigWithMigration([]byte(legacyJSON))
	if err != nil {
		t.Fatalf("迁移反序列化失败: %v", err)
	}
	def := DefaultConfig()
	if cfg.FnVCPUSecPriceYuan != def.FnVCPUSecPriceYuan || cfg.FnGBsPriceYuan != def.FnGBsPriceYuan || cfg.FnIdleGBsPriceYuan != def.FnIdleGBsPriceYuan {
		t.Fatalf("旧默认合并单价应平滑切换为双维度默认单价: got=%+v", cfg)
	}
	if cfg.EnforceMode != EnforceModeEnforce || cfg.FnInvocPricePer10kYuan != 0.02 {
		t.Fatalf("用户自定义的其它字段不应被覆盖: got=%+v", cfg)
	}

	// 2. 新版配置显式保存（即使设为 0 免费）必须完全保留
	v2JSON := `{"enabled":true,"fn_vcpu_sec_price_yuan":0,"fn_gbs_price_yuan":0.000110592}`
	cfgV2, err := UnmarshalConfigWithMigration([]byte(v2JSON))
	if err != nil {
		t.Fatalf("新版配置反序列化失败: %v", err)
	}
	if cfgV2.FnVCPUSecPriceYuan != 0 || cfgV2.FnGBsPriceYuan != 0.000110592 {
		t.Fatalf("新版显式保存的单价不应被迁移改写: got=%+v", cfgV2)
	}
}

func TestCalcRUWUAndSQLClassification(t *testing.T) {
	if got := CalcReadUnits(0); got != 1 {
		t.Fatalf("0 字节读至少计 1 RU，got=%d", got)
	}
	if got := CalcReadUnits(7800); got != 2 { // 7.6KB -> ceil(7.6/4)=2
		t.Fatalf("7800 字节读应计 2 RU，got=%d", got)
	}
	if got := CalcWriteUnits(1843); got != 2 { // 1.8KB -> ceil(1.8/1)=2
		t.Fatalf("1843 字节写应计 2 WU，got=%d", got)
	}

	if !IsReadOnlySQL([]byte(`{"sql":"  -- comment\n SELECT id FROM todos"}`)) {
		t.Fatal("带注释的 SELECT 应识别为只读 SQL")
	}
	if IsReadOnlySQL([]byte(`{"sql":"INSERT INTO todos(name) VALUES ($1)"}`)) {
		t.Fatal("INSERT 不应识别为只读 SQL")
	}
}

func TestMeterMemoryAccumulationAndDailyLimits(t *testing.T) {
	// 强制隔离为无 Redis 内存降级模式，避免 CI 注入 FNDECK_REDIS_URL 时走远端分支
	t.Setenv("FNDECK_REDIS_URL", "")
	t.Setenv("FNDECK_REDIS_ADDRS", "")
	redisclient.Reset()
	t.Cleanup(redisclient.Reset)

	ctx := context.Background()
	m := NewMeter()
	meta := &AppOwnerMeta{
		AppID:       101,
		WorkspaceID: 10,
		OwnerUserID: 7,
		PoolID:      2,
		MemoryMB:    256,
	}
	now := time.Now()
	m.recordDeltaMemory(formatHourKey(now), formatDayKey(now), meta, UsageMetrics{
		FnInvocations: 5,
		FnGBs:         2.5,
		FnEgressBytes: 2 * 1024 * 1024,
		DBRU:          10,
		DBWU:          4,
	})
	m.SetAppStorageBytes(101, 12*1024*1024)

	snap := m.SnapshotHourUsages(ctx, now)
	if len(snap) != 1 || snap[0].FnInvocations != 5 || snap[0].DBRU != 10 {
		t.Fatalf("小时内存快照异常: %+v", snap)
	}
	today := m.GetTodayUsage(ctx, 7, 101)
	if today.FnInvocations != 5 || today.DBWU != 4 || today.DBStorageBytes != 12*1024*1024 {
		t.Fatalf("今日用量汇总异常: %+v", today)
	}

	// 验证独立维度熔断：超 RU 仅拦截读操作，不拦截写操作和云函数
	rule := &entity.BillingDailyLimits{
		Enabled:             true,
		MaxDailyInvocations: 10,
		MaxDailyRu:          10,
		MaxDailyWu:          10,
		MaxStorageMb:        10,
	}
	if r := CheckDailyRule(rule, today, CheckKindFunction); r != nil {
		t.Fatalf("未超调用上限不应拦截云函数: %+v", r)
	}
	if r := CheckDailyRule(rule, today, CheckKindDataRead); r == nil || r.Code != "DAILY_LIMIT_EXCEEDED:db_ru" {
		t.Fatalf("达到 RU 上限应拦截数据读操作: %+v", r)
	}
	if r := CheckDailyRule(rule, today, CheckKindDataWrite); r == nil || r.Code != "STORAGE_LIMIT_EXCEEDED:db_storage" {
		t.Fatalf("超出存储容量上限应拦截数据写操作: %+v", r)
	}
}

func TestSplitStorageAndStaticMetering(t *testing.T) {
	t.Setenv("FNDECK_REDIS_URL", "")
	t.Setenv("FNDECK_REDIS_ADDRS", "")
	redisclient.Reset()
	t.Cleanup(redisclient.Reset)

	ctx := context.Background()
	m := NewMeter()
	meta := &AppOwnerMeta{
		AppID:       202,
		WorkspaceID: 10,
		OwnerUserID: 7,
		PoolID:      2,
		MemoryMB:    256,
	}
	now := time.Now()
	m.recordDeltaMemory(formatHourKey(now), formatDayKey(now), meta, UsageMetrics{
		FnInvocations:      2,
		FnGBs:              0.5,
		FnEgressBytes:      1024,
		StorageUploadOps:   3,
		StorageDownloadOps: 5,
		StorageEgressBytes: 2048,
		StaticRequests:     8,
		StaticEgressBytes:  4096,
	})
	m.SetAppCapacity(202, AppCapacitySnapshot{
		DBBytes:      1000,
		StorageBytes: 2000,
		StaticBytes:  3000,
	})

	snap := m.SnapshotHourUsages(ctx, now)
	if len(snap) != 1 {
		t.Fatalf("期望 1 条小时快照，got=%d", len(snap))
	}
	u := snap[0]
	if u.FnInvocations != 2 || u.StorageUploadOps != 3 || u.StorageDownloadOps != 5 || u.StorageEgressBytes != 2048 || u.StaticRequests != 8 || u.StaticEgressBytes != 4096 {
		t.Fatalf("分域计量数据异常: %+v", u)
	}

	capSnap := m.GetAppCapacity(202)
	if capSnap.DBBytes != 1000 || capSnap.StorageBytes != 2000 || capSnap.StaticBytes != 3000 || m.GetAppStorageBytes(202) != 6000 {
		t.Fatalf("分域存储容量缓存异常: cap=%+v total=%d", capSnap, m.GetAppStorageBytes(202))
	}

	// 验证总出网流量（云函数 + 云存储 + 静态托管）受每日出网上限统一保护
	today := m.GetTodayUsage(ctx, 7, 202)
	if today.StorageUploadOps != 3 || today.StaticRequests != 8 {
		t.Fatalf("今日分域用量异常: %+v", today)
	}
	egressRule := &entity.BillingDailyLimits{
		Enabled:          true,
		MaxDailyEgressMb: 1,
	}
	today.StaticEgressBytes = 2 * 1024 * 1024
	if r := CheckDailyRule(egressRule, today, CheckKindFunction); r == nil || r.Code != "DAILY_LIMIT_EXCEEDED:fn_egress" {
		t.Fatalf("静态出网超每日上限时应触发限流拦截: %+v", r)
	}
}

func TestStorageAndStaticPricingAndFullLimits(t *testing.T) {
	cfg := DefaultConfig()
	// 验证云存储与前端网页托管独立单价（与标准单价表精确一致）
	usage := UsageMetrics{
		StorageBytes:       24 * 1024 * 1024 * 1024, // 1 GB·天 -> 0.0043 元 = 4300 微元
		StorageDownloadOps: 10000,                   // 1 万次 -> 0.01 元 = 10000 微元
		StorageUploadOps:   10000,                   // 1 万次 -> 0.01 元 = 10000 微元
		StorageEgressBytes: 1024 * 1024 * 1024,      // 1 GB -> 0.18 元 = 180000 微元
		StaticBytes:        24 * 1024 * 1024 * 1024, // 1 GB·天 -> 0.0043 元 = 4300 微元
		StaticEgressBytes:  1024 * 1024 * 1024,      // 1 GB -> 0.18 元 = 180000 微元
	}
	cost := CalculateHourlyCost(usage, cfg, 1.0)
	wantDB := int64(4300 + 10000 + 10000 + 180000 + 4300 + 180000) // 388600
	if cost.CostFnMicro != 0 || cost.CostDBMicro != wantDB || cost.CostTotalMicro != wantDB {
		t.Fatalf("云存储与前端托管按量计价异常: got=%+v wantDB=%d", cost, wantDB)
	}

	// 验证基础版全套十四项防刷限额规则
	basicRule := &entity.BillingDailyLimits{
		Enabled:                      true,
		MaxMonthlyGbs:                10000,
		MaxMonthlyInvocations:        150000,
		MaxMonthlyFnEgressMb:         1024,
		MaxDbStorageMb:               2048,
		MaxDailyRu:                   50000,
		MaxDailyWu:                   30000,
		MaxDbCollections:             100,
		MaxDbIndexes:                 400,
		MaxCloudStorageMb:            8192,
		MaxMonthlyStorageDownloadOps: 100000,
		MaxMonthlyStorageUploadOps:   50000,
		MaxMonthlyStorageEgressMb:    2048,
		MaxStaticStorageMb:           8192,
		MaxMonthlyStaticEgressMb:     2048,
	}
	today := TodayUsageSnapshot{DBRU: 100, DBWU: 100}
	month := MonthUsageSnapshot{
		FnInvocations:      150000,
		StorageUploadOps:   50000,
		StorageDownloadOps: 100000,
		StaticEgressBytes:  2048 * 1024 * 1024,
		DBStorageBytes:     2048 * 1024 * 1024,
	}
	if r := CheckFullRule(basicRule, today, month, CheckKindFunction); r == nil || r.Code != "MONTHLY_LIMIT_EXCEEDED:fn_invocations" {
		t.Fatalf("超月度云函数调用次数应拦截: %+v", r)
	}
	if r := CheckFullRule(basicRule, today, month, CheckKindDataWrite); r == nil || r.Code != "STORAGE_LIMIT_EXCEEDED:db_storage" {
		t.Fatalf("超云数据库容量应拦截写操作: %+v", r)
	}
	if r := CheckFullRule(basicRule, today, month, CheckKindStorageUpload); r == nil || r.Code != "MONTHLY_LIMIT_EXCEEDED:storage_upload_ops" {
		t.Fatalf("超月度云存储上传次数应拦截: %+v", r)
	}
	if r := CheckFullRule(basicRule, today, month, CheckKindStorageDownload); r == nil || r.Code != "MONTHLY_LIMIT_EXCEEDED:storage_download_ops" {
		t.Fatalf("超月度云存储下载次数应拦截: %+v", r)
	}
	if r := CheckFullRule(basicRule, today, month, CheckKindStaticRead); r == nil || r.Code != "MONTHLY_LIMIT_EXCEEDED:static_egress" {
		t.Fatalf("超月度前端托管出网流量应拦截: %+v", r)
	}
	if r := checkRuleFull(basicRule, today, MonthUsageSnapshot{}, CheckKindStaticWrite, "测试", 9000*1024*1024); r == nil || r.Code != "STORAGE_LIMIT_EXCEEDED:static_storage" {
		t.Fatalf("单次静态站点体积超 8GB 上限应拦截: %+v", r)
	}
}
