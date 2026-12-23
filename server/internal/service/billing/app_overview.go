package billing

import (
	"context"
	"fmt"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/datapool"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

// AppUsageLimits 描述当前应用生效的限额配置（默认与平台最高套餐一致，支持应用独立上限或继承账号全局上限）。
type AppUsageLimits struct {
	Scope                        string  `json:"scope"`                            // app / account / default_plan
	CeilingPlanName              string  `json:"ceiling_plan_name,omitempty"`      // 默认防刷基线所对齐的最高套餐名称
	Enabled                      bool    `json:"enabled"`                          // 生效规则是否启用
	MaxDailyGBs                  float64 `json:"max_daily_gbs"`                    // [兼容] 每日云函数资源上限（GBs，0 不限）
	MaxDailyInvocations          int64   `json:"max_daily_invocations"`            // [兼容] 每日云函数调用上限（0 不限）
	MaxDailyEgressMB             int64   `json:"max_daily_egress_mb"`              // [兼容] 每日合计出网流量上限（MB，0 不限）
	MaxDailyRU                   int64   `json:"max_daily_ru"`                     // 每日数据库读操作上限（RU，0 不限）
	MaxDailyWU                   int64   `json:"max_daily_wu"`                     // 每日数据库写操作上限（WU，0 不限）
	MaxStorageMB                 int64   `json:"max_storage_mb"`                   // [兼容] 总存储容量上限（MB，0 不限）
	MaxMonthlyGBs                float64 `json:"max_monthly_gbs"`                  // 每月云函数资源上限（GBs/月，0 不限）
	MaxMonthlyInvocations        int64   `json:"max_monthly_invocations"`          // 每月云函数调用次数上限（次/月，0 不限）
	MaxMonthlyFnEgressMB         int64   `json:"max_monthly_fn_egress_mb"`         // 每月云函数出网流量上限（MB/月，0 不限）
	MaxDBStorageMB               int64   `json:"max_db_storage_mb"`                // 云数据库容量上限（MB，0 不限）
	MaxDBCollections             int     `json:"max_db_collections"`               // 云数据库集合/表数量上限（个，0 不限）
	MaxDBIndexes                 int     `json:"max_db_indexes"`                   // 云数据库索引数量上限（个，0 不限）
	MaxCloudStorageMB            int64   `json:"max_cloud_storage_mb"`             // 云存储容量上限（MB，0 不限）
	MaxMonthlyStorageDownloadOps int64   `json:"max_monthly_storage_download_ops"` // 云存储每月下载操作次数上限（次/月，0 不限）
	MaxMonthlyStorageUploadOps   int64   `json:"max_monthly_storage_upload_ops"`   // 云存储每月上传操作次数上限（次/月，0 不限）
	MaxMonthlyStorageEgressMB    int64   `json:"max_monthly_storage_egress_mb"`    // 云存储每月出网流量上限（MB/月，0 不限）
	MaxStaticStorageMB           int64   `json:"max_static_storage_mb"`            // 前端网页托管容量上限（MB，0 不限）
	MaxMonthlyStaticEgressMB     int64   `json:"max_monthly_static_egress_mb"`     // 前端网页托管每月出网流量上限（MB/月，0 不限）
}

// AppUsageOverview 返回单个应用在详情首页展示的“资源概况”四栏实时与月度统计。
type AppUsageOverview struct {
	AppID       int64  `json:"app_id"`
	PeriodStart string `json:"period_start"` // 当前自然月起点：YYYY-MM-01 00:00:00
	PeriodEnd   string `json:"period_end"`   // 下月起点：YYYY-MM-01 00:00:00
	TodayDate   string `json:"today_date"`   // 今日日期：YYYY-MM-DD

	// 1. 云函数（本月累计 + 今日累计）
	FnMonthGBs          float64 `json:"fn_month_gbs"`
	FnMonthIdleGBs      float64 `json:"fn_month_idle_gbs"`
	FnMonthInvocations  int64   `json:"fn_month_invocations"`
	FnMonthEgressBytes  int64   `json:"fn_month_egress_bytes"`
	FnTodayGBs          float64 `json:"fn_today_gbs"`
	FnTodayInvocations  int64   `json:"fn_today_invocations"`
	FnTodayEgressBytes  int64   `json:"fn_today_egress_bytes"`

	// 2. 云数据库（实时当前容量 + 集合/表与索引数量 + 每日重置 RU/WU + 本月累计 RU/WU）
	DBStorageBytes     int64 `json:"db_storage_bytes"`
	DBCollectionsCount int   `json:"db_collections_count"`
	DBIndexesCount     int   `json:"db_indexes_count"`
	DBTodayRU          int64 `json:"db_today_ru"`
	DBTodayWU          int64 `json:"db_today_wu"`
	DBMonthRU          int64 `json:"db_month_ru"`
	DBMonthWU          int64 `json:"db_month_wu"`

	// 3. 内置云存储（实时当前容量与文件数 + 本月上传/下载请求与出网流量）
	StorageBytes             int64 `json:"storage_bytes"`
	StorageFileCount         int   `json:"storage_file_count"`
	StorageMonthUploadOps    int64 `json:"storage_month_upload_ops"`
	StorageMonthDownloadOps  int64 `json:"storage_month_download_ops"`
	StorageMonthEgressBytes  int64 `json:"storage_month_egress_bytes"`

	// 4. 前端网页托管（实时生效容量与文件数 + 本月请求与出网流量）
	StaticBytes            int64 `json:"static_bytes"`
	StaticFileCount        int   `json:"static_file_count"`
	StaticMonthRequests    int64 `json:"static_month_requests"`
	StaticMonthEgressBytes int64 `json:"static_month_egress_bytes"`

	// 汇总消费、生效套餐与防刷限额
	MonthCostMicro int64            `json:"month_cost_micro"`
	BillingEnabled bool             `json:"billing_enabled"`
	Limits         AppUsageLimits   `json:"limits"`
	ActivePlan     *ActivePlanBrief `json:"active_plan,omitempty"`
}

// GetAppUsageOverview 聚合指定应用当前自然月的已结算账单 + 当前小时实时增量 + 今日日桶 + 实时分域存储容量与生效限额。
func (s *Service) GetAppUsageOverview(ctx context.Context, appRec *entity.Apps, ownerUserID int64) (*AppUsageOverview, error) {
	if appRec == nil || appRec.Id <= 0 {
		return nil, gerror.New("无效的应用记录")
	}

	now := time.Now()
	periodStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	periodEnd := periodStart.AddDate(0, 1, 0)
	curHourBucket := now.Truncate(time.Hour)
	curHourUTC := curHourBucket.UTC()

	cfg := CurrentConfig()
	res := &AppUsageOverview{
		AppID:          appRec.Id,
		PeriodStart:    periodStart.Format("2006-01-02 15:04:05"),
		PeriodEnd:      periodEnd.Format("2006-01-02 15:04:05"),
		TodayDate:      now.Format("2006-01-02"),
		BillingEnabled: cfg.Enabled,
		Limits:         AppUsageLimits{Scope: "none"},
	}

	// 1. 汇总本月已出账小时明细（billing_usage_hourly）
	cols := dao.BillingUsageHourly.Columns()
	var rows []*entity.BillingUsageHourly
	if err := dao.BillingUsageHourly.Ctx(ctx).
		Where(do.BillingUsageHourly{AppId: appRec.Id}).
		WhereGTE(cols.HourBucket, periodStart).
		WhereLT(cols.HourBucket, periodEnd).
		Scan(&rows); err != nil {
		return nil, gerror.Wrap(err, "查询应用本月用量明细失败")
	}

	currentHourSettled := false
	for _, r := range rows {
		res.FnMonthGBs += r.FnGbs
		res.FnMonthIdleGBs += r.FnIdleGbs
		res.FnMonthInvocations += r.FnInvocations
		res.FnMonthEgressBytes += r.FnEgressBytes
		res.DBMonthRU += r.DbRu
		res.DBMonthWU += r.DbWu
		res.StorageMonthUploadOps += r.StorageUploadOps
		res.StorageMonthDownloadOps += r.StorageDownloadOps
		res.StorageMonthEgressBytes += r.StorageEgressBytes
		res.StaticMonthRequests += r.StaticRequests
		res.StaticMonthEgressBytes += r.StaticEgressBytes
		res.MonthCostMicro += r.CostTotalMicro
		if r.HourBucket != nil && r.HourBucket.Time.UTC().Truncate(time.Hour).Equal(curHourUTC) {
			currentHourSettled = true
		}
	}

	// 2. 合并当前未结算小时的实时增量，保证刚产生的请求刷新立即可见且不与已结算小时重复叠加
	liveCap, storageFileCnt, staticFileCnt := s.sampleSingleAppCapacityLive(ctx, appRec)
	res.DBStorageBytes = liveCap.DBBytes
	res.DBCollectionsCount, res.DBIndexesCount = CountAppDBObjects(ctx, appRec)
	res.StorageBytes = liveCap.StorageBytes
	res.StorageFileCount = storageFileCnt
	res.StaticBytes = liveCap.StaticBytes
	res.StaticFileCount = staticFileCnt

	if !currentHourSettled {
		for _, item := range s.meter.SnapshotHourUsages(ctx, curHourBucket) {
			if item.AppID != appRec.Id {
				continue
			}
			res.FnMonthGBs += item.FnGBs
			res.FnMonthIdleGBs += item.FnIdleGBs
			res.FnMonthInvocations += item.FnInvocations
			res.FnMonthEgressBytes += item.FnEgressBytes
			res.DBMonthRU += item.DBRU
			res.DBMonthWU += item.DBWU
			res.StorageMonthUploadOps += item.StorageUploadOps
			res.StorageMonthDownloadOps += item.StorageDownloadOps
			res.StorageMonthEgressBytes += item.StorageEgressBytes
			res.StaticMonthRequests += item.StaticRequests
			res.StaticMonthEgressBytes += item.StaticEgressBytes

			if cfg.Enabled {
				u := item.UsageMetrics
				u.DBStorageBytes = liveCap.DBBytes
				u.StorageBytes = liveCap.StorageBytes
				u.StaticBytes = liveCap.StaticBytes
				allowance := s.loadAppAllowanceForHour(ctx, appRec.Id, curHourBucket)
				billable := ConsumeRemainingAllowance(allowance, u)
				mult := cfg.PoolMultiplier(fmt.Sprintf("%d", appRec.PoolId))
				res.MonthCostMicro += CalculateHourlyCost(billable, cfg, mult).CostTotalMicro
			}
			break
		}
	}

	// 3. 读取今日实时用量（每日零点自动重置：RU / WU 以及今日函数/出网进度）
	today := s.meter.GetTodayUsage(ctx, ownerUserID, appRec.Id)
	res.FnTodayGBs = today.FnGBs
	res.FnTodayInvocations = today.FnInvocations
	res.FnTodayEgressBytes = today.FnEgressBytes + today.StorageEgressBytes + today.StaticEgressBytes
	res.DBTodayRU = today.DBRU
	res.DBTodayWU = today.DBWU

	// 4. 读取当前应用生效的独立包月套餐及限额：
	// - 关闭「超额转按量」时，资源限额直接展示当前生效套餐自身配额（用完即拦截）；
	// - 开启「超额转按量」时，套餐用超后自动按量续费，展示生效的防刷兜底上限（默认与最高套餐一致）。
	res.ActivePlan = s.GetAppActivePlanBrief(ctx, appRec.Id)
	activeSub, _ := s.loadAndEnsureAppActiveSub(ctx, appRec.Id)
	if activeSub != nil && !activeSub.OveragePayg {
		planQuota := parseQuotaSnapshot(activeSub.QuotaSnapshotJson)
		res.Limits = toAppUsageLimits("plan", LimitRuleFromPlanQuota(planQuota))
		res.Limits.CeilingPlanName = activeSub.PlanName
	} else {
		ceiling := s.GetHighestPlanCeiling(ctx)
		res.Limits = toAppUsageLimits("default_plan", LimitRuleFromPlanQuota(ceiling.Quota))
		res.Limits.CeilingPlanName = ceiling.PlanName
		if ownerUserID > 0 {
			var appRule *entity.BillingDailyLimits
			_ = dao.BillingDailyLimits.Ctx(ctx).Where(do.BillingDailyLimits{
				UserId: ownerUserID,
				AppId:  appRec.Id,
			}).Scan(&appRule)

			if appRule != nil && appRule.Enabled && hasAnyLimitValue(appRule) {
				res.Limits = toAppUsageLimits("app", MergeLimitRuleWithCeiling(appRule, ceiling.Quota))
				res.Limits.CeilingPlanName = ceiling.PlanName
			} else {
				var globalRule *entity.BillingDailyLimits
				_ = dao.BillingDailyLimits.Ctx(ctx).Where(do.BillingDailyLimits{
					UserId: ownerUserID,
					AppId:  0,
				}).Scan(&globalRule)
				if globalRule != nil && globalRule.Enabled && hasAnyLimitValue(globalRule) {
					res.Limits = toAppUsageLimits("account", MergeLimitRuleWithCeiling(globalRule, ceiling.Quota))
					res.Limits.CeilingPlanName = ceiling.PlanName
				}
			}
		}
	}

	return res, nil
}

// sampleSingleAppCapacityLive 仅针对单个应用做轻量实时存储容量采样（避免扫全平台应用），并同步回写缓存。
func (s *Service) sampleSingleAppCapacityLive(ctx context.Context, appRec *entity.Apps) (AppCapacitySnapshot, int, int) {
	var (
		capSnap        AppCapacitySnapshot
		storageFileCnt int
		staticFileCnt  int
	)

	type aggRow struct {
		Cnt   int   `json:"cnt"`
		Bytes int64 `json:"bytes"`
	}

	// 1. 集合文档占用
	var colRow aggRow
	if err := g.DB().Ctx(ctx).Raw(
		"SELECT COUNT(*) AS cnt, COALESCE(SUM(pg_column_size(doc) + 64), 0) AS bytes FROM app_collection_items WHERE app_id = ?",
		appRec.Id,
	).Scan(&colRow); err == nil && colRow.Bytes > 0 {
		capSnap.DBBytes += colRow.Bytes
	}

	// 2. KV 占用（Redis 数据池/系统 Redis 优先，无 Redis 时查 PG app_kv）
	if rdb := datapool.ResolveRedisClientForApp(ctx, appRec.Id); rdb != nil {
		capSnap.DBBytes += sampleAppRedisKVBytes(ctx, appRec.Id, rdb)
	} else if sysRDB := redisclient.Default(); sysRDB != nil {
		capSnap.DBBytes += sampleAppRedisKVBytes(ctx, appRec.Id, sysRDB)
	} else {
		var kvRow aggRow
		if err := g.DB().Ctx(ctx).Raw(
			"SELECT COUNT(*) AS cnt, COALESCE(SUM(pg_column_size(kv_value) + length(kv_key) + 32), 0) AS bytes FROM app_kv WHERE app_id = ? AND (expires_at IS NULL OR expires_at > NOW())",
			appRec.Id,
		).Scan(&kvRow); err == nil && kvRow.Bytes > 0 {
			capSnap.DBBytes += kvRow.Bytes
		}
	}

	// 3. 独立 PostgreSQL Schema 磁盘体积
	capSnap.DBBytes += sampleAppPGSchemaBytes(ctx, appRec)

	// 4. 应用云存储（app_files）
	var fileRow aggRow
	if err := g.DB().Ctx(ctx).Raw(
		"SELECT COUNT(*) AS cnt, COALESCE(SUM(size_bytes), 0) AS bytes FROM app_files WHERE app_id = ? AND deleted_at IS NULL",
		appRec.Id,
	).Scan(&fileRow); err == nil {
		storageFileCnt = fileRow.Cnt
		if fileRow.Bytes > 0 {
			capSnap.StorageBytes = fileRow.Bytes
		}
	}

	// 5. 生效前端静态托管（app_static_sites）
	var staticRow struct {
		FileCount  int   `json:"file_count"`
		TotalBytes int64 `json:"total_bytes"`
	}
	if err := g.DB().Ctx(ctx).Raw(
		"SELECT COALESCE(SUM(file_count), 0) AS file_count, COALESCE(SUM(total_bytes), 0) AS total_bytes FROM app_static_sites WHERE app_id = ? AND is_active = TRUE",
		appRec.Id,
	).Scan(&staticRow); err == nil {
		staticFileCnt = staticRow.FileCount
		if staticRow.TotalBytes > 0 {
			capSnap.StaticBytes = staticRow.TotalBytes
		}
	}

	s.meter.SetAppCapacity(appRec.Id, capSnap)
	return capSnap, storageFileCnt, staticFileCnt
}

func hasAnyLimitValue(r *entity.BillingDailyLimits) bool {
	if r == nil {
		return false
	}
	return r.MaxDailyGbs > 0 || r.MaxDailyInvocations > 0 || r.MaxDailyEgressMb > 0 ||
		r.MaxDailyRu > 0 || r.MaxDailyWu > 0 || r.MaxStorageMb > 0 ||
		r.MaxMonthlyGbs > 0 || r.MaxMonthlyInvocations > 0 || r.MaxMonthlyFnEgressMb > 0 ||
		r.MaxDbStorageMb > 0 || r.MaxDbCollections > 0 || r.MaxDbIndexes > 0 ||
		r.MaxCloudStorageMb > 0 || r.MaxMonthlyStorageDownloadOps > 0 || r.MaxMonthlyStorageUploadOps > 0 ||
		r.MaxMonthlyStorageEgressMb > 0 || r.MaxStaticStorageMb > 0 || r.MaxMonthlyStaticEgressMb > 0
}

func toAppUsageLimits(scope string, r *entity.BillingDailyLimits) AppUsageLimits {
	return AppUsageLimits{
		Scope:                        scope,
		Enabled:                      r.Enabled,
		MaxDailyGBs:                  r.MaxDailyGbs,
		MaxDailyInvocations:          r.MaxDailyInvocations,
		MaxDailyEgressMB:             r.MaxDailyEgressMb,
		MaxDailyRU:                   r.MaxDailyRu,
		MaxDailyWU:                   r.MaxDailyWu,
		MaxStorageMB:                 r.MaxStorageMb,
		MaxMonthlyGBs:                r.MaxMonthlyGbs,
		MaxMonthlyInvocations:        r.MaxMonthlyInvocations,
		MaxMonthlyFnEgressMB:         r.MaxMonthlyFnEgressMb,
		MaxDBStorageMB:               r.MaxDbStorageMb,
		MaxDBCollections:             r.MaxDbCollections,
		MaxDBIndexes:                 r.MaxDbIndexes,
		MaxCloudStorageMB:            r.MaxCloudStorageMb,
		MaxMonthlyStorageDownloadOps: r.MaxMonthlyStorageDownloadOps,
		MaxMonthlyStorageUploadOps:   r.MaxMonthlyStorageUploadOps,
		MaxMonthlyStorageEgressMB:    r.MaxMonthlyStorageEgressMb,
		MaxStaticStorageMB:           r.MaxStaticStorageMb,
		MaxMonthlyStaticEgressMB:     r.MaxMonthlyStaticEgressMb,
	}
}
