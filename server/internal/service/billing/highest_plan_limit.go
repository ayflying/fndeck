package billing

import (
	"context"
	"fmt"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
)

// HighestPlanCeiling 表示平台当前最高档包月套餐的防刷硬上限基线（供默认防刷兜底与前端上限展示共用）。
type HighestPlanCeiling struct {
	PlanID   int64     `json:"plan_id"`
	PlanCode string    `json:"plan_code"`
	PlanName string    `json:"plan_name"`
	Quota    PlanQuota `json:"quota"`
}

type cachedHighestPlan struct {
	ceiling   HighestPlanCeiling
	expiresAt time.Time
}

// DefaultHighestPlanQuota 返回内置最高档（enterprise_ultimate 企业至尊版）默认十五项配额，用于在无库单测或空模板表时作为兜底基线。
func DefaultHighestPlanQuota() PlanQuota {
	return PlanQuota{
		QuotaMonthlyVCPUSec:            120000000,
		QuotaMonthlyGBs:                60000000,
		QuotaMonthlyInvocations:        1000000000,
		QuotaMonthlyFnEgressMB:         4096000,
		QuotaDBStorageMB:               307200,
		QuotaDailyRU:                   100000000,
		QuotaDailyWU:                   60000000,
		QuotaDBCollections:             300,
		QuotaDBIndexes:                 1200,
		QuotaCloudStorageMB:            8192000,
		QuotaMonthlyStorageDownloadOps: 600000000,
		QuotaMonthlyStorageUploadOps:   250000000,
		QuotaMonthlyStorageEgressMB:    10240000,
		QuotaStaticStorageMB:           4096000,
		QuotaMonthlyStaticEgressMB:     10240000,
	}
}

// GetHighestPlanCeiling 查询并缓存当前平台已启用套餐中的最高档位（按月价降序、排序降序），
// 作为全平台本地/默认防刷资源上限基线。
func (m *Meter) GetHighestPlanCeiling(ctx context.Context) HighestPlanCeiling {
	now := time.Now()
	m.cacheMu.RLock()
	if m.highestPlanCache != nil && now.Before(m.highestPlanCache.expiresAt) {
		hit := m.highestPlanCache.ceiling
		m.cacheMu.RUnlock()
		return hit
	}
	m.cacheMu.RUnlock()

	ceiling := HighestPlanCeiling{
		PlanCode: "enterprise_ultimate",
		PlanName: "企业至尊版",
		Quota:    DefaultHighestPlanQuota(),
	}

	func() {
		defer func() { _ = recover() }()
		if ctx == nil {
			ctx = context.Background()
		}
		var topPlan *entity.BillingPlans
		cols := dao.BillingPlans.Columns()
		if err := dao.BillingPlans.Ctx(ctx).
			Where(do.BillingPlans{IsEnabled: true}).
			OrderDesc(cols.PriceMonthMicro).
			OrderDesc(cols.SortOrder).
			OrderDesc(cols.Id).
			Limit(1).
			Scan(&topPlan); err == nil && topPlan != nil {
			ceiling = HighestPlanCeiling{
				PlanID:   topPlan.Id,
				PlanCode: topPlan.Code,
				PlanName: topPlan.Name,
				Quota:    planQuotaFromEntity(topPlan),
			}
		}
	}()

	m.cacheMu.Lock()
	m.highestPlanCache = &cachedHighestPlan{
		ceiling:   ceiling,
		expiresAt: now.Add(5 * time.Second),
	}
	m.cacheMu.Unlock()
	return ceiling
}

// InvalidateHighestPlanCache 在超管修改套餐模板后主动清空最高套餐防刷基线缓存。
func (m *Meter) InvalidateHighestPlanCache() {
	m.cacheMu.Lock()
	m.highestPlanCache = nil
	m.cacheMu.Unlock()
}

// GetHighestPlanCeiling 供计费服务与接口层读取当前最高套餐防刷上限基线。
func (s *Service) GetHighestPlanCeiling(ctx context.Context) HighestPlanCeiling {
	return s.meter.GetHighestPlanCeiling(ctx)
}

// LimitRuleFromPlanQuota 将最高套餐的十五项配额转换为标准防刷上限规则对象。
func LimitRuleFromPlanQuota(q PlanQuota) *entity.BillingDailyLimits {
	return &entity.BillingDailyLimits{
		Enabled:                      true,
		MaxMonthlyVcpuSec:            q.QuotaMonthlyVCPUSec,
		MaxMonthlyGbs:                q.QuotaMonthlyGBs,
		MaxMonthlyInvocations:        q.QuotaMonthlyInvocations,
		MaxMonthlyFnEgressMb:         q.QuotaMonthlyFnEgressMB,
		MaxDbStorageMb:               q.QuotaDBStorageMB,
		MaxDailyRu:                   q.QuotaDailyRU,
		MaxDailyWu:                   q.QuotaDailyWU,
		MaxDbCollections:             q.QuotaDBCollections,
		MaxDbIndexes:                 q.QuotaDBIndexes,
		MaxCloudStorageMb:            q.QuotaCloudStorageMB,
		MaxMonthlyStorageDownloadOps: q.QuotaMonthlyStorageDownloadOps,
		MaxMonthlyStorageUploadOps:   q.QuotaMonthlyStorageUploadOps,
		MaxMonthlyStorageEgressMb:    q.QuotaMonthlyStorageEgressMB,
		MaxStaticStorageMb:           q.QuotaStaticStorageMB,
		MaxMonthlyStaticEgressMb:     q.QuotaMonthlyStaticEgressMB,
	}
}

// MergeLimitRuleWithCeiling 将用户自定义防刷上限与平台最高套餐硬上限合并：
// - 若用户未配置或停用自定义规则，则自动生效最高套餐十四项防刷上限；
// - 若用户启用了自定义规则，则未填写（0）或高于最高套餐的维度统一由最高套餐兜底，填得更严格时按用户自定义值生效。
func MergeLimitRuleWithCeiling(custom *entity.BillingDailyLimits, ceiling PlanQuota) *entity.BillingDailyLimits {
	out := LimitRuleFromPlanQuota(ceiling)
	if custom == nil || !custom.Enabled {
		return out
	}

	clampF := func(v, ceil float64) float64 {
		if v <= 0 {
			return ceil
		}
		if ceil > 0 && v > ceil {
			return ceil
		}
		return v
	}
	clampI64 := func(v, ceil int64) int64 {
		if v <= 0 {
			return ceil
		}
		if ceil > 0 && v > ceil {
			return ceil
		}
		return v
	}
	clampInt := func(v, ceil int) int {
		if v <= 0 {
			return ceil
		}
		if ceil > 0 && v > ceil {
			return ceil
		}
		return v
	}

	// 兼容保留旧版每日防刷字段（若用户显式设置了更严格每日拦截）
	out.MaxDailyVcpuSec = custom.MaxDailyVcpuSec
	out.MaxDailyGbs = custom.MaxDailyGbs
	out.MaxDailyInvocations = custom.MaxDailyInvocations
	out.MaxDailyEgressMb = custom.MaxDailyEgressMb
	out.MaxStorageMb = custom.MaxStorageMb

	out.MaxMonthlyVcpuSec = clampF(custom.MaxMonthlyVcpuSec, ceiling.QuotaMonthlyVCPUSec)
	out.MaxMonthlyGbs = clampF(custom.MaxMonthlyGbs, ceiling.QuotaMonthlyGBs)
	out.MaxMonthlyInvocations = clampI64(custom.MaxMonthlyInvocations, ceiling.QuotaMonthlyInvocations)
	out.MaxMonthlyFnEgressMb = clampI64(custom.MaxMonthlyFnEgressMb, ceiling.QuotaMonthlyFnEgressMB)
	out.MaxDbStorageMb = clampI64(custom.MaxDbStorageMb, ceiling.QuotaDBStorageMB)
	out.MaxDailyRu = clampI64(custom.MaxDailyRu, ceiling.QuotaDailyRU)
	out.MaxDailyWu = clampI64(custom.MaxDailyWu, ceiling.QuotaDailyWU)
	out.MaxDbCollections = clampInt(custom.MaxDbCollections, ceiling.QuotaDBCollections)
	out.MaxDbIndexes = clampInt(custom.MaxDbIndexes, ceiling.QuotaDBIndexes)
	out.MaxCloudStorageMb = clampI64(custom.MaxCloudStorageMb, ceiling.QuotaCloudStorageMB)
	out.MaxMonthlyStorageDownloadOps = clampI64(custom.MaxMonthlyStorageDownloadOps, ceiling.QuotaMonthlyStorageDownloadOps)
	out.MaxMonthlyStorageUploadOps = clampI64(custom.MaxMonthlyStorageUploadOps, ceiling.QuotaMonthlyStorageUploadOps)
	out.MaxMonthlyStorageEgressMb = clampI64(custom.MaxMonthlyStorageEgressMb, ceiling.QuotaMonthlyStorageEgressMB)
	out.MaxStaticStorageMb = clampI64(custom.MaxStaticStorageMb, ceiling.QuotaStaticStorageMB)
	out.MaxMonthlyStaticEgressMb = clampI64(custom.MaxMonthlyStaticEgressMb, ceiling.QuotaMonthlyStaticEgressMB)
	return out
}

// ValidateLimitInputAgainstCeiling 校验用户保存的防刷资源上限不得超过平台最高套餐对应维度（0 表示沿用最高套餐默认上限）。
func ValidateLimitInputAgainstCeiling(in SaveLimitInput, ceiling HighestPlanCeiling) error {
	q := ceiling.Quota
	name := ceiling.PlanName
	if name == "" {
		name = "最高套餐"
	}
	checkI64 := func(label string, v, max int64, unit string) error {
		if max > 0 && v > max {
			return gerror.NewCodef(gcode.CodeValidationFailed, "%s不能超过平台最高套餐「%s」上限（%d %s）", label, name, max, unit)
		}
		return nil
	}
	if q.QuotaMonthlyVCPUSec > 0 && in.MaxMonthlyVCPUSec > q.QuotaMonthlyVCPUSec {
		return gerror.NewCodef(gcode.CodeValidationFailed, "云函数月度 CPU 使用量上限不能超过平台最高套餐「%s」上限（%.0f vCPUs）", name, q.QuotaMonthlyVCPUSec)
	}
	if q.QuotaMonthlyGBs > 0 && in.MaxMonthlyGBs > q.QuotaMonthlyGBs {
		return gerror.NewCodef(gcode.CodeValidationFailed, "云函数月度内存使用量上限不能超过平台最高套餐「%s」上限（%.0f GBs）", name, q.QuotaMonthlyGBs)
	}
	checks := []error{
		checkI64("云函数月度调用次数上限", in.MaxMonthlyInvocations, q.QuotaMonthlyInvocations, "次"),
		checkI64("云函数月度出网流量上限", in.MaxMonthlyFnEgressMB, q.QuotaMonthlyFnEgressMB, "MB"),
		checkI64("云数据库容量上限", in.MaxDBStorageMB, q.QuotaDBStorageMB, "MB"),
		checkI64("云数据库每日读操作上限", in.MaxDailyRU, q.QuotaDailyRU, "RU"),
		checkI64("云数据库每日写操作上限", in.MaxDailyWU, q.QuotaDailyWU, "WU"),
		checkI64("云数据库集合/表数量上限", int64(in.MaxDBCollections), int64(q.QuotaDBCollections), "个"),
		checkI64("云数据库索引数量上限", int64(in.MaxDBIndexes), int64(q.QuotaDBIndexes), "个"),
		checkI64("内置云存储容量上限", in.MaxCloudStorageMB, q.QuotaCloudStorageMB, "MB"),
		checkI64("内置云存储月度下载次数上限", in.MaxMonthlyStorageDownloadOps, q.QuotaMonthlyStorageDownloadOps, "次"),
		checkI64("内置云存储月度上传次数上限", in.MaxMonthlyStorageUploadOps, q.QuotaMonthlyStorageUploadOps, "次"),
		checkI64("内置云存储月度出网流量上限", in.MaxMonthlyStorageEgressMB, q.QuotaMonthlyStorageEgressMB, "MB"),
		checkI64("前端网页托管容量上限", in.MaxStaticStorageMB, q.QuotaStaticStorageMB, "MB"),
		checkI64("前端网页托管月度出网流量上限", in.MaxMonthlyStaticEgressMB, q.QuotaMonthlyStaticEgressMB, "MB"),
	}
	for _, err := range checks {
		if err != nil {
			return err
		}
	}
	return nil
}

func defaultCeilingScopeLabel(ceiling HighestPlanCeiling) string {
	if ceiling.PlanName != "" {
		return fmt.Sprintf("应用默认防刷（最高套餐「%s」）", ceiling.PlanName)
	}
	return "应用默认防刷（最高套餐）"
}
