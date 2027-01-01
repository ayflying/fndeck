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

// cachedActiveSub 缓存单个应用当前生效套餐及其配额快照，避免网关/数据层高频请求反复查库。
type cachedActiveSub struct {
	sub       *entity.AppSubscriptions
	quota     PlanQuota
	expiresAt time.Time
}

// SubscriptionAllowance 记录单个应用在当前结算小时前仍剩余的可免费抵扣套餐额度。
type SubscriptionAllowance struct {
	RemMonthlyVCPUSec            float64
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
		RemMonthlyVCPUSec:            clampF(quota.QuotaMonthlyVCPUSec - priorPeriod.FnVCPUSec),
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
	out.FnVCPUSec = deductF(&rem.RemMonthlyVCPUSec, u.FnVCPUSec)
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

// loadAppAllowanceForHour 加载指定应用在目标结算小时前仍剩余的套餐免费抵扣额度。
// 若应用缺失或周期到期，先按默认免费版规则刷新生效订阅，再按该应用在本周期内的历史用量核算剩余额度。
func (s *Service) loadAppAllowanceForHour(ctx context.Context, appID int64, targetHour time.Time) *SubscriptionAllowance {
	sub, err := s.loadAndEnsureAppActiveSub(ctx, appID)
	if err != nil || sub == nil || sub.PeriodStart == nil || sub.PeriodEnd == nil {
		return nil
	}
	// 小时桶粒度为 [targetHour, targetHour+1h)，只要与套餐有效周期 [PeriodStart, PeriodEnd) 有交集即纳入免费抵扣
	if !targetHour.Add(time.Hour).After(sub.PeriodStart.Time) || !targetHour.Before(sub.PeriodEnd.Time) {
		return nil
	}

	cols := dao.BillingUsageHourly.Columns()
	var periodRows []*entity.BillingUsageHourly
	_ = dao.BillingUsageHourly.Ctx(ctx).
		Where(do.BillingUsageHourly{AppId: appID}).
		WhereGTE(cols.HourBucket, sub.PeriodStart.Time.Truncate(time.Hour)).
		WhereLT(cols.HourBucket, targetHour).
		Scan(&periodRows)

	dayStart := time.Date(targetHour.Year(), targetHour.Month(), targetHour.Day(), 0, 0, 0, 0, targetHour.Location())
	var (
		priorPeriod  UsageMetrics
		priorTodayRU int64
		priorTodayWU int64
	)
	for _, r := range periodRows {
		priorPeriod.FnVCPUSec += r.FnVcpuSec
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

// GetPeriodUsageForApp 汇总单个应用在指定套餐周期 [periodStart, periodEnd) 内的累计用量（含当前未结算小时增量与分域实时容量）。
func (m *Meter) GetPeriodUsageForApp(ctx context.Context, appID int64, periodStart, periodEnd time.Time) MonthUsageSnapshot {
	if ctx == nil {
		ctx = context.Background()
	}
	if appID <= 0 {
		return MonthUsageSnapshot{}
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
			Where(do.BillingUsageHourly{AppId: appID}).
			WhereGTE(cols.HourBucket, periodStart.Truncate(time.Hour)).
			WhereLT(cols.HourBucket, periodEnd).
			Scan(&rows); err != nil {
			return
		}
		for _, r := range rows {
			snap.FnInvocations += r.FnInvocations
			snap.FnVCPUSec += r.FnVcpuSec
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

	// 当前未结算整点小时桶 [curHour, curHour+1h) 只要与套餐周期有交集即合并实时增量
	if !curSettled && curHour.Add(time.Hour).After(periodStart) && curHour.Before(periodEnd) {
		for _, item := range m.SnapshotHourUsages(ctx, curHour) {
			if item.AppID != appID {
				continue
			}
			snap.FnInvocations += item.FnInvocations
			snap.FnVCPUSec += item.FnVCPUSec
			snap.FnGBs += item.FnGBs
			snap.FnEgressBytes += item.FnEgressBytes
			snap.StorageUploadOps += item.StorageUploadOps
			snap.StorageDownloadOps += item.StorageDownloadOps
			snap.StorageEgressBytes += item.StorageEgressBytes
			snap.StaticRequests += item.StaticRequests
			snap.StaticEgressBytes += item.StaticEgressBytes
		}
	}

	capSnap := m.GetAppCapacity(appID)
	snap.DBStorageBytes = capSnap.DBBytes
	snap.StorageBytes = capSnap.StorageBytes
	snap.StaticBytes = capSnap.StaticBytes
	return snap
}

func (m *Meter) getCachedActiveAppSub(ctx context.Context, appID int64) (*entity.AppSubscriptions, PlanQuota) {
	if appID <= 0 {
		return nil, PlanQuota{}
	}
	now := time.Now()
	m.cacheMu.RLock()
	if hit, ok := m.appSubCache[appID]; ok && now.Before(hit.expiresAt) {
		m.cacheMu.RUnlock()
		return hit.sub, hit.quota
	}
	m.cacheMu.RUnlock()

	var sub *entity.AppSubscriptions
	func() {
		defer func() { _ = recover() }()
		sub, _ = (&Service{meter: m}).loadAndEnsureAppActiveSub(ctx, appID)
	}()
	var quota PlanQuota
	if sub != nil {
		quota = parseQuotaSnapshot(sub.QuotaSnapshotJson)
	}
	m.cacheMu.Lock()
	if m.appSubCache == nil {
		m.appSubCache = make(map[int64]*cachedActiveSub)
	}
	m.appSubCache[appID] = &cachedActiveSub{
		sub:       sub,
		quota:     quota,
		expiresAt: now.Add(5 * time.Second),
	}
	m.cacheMu.Unlock()
	return sub, quota
}

// CheckSubscriptionOverageRule 纯函数校验：当应用关闭「超额转按量」时，任一维度用完套餐额度即返回 429 拦截。
func CheckSubscriptionOverageRule(planName string, overagePayg bool, quota PlanQuota, today TodayUsageSnapshot, period MonthUsageSnapshot, kind string, incomingBytes int64) *BlockReason {
	if overagePayg {
		return nil
	}
	const mb = int64(1024 * 1024)
	tip := fmt.Sprintf("，请在该应用套餐设置中开启「超额转按量」或升级高于「%s」的套餐", planName)

	switch kind {
	case CheckKindFunction:
		if quota.QuotaMonthlyInvocations > 0 && period.FnInvocations >= quota.QuotaMonthlyInvocations {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:fn_invocations", Message: fmt.Sprintf("该应用已用完当前套餐「%s」本周期云函数调用次数额度（%d 次）%s", planName, quota.QuotaMonthlyInvocations, tip)}
		}
		if quota.QuotaMonthlyVCPUSec > 0 && period.FnVCPUSec >= quota.QuotaMonthlyVCPUSec {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:fn_vcpu_sec", Message: fmt.Sprintf("该应用已用完当前套餐「%s」本周期云函数 CPU 算力额度（%.2f vCPUs）%s", planName, quota.QuotaMonthlyVCPUSec, tip)}
		}
		if quota.QuotaMonthlyGBs > 0 && period.FnGBs >= quota.QuotaMonthlyGBs {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:fn_gbs", Message: fmt.Sprintf("该应用已用完当前套餐「%s」本周期云函数内存算力额度（%.2f GBs）%s", planName, quota.QuotaMonthlyGBs, tip)}
		}
		if quota.QuotaMonthlyFnEgressMB > 0 && period.FnEgressBytes >= quota.QuotaMonthlyFnEgressMB*mb {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:fn_egress", Message: fmt.Sprintf("该应用已用完当前套餐「%s」本周期云函数出网流量额度（%d MB）%s", planName, quota.QuotaMonthlyFnEgressMB, tip)}
		}
	case CheckKindDataRead:
		if quota.QuotaDailyRU > 0 && today.DBRU >= quota.QuotaDailyRU {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:db_ru", Message: fmt.Sprintf("该应用已用完当前套餐「%s」今日云数据库读操作额度（%d RU）%s", planName, quota.QuotaDailyRU, tip)}
		}
	case CheckKindDataWrite:
		if quota.QuotaDailyWU > 0 && today.DBWU >= quota.QuotaDailyWU {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:db_wu", Message: fmt.Sprintf("该应用已用完当前套餐「%s」今日云数据库写操作额度（%d WU）%s", planName, quota.QuotaDailyWU, tip)}
		}
		if quota.QuotaDBStorageMB > 0 && period.DBStorageBytes+incomingBytes >= quota.QuotaDBStorageMB*mb {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:db_storage", Message: fmt.Sprintf("该应用已达到当前套餐「%s」云数据库容量上限（%d MB）%s", planName, quota.QuotaDBStorageMB, tip)}
		}
	case CheckKindStorageUpload:
		if quota.QuotaMonthlyStorageUploadOps > 0 && period.StorageUploadOps >= quota.QuotaMonthlyStorageUploadOps {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:storage_upload_ops", Message: fmt.Sprintf("该应用已用完当前套餐「%s」本周期云存储上传次数额度（%d 次）%s", planName, quota.QuotaMonthlyStorageUploadOps, tip)}
		}
		if quota.QuotaCloudStorageMB > 0 && period.StorageBytes+incomingBytes > quota.QuotaCloudStorageMB*mb {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:cloud_storage", Message: fmt.Sprintf("写入后将超出该应用当前套餐「%s」云存储容量上限（%d MB）%s", planName, quota.QuotaCloudStorageMB, tip)}
		}
	case CheckKindStorageDownload:
		if quota.QuotaMonthlyStorageDownloadOps > 0 && period.StorageDownloadOps >= quota.QuotaMonthlyStorageDownloadOps {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:storage_download_ops", Message: fmt.Sprintf("该应用已用完当前套餐「%s」本周期云存储下载次数额度（%d 次）%s", planName, quota.QuotaMonthlyStorageDownloadOps, tip)}
		}
		if quota.QuotaMonthlyStorageEgressMB > 0 && period.StorageEgressBytes >= quota.QuotaMonthlyStorageEgressMB*mb {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:storage_egress", Message: fmt.Sprintf("该应用已用完当前套餐「%s」本周期云存储出网流量额度（%d MB）%s", planName, quota.QuotaMonthlyStorageEgressMB, tip)}
		}
	case CheckKindStaticRead:
		if quota.QuotaMonthlyStaticEgressMB > 0 && period.StaticEgressBytes >= quota.QuotaMonthlyStaticEgressMB*mb {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:static_egress", Message: fmt.Sprintf("该应用已用完当前套餐「%s」本周期前端网页托管出网流量额度（%d MB）%s", planName, quota.QuotaMonthlyStaticEgressMB, tip)}
		}
	case CheckKindStaticWrite:
		if quota.QuotaStaticStorageMB > 0 && incomingBytes > quota.QuotaStaticStorageMB*mb {
			return &BlockReason{HTTPStatus: http.StatusTooManyRequests, Code: "PLAN_QUOTA_EXCEEDED:static_storage", Message: fmt.Sprintf("本次静态站点体积将超出该应用当前套餐「%s」前端托管容量上限（%d MB）%s", planName, quota.QuotaStaticStorageMB, tip)}
		}
	}
	return nil
}

// AppCloudStorageQuota 描述单个应用当前生效套餐的云存储容量约束、实时已用空间与剩余可上传空间。
type AppCloudStorageQuota struct {
	Limited        bool   `json:"limited"`         // 是否受套餐云存储容量硬上限约束（计费启用、关闭超额转按量且套餐配额 > 0）
	PlanName       string `json:"plan_name"`       // 当前生效套餐名称
	QuotaBytes     int64  `json:"quota_bytes"`     // 套餐云存储容量上限（字节；0 表示不限）
	UsedBytes      int64  `json:"used_bytes"`      // 当前应用云存储实时已用字节数
	RemainingBytes int64  `json:"remaining_bytes"` // 当前剩余可上传字节数（Limited=true 时 >= 0；不受限时为 -1）
}

// LiveAppCloudStorageBytes 实时汇总指定应用的 app_files 占用字节并同步刷新容量缓存；
// 在无数据库单测环境中自动安全降级回退至内存容量缓存。
func (m *Meter) LiveAppCloudStorageBytes(ctx context.Context, appID int64) int64 {
	if appID <= 0 {
		return 0
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var (
		used   int64
		queried bool
	)
	func() {
		defer func() { _ = recover() }()
		sumFloat, err := dao.AppFiles.Ctx(ctx).
			Where(do.AppFiles{AppId: appID}).
			Sum(dao.AppFiles.Columns().SizeBytes)
		if err != nil {
			return
		}
		if sumFloat < 0 {
			sumFloat = 0
		}
		used = int64(sumFloat)
		queried = true
	}()
	if !queried {
		return m.GetAppCapacity(appID).StorageBytes
	}
	// 同步刷新进程内分域存储缓存，避免其他统计或拦截路径读到长达 10 分钟前的旧采样值
	m.cacheMu.Lock()
	cur := m.capacityCache[appID]
	if cur.StorageBytes != used {
		cur.StorageBytes = used
		m.capacityCache[appID] = cur
		m.storageCache[appID] = cur.TotalBytes()
	}
	m.cacheMu.Unlock()
	return used
}

// GetAppCloudStorageQuota 返回应用当前的云存储套餐容量上限、实时已用空间与可上传剩余空间。
// 当套餐对云存储容量存在硬限制（计费开启、关闭超额转按量且 QuotaCloudStorageMB > 0）时，
// RemainingBytes 精确等于 max(0, QuotaBytes - UsedBytes)，用于动态收紧单文件上传上限并阻断超传。
func (m *Meter) GetAppCloudStorageQuota(ctx context.Context, appID int64) AppCloudStorageQuota {
	if appID <= 0 {
		return AppCloudStorageQuota{RemainingBytes: -1}
	}
	used := m.LiveAppCloudStorageBytes(ctx, appID)
	cfg := CurrentConfig()
	if !cfg.Enabled {
		return AppCloudStorageQuota{
			Limited:        false,
			UsedBytes:      used,
			RemainingBytes: -1,
		}
	}
	sub, quota := m.getCachedActiveAppSub(ctx, appID)
	if sub == nil {
		return AppCloudStorageQuota{
			Limited:        false,
			UsedBytes:      used,
			RemainingBytes: -1,
		}
	}
	const mb = int64(1024 * 1024)
	quotaBytes := quota.QuotaCloudStorageMB * mb
	if sub.OveragePayg || quotaBytes <= 0 {
		return AppCloudStorageQuota{
			Limited:        false,
			PlanName:       sub.PlanName,
			QuotaBytes:     quotaBytes,
			UsedBytes:      used,
			RemainingBytes: -1,
		}
	}
	rem := quotaBytes - used
	if rem < 0 {
		rem = 0
	}
	return AppCloudStorageQuota{
		Limited:        true,
		PlanName:       sub.PlanName,
		QuotaBytes:     quotaBytes,
		UsedBytes:      used,
		RemainingBytes: rem,
	}
}

// ClampUploadLimitByQuota 按套餐剩余云存储空间动态收紧单次上传硬上限：
// 若套餐存在容量硬限制，则有效上限为 min(baseMaxBytes, quota.RemainingBytes)（剩余为 0 时返回 0）。
func ClampUploadLimitByQuota(baseMaxBytes int64, quota AppCloudStorageQuota) int64 {
	if baseMaxBytes < 0 {
		baseMaxBytes = 0
	}
	if !quota.Limited {
		return baseMaxBytes
	}
	if quota.RemainingBytes <= 0 {
		return 0
	}
	if baseMaxBytes == 0 || quota.RemainingBytes < baseMaxBytes {
		return quota.RemainingBytes
	}
	return baseMaxBytes
}

func (m *Meter) checkActiveSubscriptionOverage(ctx context.Context, ownerUserID, appID int64, kind string, incomingBytes int64) *BlockReason {
	if appID <= 0 {
		return nil
	}
	sub, quota := m.getCachedActiveAppSub(ctx, appID)
	if sub == nil || sub.OveragePayg {
		return nil
	}
	today := m.GetTodayUsage(ctx, ownerUserID, appID)
	period := m.GetPeriodUsageForApp(ctx, appID, sub.PeriodStart.Time, sub.PeriodEnd.Time)
	if kind == CheckKindStorageUpload {
		period.StorageBytes = m.LiveAppCloudStorageBytes(ctx, appID)
	}
	return CheckSubscriptionOverageRule(sub.PlanName, sub.OveragePayg, quota, today, period, kind, incomingBytes)
}
