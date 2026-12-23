package billing

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
)

// cachedActiveSub 缓存个人用户当前生效套餐及其快照，避免网关/数据层高频请求反复查库。
type cachedActiveSub struct {
	sub       *entity.UserSubscriptions
	quota     PlanQuota
	expiresAt time.Time
}

// SubscriptionAllowance 记录个人账号在当前结算小时前仍剩余的可免费抵扣套餐额度。
type SubscriptionAllowance struct {
	RemMonthlyGBs                float64
	RemMonthlyInvocations        int64
	RemMonthlyFnEgressBytes      int64
	RemDBStorageBytes            int64
	RemDailyRU                   int64
	RemDailyWU                   int64
	RemCloudStorageBytes         int64
	RemMonthlyStorageDownloadOps int64
	RemMonthlyStorageUploadOps   int64
	RemMonthlyStorageEgressBytes int64
	RemStaticStorageBytes        int64
	RemMonthlyStaticEgressBytes  int64
}

// BuildRemainingAllowance 根据套餐总额度、周期内此前已结算月度用量及今日此前已结算 RU/WU，计算本小时可用的剩余免费抵扣额度。
func BuildRemainingAllowance(quota PlanQuota, priorPeriod UsageMetrics, priorTodayRU, priorTodayWU int64) SubscriptionAllowance {
	const mb = int64(1024 * 1024)
	clampF := func(v float64) float64 {
		if v < 0 {
			return 0
		}
		return v
	}
	clampI := func(v int64) int64 {
		if v < 0 {
			return 0
		}
		return v
	}
	return SubscriptionAllowance{
		RemMonthlyGBs:                clampF(quota.QuotaMonthlyGBs - priorPeriod.FnGBs),
		RemMonthlyInvocations:        clampI(quota.QuotaMonthlyInvocations - priorPeriod.FnInvocations),
		RemMonthlyFnEgressBytes:      clampI(quota.QuotaMonthlyFnEgressMB*mb - priorPeriod.FnEgressBytes),
		RemDBStorageBytes:            clampI(quota.QuotaDBStorageMB * mb),
		RemDailyRU:                   clampI(quota.QuotaDailyRU - priorTodayRU),
		RemDailyWU:                   clampI(quota.QuotaDailyWU - priorTodayWU),
		RemCloudStorageBytes:         clampI(quota.QuotaCloudStorageMB * mb),
		RemMonthlyStorageDownloadOps: clampI(quota.QuotaMonthlyStorageDownloadOps - priorPeriod.StorageDownloadOps),
		RemMonthlyStorageUploadOps:   clampI(quota.QuotaMonthlyStorageUploadOps - priorPeriod.StorageUploadOps),
		RemMonthlyStorageEgressBytes: clampI(quota.QuotaMonthlyStorageEgressMB*mb - priorPeriod.StorageEgressBytes),
		RemStaticStorageBytes:        clampI(quota.QuotaStaticStorageMB * mb),
		RemMonthlyStaticEgressBytes:  clampI(quota.QuotaMonthlyStaticEgressMB*mb - priorPeriod.StaticEgressBytes),
	}
}

// ConsumeRemainingAllowance 从剩余套餐额度中免费抵扣单个应用本小时的用量，并返回需要按量计费的超额部分。
func ConsumeRemainingAllowance(rem *SubscriptionAllowance, u UsageMetrics) UsageMetrics {
	if rem == nil {
		return u
	}
	deductF := func(avail *float64, used float64) float64 {
		if used <= 0 || *avail <= 0 {
			return used
		}
		if *avail >= used {
			*avail -= used
			return 0
		}
		excess := used - *avail
		*avail = 0
		return excess
	}
	deductI := func(avail *int64, used int64) int64 {
		if used <= 0 || *avail <= 0 {
			return used
		}
		if *avail >= used {
			*avail -= used
			return 0
		}
		excess := used - *avail
		*avail = 0
		return excess
	}

	out := u
	out.FnGBs = deductF(&rem.RemMonthlyGBs, u.FnGBs)
	out.FnInvocations = deductI(&rem.RemMonthlyInvocations, u.FnInvocations)
	out.FnEgressBytes = deductI(&rem.RemMonthlyFnEgressBytes, u.FnEgressBytes)
	out.DBStorageBytes = deductI(&rem.RemDBStorageBytes, u.DBStorageBytes)
	out.DBRU = deductI(&rem.RemDailyRU, u.DBRU)
	out.DBWU = deductI(&rem.RemDailyWU, u.DBWU)
	out.StorageBytes = deductI(&rem.RemCloudStorageBytes, u.StorageBytes)
	out.StorageDownloadOps = deductI(&rem.RemMonthlyStorageDownloadOps, u.StorageDownloadOps)
	out.StorageUploadOps = deductI(&rem.RemMonthlyStorageUploadOps, u.StorageUploadOps)
	out.StorageEgressBytes = deductI(&rem.RemMonthlyStorageEgressBytes, u.StorageEgressBytes)
	out.StaticBytes = deductI(&rem.RemStaticStorageBytes, u.StaticBytes)
	out.StaticEgressBytes = deductI(&rem.RemMonthlyStaticEgressBytes, u.StaticEgressBytes)
	return out
}

// loadUserAllowanceForHour 加载指定用户在目标结算小时前仍剩余的套餐免费抵扣额度（无生效套餐时返回 nil）。
func (s *Service) loadUserAllowanceForHour(ctx context.Context, userID int64, targetHour time.Time) *SubscriptionAllowance {
	var sub *entity.UserSubscriptions
	if err := dao.UserSubscriptions.Ctx(ctx).
		Where(do.UserSubscriptions{UserId: userID, Status: SubStatusActive}).
		Scan(&sub); err != nil || sub == nil {
		return nil
	}
	if sub.PeriodStart == nil || sub.PeriodEnd == nil {
		return nil
	}
	if targetHour.Before(sub.PeriodStart.Time) || !targetHour.Before(sub.PeriodEnd.Time) {
		return nil
	}

	cols := dao.BillingUsageHourly.Columns()
	var periodRows []*entity.BillingUsageHourly
	_ = dao.BillingUsageHourly.Ctx(ctx).
		Where(do.BillingUsageHourly{UserId: userID}).
		WhereGTE(cols.HourBucket, sub.PeriodStart.Time).
		WhereLT(cols.HourBucket, targetHour).
		Scan(&periodRows)

	dayStart := time.Date(targetHour.Year(), targetHour.Month(), targetHour.Day(), 0, 0, 0, 0, targetHour.Location())
	var (
		priorPeriod  UsageMetrics
		priorTodayRU int64
		priorTodayWU int64
	)
	for _, r := range periodRows {
		priorPeriod.FnGBs += r.FnGbs
		priorPeriod.FnInvocations += r.FnInvocations
		priorPeriod.FnEgressBytes += r.FnEgressBytes
		priorPeriod.StorageUploadOps += r.StorageUploadOps
		priorPeriod.StorageDownloadOps += r.StorageDownloadOps
		priorPeriod.StorageEgressBytes += r.StorageEgressBytes
		priorPeriod.StaticEgressBytes += r.StaticEgressBytes
		if r.HourBucket != nil && !r.HourBucket.Time.Before(dayStart) {
			priorTodayRU += r.DbRu
			priorTodayWU += r.DbWu
		}
	}

	rem := BuildRemainingAllowance(parseQuotaSnapshot(sub.QuotaSnapshotJson), priorPeriod, priorTodayRU, priorTodayWU)
	return &rem
}

// GetPeriodUsageForUser 汇总个人账号在指定套餐周期 [periodStart, periodEnd) 内的累计用量（含当前未结算小时增量与分域实时容量）。
func (m *Meter) GetPeriodUsageForUser(ctx context.Context, userID int64, periodStart, periodEnd time.Time) MonthUsageSnapshot {
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now()
	curHour := now.Truncate(time.Hour)
	curHourUTC := curHour.UTC()

	var (
		snap       MonthUsageSnapshot
		curSettled bool
	)
	func() {
		defer func() { _ = recover() }()
		cols := dao.BillingUsageHourly.Columns()
		var rows []*entity.BillingUsageHourly
		if err := dao.BillingUsageHourly.Ctx(ctx).
			Where(do.BillingUsageHourly{UserId: userID}).
			WhereGTE(cols.HourBucket, periodStart).
			WhereLT(cols.HourBucket, periodEnd).
			Scan(&rows); err != nil {
			return
		}
		for _, r := range rows {
			snap.FnInvocations += r.FnInvocations
			snap.FnGBs += r.FnGbs
			snap.FnEgressBytes += r.FnEgressBytes
			snap.StorageUploadOps += r.StorageUploadOps
			snap.StorageDownloadOps += r.StorageDownloadOps
			snap.StorageEgressBytes += r.StorageEgressBytes
			snap.StaticRequests += r.StaticRequests
			snap.StaticEgressBytes += r.StaticEgressBytes
			if r.HourBucket != nil && r.HourBucket.Time.UTC().Truncate(time.Hour).Equal(curHourUTC) {
				curSettled = true
			}
		}
	}()

	if !curSettled && !curHour.Before(periodStart) && curHour.Before(periodEnd) {
		for _, item := range m.SnapshotHourUsages(ctx, curHour) {
			if item.UserID != userID {
				continue
			}
			snap.FnInvocations += item.FnInvocations
			snap.FnGBs += item.FnGBs
			snap.FnEgressBytes += item.FnEgressBytes
			snap.StorageUploadOps += item.StorageUploadOps
			snap.StorageDownloadOps += item.StorageDownloadOps
			snap.StorageEgressBytes += item.StorageEgressBytes
			snap.StaticRequests += item.StaticRequests
			snap.StaticEgressBytes += item.StaticEgressBytes
		}
	}

	capSnap := m.sumUserCapacity(ctx, userID)
	snap.DBStorageBytes = capSnap.DBBytes
	snap.StorageBytes = capSnap.StorageBytes
	snap.StaticBytes = capSnap.StaticBytes
	return snap
}

func (m *Meter) getCachedActiveSub(ctx context.Context, userID int64) (*entity.UserSubscriptions, PlanQuota) {
	if userID <= 0 {
		return nil, PlanQuota{}
	}
	now := time.Now()
	m.cacheMu.RLock()
	if hit, ok := m.subCache[userID]; ok && now.Before(hit.expiresAt) {
		m.cacheMu.RUnlock()
		return hit.sub, hit.quota
	}
	m.cacheMu.RUnlock()

	var sub *entity.UserSubscriptions
	func() {
		defer func() { _ = recover() }()
		_ = dao.UserSubscriptions.Ctx(ctx).
			Where(do.UserSubscriptions{UserId: userID, Status: SubStatusActive}).
			Scan(&sub)
	}()
	if sub != nil && sub.PeriodEnd != nil && now.After(sub.PeriodEnd.Time) {
		sub = nil
	}
	var quota PlanQuota
	if sub != nil {
		quota = parseQuotaSnapshot(sub.QuotaSnapshotJson)
	}
	m.cacheMu.Lock()
	if m.subCache == nil {
		m.subCache = make(map[int64]*cachedActiveSub)
	}
	m.subCache[userID] = &cachedActiveSub{
		sub:       sub,
		quota:     quota,
		expiresAt: now.Add(5 * time.Second),
	}
	m.cacheMu.Unlock()
	return sub, quota
}

// CheckSubscriptionOverageRule 纯函数校验：当用户关闭「超额转按量」时，任一维度用完套餐额度即返回 429 拦截。
func CheckSubscriptionOverageRule(planName string, overagePayg bool, quota PlanQuota, today TodayUsageSnapshot, period MonthUsageSnapshot, kind string, incomingBytes int64) *BlockReason {
	if overagePayg {
		return nil
	}
	const mb = int64(1024 * 1024)
	tip := fmt.Sprintf("，请开启「超额转按量」或升级高于「%s」的套餐", planName)

	switch kind {
	case CheckKindFunction:
		if quota.QuotaMonthlyInvocations > 0 && period.FnInvocations >= quota.QuotaMonthlyInvocations {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:fn_invocations", Message: fmt.Sprintf("已用完当前套餐「%s」本月云函数调用次数额度（%d 次）%s", planName, quota.QuotaMonthlyInvocations, tip)}
		}
		if quota.QuotaMonthlyGBs > 0 && period.FnGBs >= quota.QuotaMonthlyGBs {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:fn_gbs", Message: fmt.Sprintf("已用完当前套餐「%s」本月云函数资源额度（%.2f GBs）%s", planName, quota.QuotaMonthlyGBs, tip)}
		}
		if quota.QuotaMonthlyFnEgressMB > 0 && period.FnEgressBytes >= quota.QuotaMonthlyFnEgressMB*mb {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:fn_egress", Message: fmt.Sprintf("已用完当前套餐「%s」本月云函数出网流量额度（%d MB）%s", planName, quota.QuotaMonthlyFnEgressMB, tip)}
		}
	case CheckKindDataRead:
		if quota.QuotaDailyRU > 0 && today.DBRU >= quota.QuotaDailyRU {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:db_ru", Message: fmt.Sprintf("已用完当前套餐「%s」今日云数据库读操作额度（%d RU）%s", planName, quota.QuotaDailyRU, tip)}
		}
	case CheckKindDataWrite:
		if quota.QuotaDailyWU > 0 && today.DBWU >= quota.QuotaDailyWU {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:db_wu", Message: fmt.Sprintf("已用完当前套餐「%s」今日云数据库写操作额度（%d WU）%s", planName, quota.QuotaDailyWU, tip)}
		}
		if quota.QuotaDBStorageMB > 0 && period.DBStorageBytes+incomingBytes >= quota.QuotaDBStorageMB*mb {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:db_storage", Message: fmt.Sprintf("已达到当前套餐「%s」云数据库容量上限（%d MB）%s", planName, quota.QuotaDBStorageMB, tip)}
		}
	case CheckKindStorageUpload:
		if quota.QuotaMonthlyStorageUploadOps > 0 && period.StorageUploadOps >= quota.QuotaMonthlyStorageUploadOps {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:storage_upload_ops", Message: fmt.Sprintf("已用完当前套餐「%s」本月云存储上传次数额度（%d 次）%s", planName, quota.QuotaMonthlyStorageUploadOps, tip)}
		}
		if quota.QuotaCloudStorageMB > 0 && period.StorageBytes+incomingBytes > quota.QuotaCloudStorageMB*mb {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:cloud_storage", Message: fmt.Sprintf("写入后将超出当前套餐「%s」云存储容量上限（%d MB）%s", planName, quota.QuotaCloudStorageMB, tip)}
		}
	case CheckKindStorageDownload:
		if quota.QuotaMonthlyStorageDownloadOps > 0 && period.StorageDownloadOps >= quota.QuotaMonthlyStorageDownloadOps {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:storage_download_ops", Message: fmt.Sprintf("已用完当前套餐「%s」本月云存储下载次数额度（%d 次）%s", planName, quota.QuotaMonthlyStorageDownloadOps, tip)}
		}
		if quota.QuotaMonthlyStorageEgressMB > 0 && period.StorageEgressBytes >= quota.QuotaMonthlyStorageEgressMB*mb {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:storage_egress", Message: fmt.Sprintf("已用完当前套餐「%s」本月云存储出网流量额度（%d MB）%s", planName, quota.QuotaMonthlyStorageEgressMB, tip)}
		}
	case CheckKindStaticRead:
		if quota.QuotaMonthlyStaticEgressMB > 0 && period.StaticEgressBytes >= quota.QuotaMonthlyStaticEgressMB*mb {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:static_egress", Message: fmt.Sprintf("已用完当前套餐「%s」本月前端网页托管出网流量额度（%d MB）%s", planName, quota.QuotaMonthlyStaticEgressMB, tip)}
		}
	case CheckKindStaticWrite:
		if quota.QuotaStaticStorageMB > 0 && incomingBytes > quota.QuotaStaticStorageMB*mb {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:static_storage", Message: fmt.Sprintf("本次静态站点体积将超出当前套餐「%s」前端托管容量上限（%d MB）%s", planName, quota.QuotaStaticStorageMB, tip)}
		}
	}
	return nil
}

func (m *Meter) checkActiveSubscriptionOverage(ctx context.Context, ownerUserID int64, kind string, incomingBytes int64) *BlockReason {
	sub, quota := m.getCachedActiveSub(ctx, ownerUserID)
	if sub == nil || sub.OveragePayg {
		return nil
	}
	today := m.GetTodayUsage(ctx, ownerUserID, 0)
	period := m.GetPeriodUsageForUser(ctx, ownerUserID, sub.PeriodStart.Time, sub.PeriodEnd.Time)
	return CheckSubscriptionOverageRule(sub.PlanName, sub.OveragePayg, quota, today, period, kind, incomingBytes)
}
