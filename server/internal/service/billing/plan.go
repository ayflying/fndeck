package billing

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/os/gtime"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/audit"
)

const (
	// 应用套餐订阅状态
	SubStatusActive    = "active"
	SubStatusExpired   = "expired"
	SubStatusCancelled = "cancelled"

	// 默认免费版套餐编码
	FreePlanCode = "free"

	defaultPlanDurationDays = 30
)

// PlanQuota 描述包月套餐包含的完整四大类十五项资源额度（云函数拆分为 CPU vCPUs + 内存 GBs 双维度，与防刷上限相互独立）。
type PlanQuota struct {
	QuotaMonthlyVCPUSec            float64 `json:"quota_monthly_vcpu_sec"`             // 云函数月度 CPU 使用量（vCPU·秒/月）
	QuotaMonthlyGBs                float64 `json:"quota_monthly_gbs"`                  // 云函数月度内存使用量（GB·秒/月）
	QuotaMonthlyInvocations        int64   `json:"quota_monthly_invocations"`          // 云函数月度调用次数（次/月）
	QuotaMonthlyFnEgressMB         int64   `json:"quota_monthly_fn_egress_mb"`         // 云函数月度出网流量（MB/月）
	QuotaDBStorageMB               int64   `json:"quota_db_storage_mb"`                // 云数据库容量（MB）
	QuotaDailyRU                   int64   `json:"quota_daily_ru"`                     // 云数据库每日读操作（RU/天）
	QuotaDailyWU                   int64   `json:"quota_daily_wu"`                     // 云数据库每日写操作（WU/天）
	QuotaDBCollections             int     `json:"quota_db_collections"`               // 云数据库集合/表数量（个）
	QuotaDBIndexes                 int     `json:"quota_db_indexes"`                   // 云数据库索引数量（个）
	QuotaCloudStorageMB            int64   `json:"quota_cloud_storage_mb"`             // 内置云存储容量（MB）
	QuotaMonthlyStorageDownloadOps int64   `json:"quota_monthly_storage_download_ops"` // 内置云存储月度下载次数（次/月）
	QuotaMonthlyStorageUploadOps   int64   `json:"quota_monthly_storage_upload_ops"`   // 内置云存储月度上传次数（次/月）
	QuotaMonthlyStorageEgressMB    int64   `json:"quota_monthly_storage_egress_mb"`    // 内置云存储月度出网流量（MB/月）
	QuotaStaticStorageMB           int64   `json:"quota_static_storage_mb"`            // 前端网页托管容量（MB）
	QuotaMonthlyStaticEgressMB     int64   `json:"quota_monthly_static_egress_mb"`     // 前端网页托管月度出网流量（MB/月）
	AllowPGDirect                  bool    `json:"allow_pg_direct"`                    // 是否允许容器通过 DATABASE_URL 直连独立 PostgreSQL Schema
}

// PlanView 表示面向前端展示的包月套餐模板视图。
type PlanView struct {
	Id              int64  `json:"id"`
	Code            string `json:"code"`
	Name            string `json:"name"`
	Description     string `json:"description"`
	PriceMonthMicro int64  `json:"price_month_micro"`
	SortOrder       int    `json:"sort_order"`
	IsPublic        bool   `json:"is_public"`
	IsEnabled       bool   `json:"is_enabled"`
	PlanQuota
	UpdatedAt string `json:"updated_at"`
}

// AppSubscriptionView 表示单个应用当前生效的包月套餐订阅及本周期用量进度。
type AppSubscriptionView struct {
	Id            int64              `json:"id"`
	AppID         int64              `json:"app_id"`
	WorkspaceSlug string             `json:"workspace_slug"`
	AppSlug       string             `json:"app_slug"`
	AppLabel      string             `json:"app_label"`
	UserID        int64              `json:"user_id"`
	Username      string             `json:"username,omitempty"`
	PlanID        int64              `json:"plan_id"`
	PlanCode      string             `json:"plan_code"`
	PlanName      string             `json:"plan_name"`
	PriceMonth    int64              `json:"price_month_micro"`
	Status        string             `json:"status"`
	PeriodStart   string             `json:"period_start"`
	PeriodEnd     string             `json:"period_end"`
	DaysLeft      int                `json:"days_left"`
	OveragePayg   bool               `json:"overage_payg"`
	AutoRenew     bool               `json:"auto_renew"`
	PaidMicro     int64              `json:"paid_micro"`
	Quota         PlanQuota          `json:"quota"`
	Today         TodayUsageSnapshot `json:"today"`
	PeriodUsage   MonthUsageSnapshot `json:"period_usage"`
}

// ActivePlanBrief 用于应用列表与应用详情页轻量展示当前生效的应用套餐标签。
type ActivePlanBrief struct {
	PlanID        int64  `json:"plan_id"`
	PlanCode      string `json:"plan_code"`
	PlanName      string `json:"plan_name"`
	PeriodStart   string `json:"period_start"`
	PeriodEnd     string `json:"period_end"`
	DaysLeft      int    `json:"days_left"`
	OveragePayg   bool   `json:"overage_payg"`
	AutoRenew     bool   `json:"auto_renew"`
	PaidMicro     int64  `json:"paid_micro"`
	AllowPGDirect bool   `json:"allow_pg_direct"`
}

// SavePlanInput 表示超管新建或更新套餐模板的参数。
type SavePlanInput struct {
	Id              int64
	Code            string
	Name            string
	Description     string
	PriceMonthMicro int64
	SortOrder       int
	IsPublic        bool
	IsEnabled       bool
	PlanQuota
}

// SubscribeAppPlanInput 表示为指定应用开通或升级包月套餐的参数。
type SubscribeAppPlanInput struct {
	AppID       int64
	PlanID      int64
	OveragePayg bool
	AutoRenew   bool
}

// AdminAssignAppSubscriptionInput 表示超管为指定应用人工分配/切换套餐的参数（必须指定有效套餐）。
type AdminAssignAppSubscriptionInput struct {
	PlanID       int64
	DurationDays int // 默认 30 天
	OveragePayg  bool
	Remark       string
}

func planQuotaFromEntity(p *entity.BillingPlans) PlanQuota {
	if p == nil {
		return PlanQuota{}
	}
	vcpuQuota := p.QuotaMonthlyVcpuSec
	if vcpuQuota <= 0 && p.QuotaMonthlyGbs > 0 {
		// 兼容兜底：按 0.5 核 / 256 MB 基准比例（2 vCPUs : 1 GBs）推算默认 CPU 配额
		vcpuQuota = p.QuotaMonthlyGbs * 2
	}
	return PlanQuota{
		QuotaMonthlyVCPUSec:            vcpuQuota,
		QuotaMonthlyGBs:                p.QuotaMonthlyGbs,
		QuotaMonthlyInvocations:        p.QuotaMonthlyInvocations,
		QuotaMonthlyFnEgressMB:         p.QuotaMonthlyFnEgressMb,
		QuotaDBStorageMB:               p.QuotaDbStorageMb,
		QuotaDailyRU:                   p.QuotaDailyRu,
		QuotaDailyWU:                   p.QuotaDailyWu,
		QuotaDBCollections:             p.QuotaDbCollections,
		QuotaDBIndexes:                 p.QuotaDbIndexes,
		QuotaCloudStorageMB:            p.QuotaCloudStorageMb,
		QuotaMonthlyStorageDownloadOps: p.QuotaMonthlyStorageDownloadOps,
		QuotaMonthlyStorageUploadOps:   p.QuotaMonthlyStorageUploadOps,
		QuotaMonthlyStorageEgressMB:    p.QuotaMonthlyStorageEgressMb,
		QuotaStaticStorageMB:           p.QuotaStaticStorageMb,
		QuotaMonthlyStaticEgressMB:     p.QuotaMonthlyStaticEgressMb,
		AllowPGDirect:                  p.AllowPgDirect,
	}
}

func parseQuotaSnapshot(raw string) PlanQuota {
	var q PlanQuota
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &q)
		if q.QuotaMonthlyVCPUSec <= 0 && q.QuotaMonthlyGBs > 0 {
			q.QuotaMonthlyVCPUSec = q.QuotaMonthlyGBs * 2
		}
	}
	return q
}

func toPlanView(p *entity.BillingPlans) PlanView {
	updated := ""
	if p.UpdatedAt != nil {
		updated = p.UpdatedAt.Format("Y-m-d H:i:s")
	}
	return PlanView{
		Id:              p.Id,
		Code:            p.Code,
		Name:            p.Name,
		Description:     p.Description,
		PriceMonthMicro: p.PriceMonthMicro,
		SortOrder:       p.SortOrder,
		IsPublic:        p.IsPublic,
		IsEnabled:       p.IsEnabled,
		PlanQuota:       planQuotaFromEntity(p),
		UpdatedAt:       updated,
	}
}

func calcDaysLeft(periodEnd *gtime.Time) int {
	if periodEnd == nil {
		return 0
	}
	days := int(math.Ceil(periodEnd.Time.Sub(time.Now()).Hours() / 24.0))
	if days < 0 {
		return 0
	}
	return days
}

// ListPlans 列出包月套餐模板（publicOnly=true 时仅返回公开且启用的套餐供普通用户选配）。
func (s *Service) ListPlans(ctx context.Context, publicOnly bool) ([]PlanView, error) {
	m := dao.BillingPlans.Ctx(ctx)
	if publicOnly {
		m = m.Where(do.BillingPlans{IsPublic: true, IsEnabled: true})
	}
	var rows []*entity.BillingPlans
	if err := m.OrderAsc(dao.BillingPlans.Columns().SortOrder).OrderAsc(dao.BillingPlans.Columns().Id).Scan(&rows); err != nil {
		return nil, gerror.Wrap(err, "查询包月套餐列表失败")
	}
	out := make([]PlanView, 0, len(rows))
	for _, r := range rows {
		out = append(out, toPlanView(r))
	}
	return out, nil
}

// FindDefaultFreePlan 查询可供新应用绑定的默认免费版套餐（要求已启用、价格为 0 且普通用户需公开可见）。
// 供 MCP create_app 及 PAT 免选付费套餐创建路径统一复用。
func (s *Service) FindDefaultFreePlan(ctx context.Context, isSuperAdmin bool) (*entity.BillingPlans, error) {
	var plan *entity.BillingPlans
	q := dao.BillingPlans.Ctx(ctx).Where(do.BillingPlans{
		Code:      FreePlanCode,
		IsEnabled: true,
	})
	if !isSuperAdmin {
		q = q.Where(do.BillingPlans{IsPublic: true})
	}
	if err := q.Scan(&plan); err != nil {
		return nil, gerror.Wrap(err, "查询默认免费套餐失败")
	}
	if plan != nil && IsFreePlan(plan) {
		return plan, nil
	}

	plan = nil
	fallback := dao.BillingPlans.Ctx(ctx).Where(do.BillingPlans{
		PriceMonthMicro: 0,
		IsEnabled:       true,
	})
	if !isSuperAdmin {
		fallback = fallback.Where(do.BillingPlans{IsPublic: true})
	}
	if err := fallback.
		OrderAsc(dao.BillingPlans.Columns().SortOrder).
		OrderAsc(dao.BillingPlans.Columns().Id).
		Scan(&plan); err != nil {
		return nil, gerror.Wrap(err, "查询可用免费套餐失败")
	}
	if plan == nil || !IsFreePlan(plan) {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "系统尚未开放可用的免费套餐，暂无法通过 MCP/PAT 创建免费应用")
	}
	return plan, nil
}

// findDefaultFreePlan 查询平台默认免费版套餐模板（优先 code='free'，兜底任意售价为 0 的启用套餐）。
func (s *Service) findDefaultFreePlan(ctx context.Context) (*entity.BillingPlans, error) {
	var plan *entity.BillingPlans
	if err := dao.BillingPlans.Ctx(ctx).Where(do.BillingPlans{Code: FreePlanCode}).Scan(&plan); err != nil {
		return nil, gerror.Wrap(err, "查询默认免费套餐失败")
	}
	if plan != nil {
		return plan, nil
	}
	if err := dao.BillingPlans.Ctx(ctx).
		Where(do.BillingPlans{PriceMonthMicro: 0, IsEnabled: true}).
		OrderAsc(dao.BillingPlans.Columns().SortOrder).
		OrderAsc(dao.BillingPlans.Columns().Id).
		Scan(&plan); err != nil {
		return nil, gerror.Wrap(err, "查询零价兜底套餐失败")
	}
	if plan == nil {
		return nil, gerror.NewCode(gcode.CodeInternalError, "系统尚未初始化默认免费套餐模板")
	}
	return plan, nil
}

// ValidatePlanForNewApp 在新建应用前校验所选套餐有效性及所属用户余额是否充足（确保不产生无套餐或扣款失败的脏应用）。
func (s *Service) ValidatePlanForNewApp(ctx context.Context, ownerUserID, planID int64, isSuperAdmin bool) (*entity.BillingPlans, error) {
	if planID <= 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "创建应用必须先选择一个应用套餐")
	}
	var plan *entity.BillingPlans
	if err := dao.BillingPlans.Ctx(ctx).Where(do.BillingPlans{Id: planID}).Scan(&plan); err != nil || plan == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "所选套餐不存在")
	}
	if !plan.IsEnabled || (!isSuperAdmin && !plan.IsPublic) {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "该套餐暂未开放选用")
	}
	if plan.PriceMonthMicro > 0 {
		acct, err := s.EnsureAccount(ctx, ownerUserID)
		if err != nil {
			return nil, err
		}
		if acct.Status == AccountStatusFrozen {
			return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "计费账户已被冻结，暂无法开通付费套餐")
		}
		avail := acct.BalanceMicro + acct.FreeCreditMicro + acct.CreditLimitMicro
		if avail < plan.PriceMonthMicro {
			return nil, gerror.NewCodef(
				gcode.CodeBusinessValidationFailed,
				"账户可用额度不足（所选套餐「%s」需 ¥%.2f，当前可用 ¥%.2f），请先补充额度或选择免费版",
				plan.Name, float64(plan.PriceMonthMicro)/1e6, float64(avail)/1e6,
			)
		}
	}
	return plan, nil
}

// BindInitialAppSubscription 为新创建的应用绑定初始套餐并完成扣款（免费套餐零扣款并默认开启自动顺延周期）。
func (s *Service) BindInitialAppSubscription(
	ctx context.Context,
	appID, ownerUserID, operatorUserID int64,
	appLabel string,
	planID int64,
	overagePayg bool,
	isSuperAdmin bool,
) (*ActivePlanBrief, error) {
	plan, err := s.ValidatePlanForNewApp(ctx, ownerUserID, planID, isSuperAdmin)
	if err != nil {
		return nil, err
	}
	if plan.PriceMonthMicro > 0 {
		if _, err = s.EnsureAccount(ctx, ownerUserID); err != nil {
			return nil, err
		}
	}

	now := time.Now()
	periodEnd := now.AddDate(0, 0, defaultPlanDurationDays)
	quotaBytes, _ := json.Marshal(planQuotaFromEntity(plan))
	autoRenew := plan.PriceMonthMicro == 0
	refKey := fmt.Sprintf("plan_init:%s:app%d:%d", plan.Code, appID, now.UnixNano())

	err = dao.AppSubscriptions.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		if plan.PriceMonthMicro > 0 {
			if err := s.deductPlanFeeTx(ctx, tx, ownerUserID, operatorUserID, plan.PriceMonthMicro, refKey,
				fmt.Sprintf("创建应用「%s」开通包月套餐「%s」（30天）", appLabel, plan.Name)); err != nil {
				return err
			}
		}
		_, err := dao.AppSubscriptions.Ctx(ctx).TX(tx).Data(do.AppSubscriptions{
			AppId:             appID,
			UserId:            ownerUserID,
			PlanId:            plan.Id,
			PlanCode:          plan.Code,
			PlanName:          plan.Name,
			Status:            SubStatusActive,
			PeriodStart:       gtime.New(now),
			PeriodEnd:         gtime.New(periodEnd),
			OveragePayg:       overagePayg,
			AutoRenew:         autoRenew,
			PaidMicro:         plan.PriceMonthMicro,
			QuotaSnapshotJson: string(quotaBytes),
		}).Insert()
		return err
	})
	if err != nil {
		return nil, gerror.Wrap(err, "绑定应用初始套餐失败")
	}

	s.meter.InvalidateAppSubscriptionCache(appID)
	s.meter.InvalidateUserCache(ownerUserID)
	return &ActivePlanBrief{
		PlanID:        plan.Id,
		PlanCode:      plan.Code,
		PlanName:      plan.Name,
		PeriodStart:   gtime.New(now).Format("Y-m-d H:i:s"),
		PeriodEnd:     gtime.New(periodEnd).Format("Y-m-d H:i:s"),
		DaysLeft:      defaultPlanDurationDays,
		OveragePayg:   overagePayg,
		AutoRenew:     autoRenew,
		PaidMicro:     plan.PriceMonthMicro,
		AllowPGDirect: plan.AllowPgDirect,
	}, nil
}

// deductPlanFeeTx 在事务内按“先扣体验金、再扣正式余额”扣除套餐费用并记录不可变资金流水。
func (s *Service) deductPlanFeeTx(ctx context.Context, tx gdb.TX, ownerUserID, operatorUserID, payableMicro int64, refKey, remark string) error {
	var acct *entity.UserBillingAccounts
	if err := dao.UserBillingAccounts.Ctx(ctx).TX(tx).
		Where(do.UserBillingAccounts{UserId: ownerUserID}).
		LockUpdate().
		Scan(&acct); err != nil || acct == nil {
		return gerror.New("锁定个人计费账户失败")
	}
	if acct.Status == AccountStatusFrozen {
		return gerror.NewCode(gcode.CodeBusinessValidationFailed, "账户已被冻结，暂无法开通付费套餐")
	}
	avail := acct.BalanceMicro + acct.FreeCreditMicro + acct.CreditLimitMicro
	if avail < payableMicro {
		return gerror.NewCodef(
			gcode.CodeBusinessValidationFailed,
			"账户可用额度不足（需 ¥%.2f，当前可用 ¥%.2f），请联系管理员补充额度",
			float64(payableMicro)/1e6, float64(avail)/1e6,
		)
	}

	freeDeduct := int64(0)
	if acct.FreeCreditMicro > 0 {
		if acct.FreeCreditMicro >= payableMicro {
			freeDeduct = payableMicro
		} else {
			freeDeduct = acct.FreeCreditMicro
		}
	}
	balDeduct := payableMicro - freeDeduct
	newFree := acct.FreeCreditMicro - freeDeduct
	newBal := acct.BalanceMicro - balDeduct
	newTotal := acct.TotalConsumedMicro + payableMicro

	if _, err := dao.UserBillingAccounts.Ctx(ctx).TX(tx).
		Where(do.UserBillingAccounts{Id: acct.Id}).
		Data(do.UserBillingAccounts{
			BalanceMicro:       newBal,
			FreeCreditMicro:    newFree,
			TotalConsumedMicro: newTotal,
		}).Update(); err != nil {
		return err
	}

	_, err := dao.BillingLedger.Ctx(ctx).TX(tx).Data(do.BillingLedger{
		UserId:               ownerUserID,
		EntryType:            LedgerTypePlanPurchase,
		AmountMicro:          -balDeduct,
		FreeCreditDeltaMicro: -freeDeduct,
		BalanceAfterMicro:    newBal,
		FreeCreditAfterMicro: newFree,
		RefKey:               refKey,
		OperatorUserId:       operatorUserID,
		Remark:               remark,
	}).Insert()
	return err
}

// loadAndEnsureAppActiveSub 加载应用当前 active 套餐；若已到期或历史遗漏未分配，自动顺延或回落至「免费版」，确保任何应用始终归属明确套餐。
func (s *Service) loadAndEnsureAppActiveSub(ctx context.Context, appID int64) (*entity.AppSubscriptions, error) {
	if appID <= 0 {
		return nil, nil
	}
	var sub *entity.AppSubscriptions
	if err := dao.AppSubscriptions.Ctx(ctx).
		Where(do.AppSubscriptions{AppId: appID, Status: SubStatusActive}).
		Scan(&sub); err != nil {
		return nil, gerror.Wrap(err, "查询应用当前套餐失败")
	}
	now := time.Now()
	if sub != nil && (sub.PeriodEnd == nil || !now.After(sub.PeriodEnd.Time)) {
		return sub, nil
	}

	// 查询应用与所属空间所有者，若应用已被删除则不自动补建
	var appRec *entity.Apps
	if err := dao.Apps.Ctx(ctx).Where(do.Apps{Id: appID}).Scan(&appRec); err != nil || appRec == nil {
		return nil, err
	}
	var ws *entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Id: appRec.WorkspaceId}).Scan(&ws); err != nil || ws == nil {
		return nil, err
	}

	freePlan, err := s.findDefaultFreePlan(ctx)
	if err != nil {
		return nil, err
	}
	quotaBytes, _ := json.Marshal(planQuotaFromEntity(freePlan))
	periodEnd := now.AddDate(0, 0, defaultPlanDurationDays)
	keepOverage := false
	if sub != nil {
		keepOverage = sub.OveragePayg
	}

	err = dao.AppSubscriptions.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		var cur *entity.AppSubscriptions
		_ = dao.AppSubscriptions.Ctx(ctx).TX(tx).
			Where(do.AppSubscriptions{AppId: appID, Status: SubStatusActive}).
			LockUpdate().
			Scan(&cur)
		if cur != nil && (cur.PeriodEnd == nil || !now.After(cur.PeriodEnd.Time)) {
			sub = cur
			return nil
		}
		if cur != nil {
			keepOverage = cur.OveragePayg
			if _, updErr := dao.AppSubscriptions.Ctx(ctx).TX(tx).
				Where(do.AppSubscriptions{Id: cur.Id}).
				Data(do.AppSubscriptions{Status: SubStatusExpired}).
				Update(); updErr != nil {
				return updErr
			}
		}
		_, insErr := dao.AppSubscriptions.Ctx(ctx).TX(tx).Data(do.AppSubscriptions{
			AppId:             appID,
			UserId:            ws.OwnerUserId,
			PlanId:            freePlan.Id,
			PlanCode:          freePlan.Code,
			PlanName:          freePlan.Name,
			Status:            SubStatusActive,
			PeriodStart:       gtime.New(now),
			PeriodEnd:         gtime.New(periodEnd),
			OveragePayg:       keepOverage,
			AutoRenew:         true,
			PaidMicro:         0,
			QuotaSnapshotJson: string(quotaBytes),
		}).Insert()
		if insErr != nil {
			return insErr
		}
		return dao.AppSubscriptions.Ctx(ctx).TX(tx).
			Where(do.AppSubscriptions{AppId: appID, Status: SubStatusActive}).
			Scan(&sub)
	})
	if err != nil {
		// 并发触发唯一索引冲突时兜底重读
		var retry *entity.AppSubscriptions
		if readErr := dao.AppSubscriptions.Ctx(ctx).
			Where(do.AppSubscriptions{AppId: appID, Status: SubStatusActive}).
			Scan(&retry); readErr == nil && retry != nil {
			return retry, nil
		}
		return nil, gerror.Wrap(err, "刷新应用默认免费套餐失败")
	}
	s.meter.InvalidateAppSubscriptionCache(appID)
	return sub, nil
}

// GetAppActivePlanBrief 返回单个应用当前生效套餐的轻量摘要（供应用列表与详情页展示）。
func (s *Service) GetAppActivePlanBrief(ctx context.Context, appID int64) *ActivePlanBrief {
	sub, err := s.loadAndEnsureAppActiveSub(ctx, appID)
	if err != nil || sub == nil {
		return nil
	}
	brief := toActivePlanBrief(sub)
	if brief != nil && sub.PlanId > 0 {
		var plan *entity.BillingPlans
		if qErr := dao.BillingPlans.Ctx(ctx).Where(do.BillingPlans{Id: sub.PlanId}).Scan(&plan); qErr == nil && plan != nil {
			brief.AllowPGDirect = plan.AllowPgDirect
		}
	}
	return brief
}

// BatchGetAppActivePlanBriefs 批量获取多个应用的当前生效套餐轻量摘要（用于应用列表页，缺失自动补齐免费版）。
func (s *Service) BatchGetAppActivePlanBriefs(ctx context.Context, appIDs []int64) map[int64]*ActivePlanBrief {
	out := make(map[int64]*ActivePlanBrief, len(appIDs))
	if len(appIDs) == 0 {
		return out
	}
	var subs []*entity.AppSubscriptions
	_ = dao.AppSubscriptions.Ctx(ctx).
		WhereIn(dao.AppSubscriptions.Columns().AppId, appIDs).
		Where(do.AppSubscriptions{Status: SubStatusActive}).
		Scan(&subs)

	planDirectMap := s.loadPlanDirectMap(ctx)
	now := time.Now()
	for _, sub := range subs {
		if sub.PeriodEnd != nil && now.After(sub.PeriodEnd.Time) {
			continue
		}
		brief := toActivePlanBrief(sub)
		if allow, ok := planDirectMap[sub.PlanId]; ok {
			brief.AllowPGDirect = allow
		}
		out[sub.AppId] = brief
	}
	// 对缺失或已到期的应用逐一触发默认免费版刷新，确保前端永不出现“无套餐”空白
	for _, appID := range appIDs {
		if _, ok := out[appID]; !ok {
			if brief := s.GetAppActivePlanBrief(ctx, appID); brief != nil {
				out[appID] = brief
			}
		}
	}
	return out
}

func (s *Service) loadPlanDirectMap(ctx context.Context) map[int64]bool {
	var plans []*entity.BillingPlans
	_ = dao.BillingPlans.Ctx(ctx).Scan(&plans)
	out := make(map[int64]bool, len(plans))
	for _, p := range plans {
		out[p.Id] = p.AllowPgDirect
	}
	return out
}

func toActivePlanBrief(sub *entity.AppSubscriptions) *ActivePlanBrief {
	if sub == nil {
		return nil
	}
	pStart := ""
	if sub.PeriodStart != nil {
		pStart = sub.PeriodStart.Format("Y-m-d H:i:s")
	}
	pEnd := ""
	if sub.PeriodEnd != nil {
		pEnd = sub.PeriodEnd.Format("Y-m-d H:i:s")
	}
	return &ActivePlanBrief{
		PlanID:        sub.PlanId,
		PlanCode:      sub.PlanCode,
		PlanName:      sub.PlanName,
		PeriodStart:   pStart,
		PeriodEnd:     pEnd,
		DaysLeft:      calcDaysLeft(sub.PeriodEnd),
		OveragePayg:   sub.OveragePayg,
		AutoRenew:     sub.AutoRenew,
		PaidMicro:     sub.PaidMicro,
		AllowPGDirect: parseQuotaSnapshot(sub.QuotaSnapshotJson).AllowPGDirect,
	}
}

func (s *Service) buildAppSubscriptionView(ctx context.Context, sub *entity.AppSubscriptions, appRec *entity.Apps, wsSlug, username string, planPriceMap map[int64]int64) AppSubscriptionView {
	quota := parseQuotaSnapshot(sub.QuotaSnapshotJson)
	if sub.PlanId > 0 {
		var planRec *entity.BillingPlans
		if qErr := dao.BillingPlans.Ctx(ctx).Where(do.BillingPlans{Id: sub.PlanId}).Scan(&planRec); qErr == nil && planRec != nil {
			quota.AllowPGDirect = planRec.AllowPgDirect
		}
	}
	var periodStart, periodEnd time.Time
	if sub.PeriodStart != nil {
		periodStart = sub.PeriodStart.Time
	}
	if sub.PeriodEnd != nil {
		periodEnd = sub.PeriodEnd.Time
	}
	periodUsage := s.meter.GetPeriodUsageForApp(ctx, sub.AppId, periodStart, periodEnd)
	if appRec != nil {
		periodUsage.DBCollections, periodUsage.DBIndexes = CountAppDBObjects(ctx, appRec)
	}

	appSlug := ""
	if appRec != nil {
		appSlug = appRec.Slug
	}
	appLabel := fmt.Sprintf("应用 #%d", sub.AppId)
	if wsSlug != "" && appSlug != "" {
		appLabel = wsSlug + "/" + appSlug
	} else if appSlug != "" {
		appLabel = appSlug
	}

	priceMonth := planPriceMap[sub.PlanId]
	return AppSubscriptionView{
		Id:            sub.Id,
		AppID:         sub.AppId,
		WorkspaceSlug: wsSlug,
		AppSlug:       appSlug,
		AppLabel:      appLabel,
		UserID:        sub.UserId,
		Username:      username,
		PlanID:        sub.PlanId,
		PlanCode:      sub.PlanCode,
		PlanName:      sub.PlanName,
		PriceMonth:    priceMonth,
		Status:        sub.Status,
		PeriodStart:   sub.PeriodStart.Format("Y-m-d H:i:s"),
		PeriodEnd:     sub.PeriodEnd.Format("Y-m-d H:i:s"),
		DaysLeft:      calcDaysLeft(sub.PeriodEnd),
		OveragePayg:   sub.OveragePayg,
		AutoRenew:     sub.AutoRenew,
		PaidMicro:     sub.PaidMicro,
		Quota:         quota,
		Today:         s.meter.GetTodayUsage(ctx, sub.UserId, sub.AppId),
		PeriodUsage:   periodUsage,
	}
}

func (s *Service) loadPlanPriceMap(ctx context.Context) map[int64]int64 {
	var plans []*entity.BillingPlans
	_ = dao.BillingPlans.Ctx(ctx).Scan(&plans)
	out := make(map[int64]int64, len(plans))
	for _, p := range plans {
		out[p.Id] = p.PriceMonthMicro
	}
	return out
}

// GetAppSubscription 查询单个应用的生效套餐订阅详情及本周期已用进度（校验调用方为应用归属空间所有者或超管）。
func (s *Service) GetAppSubscription(ctx context.Context, appID int64) (*AppSubscriptionView, error) {
	if appID <= 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "无效的应用 ID")
	}
	var appRec *entity.Apps
	if err := dao.Apps.Ctx(ctx).Where(do.Apps{Id: appID}).Scan(&appRec); err != nil || appRec == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标应用不存在")
	}
	var ws *entity.Workspaces
	_ = dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Id: appRec.WorkspaceId}).Scan(&ws)
	wsSlug := ""
	if ws != nil {
		wsSlug = ws.Slug
	}
	sub, err := s.loadAndEnsureAppActiveSub(ctx, appID)
	if err != nil || sub == nil {
		return nil, err
	}
	priceMap := s.loadPlanPriceMap(ctx)
	view := s.buildAppSubscriptionView(ctx, sub, appRec, wsSlug, "", priceMap)
	return &view, nil
}

// ListUserAppSubscriptions 列出指定用户所拥有工作空间下全部应用的当前生效套餐订阅与用量进度。
func (s *Service) ListUserAppSubscriptions(ctx context.Context, userID, filterAppID int64) ([]AppSubscriptionView, error) {
	if userID <= 0 {
		return []AppSubscriptionView{}, nil
	}
	var wsList []*entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{OwnerUserId: userID}).Scan(&wsList); err != nil {
		return nil, gerror.Wrap(err, "查询用户工作空间失败")
	}
	if len(wsList) == 0 {
		return []AppSubscriptionView{}, nil
	}
	wsMap := make(map[int64]string, len(wsList))
	wsIDs := make([]int64, 0, len(wsList))
	for _, ws := range wsList {
		wsMap[ws.Id] = ws.Slug
		wsIDs = append(wsIDs, ws.Id)
	}

	appQuery := dao.Apps.Ctx(ctx).WhereIn(dao.Apps.Columns().WorkspaceId, wsIDs)
	if filterAppID > 0 {
		appQuery = appQuery.Where(do.Apps{Id: filterAppID})
	}
	var apps []*entity.Apps
	if err := appQuery.OrderDesc(dao.Apps.Columns().Id).Scan(&apps); err != nil {
		return nil, gerror.Wrap(err, "查询用户名下应用列表失败")
	}
	priceMap := s.loadPlanPriceMap(ctx)
	out := make([]AppSubscriptionView, 0, len(apps))
	for _, a := range apps {
		sub, err := s.loadAndEnsureAppActiveSub(ctx, a.Id)
		if err != nil || sub == nil {
			continue
		}
		out = append(out, s.buildAppSubscriptionView(ctx, sub, a, wsMap[a.WorkspaceId], "", priceMap))
	}
	return out, nil
}

// resolveOwnedAppForBilling 校验目标应用归属当前用户所拥有工作空间（防止非所有者误扣空间所有者余额）。
func (s *Service) resolveOwnedAppForBilling(ctx context.Context, userID, appID int64, isSuperAdmin bool) (*entity.Apps, *entity.Workspaces, error) {
	if appID <= 0 {
		return nil, nil, gerror.NewCode(gcode.CodeValidationFailed, "无效的应用 ID")
	}
	var appRec *entity.Apps
	if err := dao.Apps.Ctx(ctx).Where(do.Apps{Id: appID}).Scan(&appRec); err != nil || appRec == nil {
		return nil, nil, gerror.NewCode(gcode.CodeNotFound, "目标应用不存在")
	}
	var ws *entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Id: appRec.WorkspaceId}).Scan(&ws); err != nil || ws == nil {
		return nil, nil, gerror.NewCode(gcode.CodeNotFound, "应用所属工作空间不存在")
	}
	if !isSuperAdmin && ws.OwnerUserId != userID {
		return nil, nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅应用所属工作空间所有者可变更应用套餐配置")
	}
	return appRec, ws, nil
}

// CalcPlanChangeSettlement 计算应用套餐变更（升级或降级）时的原套餐剩余残值、本次净扣款与应退差额（微元）。
// 规则：原套餐按剩余秒数占比线性折算残值，目标套餐重开新 30 天周期，残值多退少补。
func CalcPlanChangeSettlement(curPaidMicro int64, periodStart, periodEnd, now time.Time, targetPriceMicro int64) (residualMicro, chargedMicro, refundMicro int64) {
	if curPaidMicro > 0 && !periodStart.IsZero() && !periodEnd.IsZero() {
		totalDur := periodEnd.Sub(periodStart).Seconds()
		remDur := periodEnd.Sub(now).Seconds()
		if totalDur > 0 && remDur > 0 {
			ratio := remDur / totalDur
			if ratio > 1 {
				ratio = 1
			}
			residualMicro = int64(math.Floor(float64(curPaidMicro) * ratio))
		}
	}
	delta := targetPriceMicro - residualMicro
	if delta > 0 {
		chargedMicro = delta
	} else if delta < 0 {
		refundMicro = -delta
	}
	return residualMicro, chargedMicro, refundMicro
}

// refundPlanBalanceTx 在事务内将套餐降级/退订折算差额退还至用户正式余额并记录不可变退费流水。
func (s *Service) refundPlanBalanceTx(ctx context.Context, tx gdb.TX, ownerUserID, operatorUserID, refundMicro int64, refKey, remark string) error {
	if refundMicro <= 0 {
		return nil
	}
	var acct *entity.UserBillingAccounts
	if err := dao.UserBillingAccounts.Ctx(ctx).TX(tx).
		Where(do.UserBillingAccounts{UserId: ownerUserID}).
		LockUpdate().
		Scan(&acct); err != nil || acct == nil {
		return gerror.New("锁定个人计费账户失败")
	}
	newBal := acct.BalanceMicro + refundMicro
	if _, err := dao.UserBillingAccounts.Ctx(ctx).TX(tx).
		Where(do.UserBillingAccounts{Id: acct.Id}).
		Data(do.UserBillingAccounts{BalanceMicro: newBal}).
		Update(); err != nil {
		return err
	}
	_, err := dao.BillingLedger.Ctx(ctx).TX(tx).Data(do.BillingLedger{
		UserId:               ownerUserID,
		EntryType:            LedgerTypePlanRefund,
		AmountMicro:          refundMicro,
		FreeCreditDeltaMicro: 0,
		BalanceAfterMicro:    newBal,
		FreeCreditAfterMicro: acct.FreeCreditMicro,
		RefKey:               refKey,
		OperatorUserId:       operatorUserID,
		Remark:               remark,
	}).Insert()
	return err
}

// SubscribeAppPlanResult 表示应用套餐升级或降级后的结果摘要（含本次净扣款或差额退还金额）。
type SubscribeAppPlanResult struct {
	Subscription *AppSubscriptionView
	ChargedMicro int64
	RefundMicro  int64
}

// SubscribeAppPlan 为指定应用升级或降级包月套餐（支持任意公开启用档位互切：升级按原套餐剩余天数抵扣差价，降级将剩余残值差额退还至余额）。
func (s *Service) SubscribeAppPlan(ctx context.Context, operatorUserID int64, isSuperAdmin bool, in SubscribeAppPlanInput) (*SubscribeAppPlanResult, error) {
	if in.AppID <= 0 || in.PlanID <= 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "请选择有效的应用与目标套餐")
	}
	appRec, ws, err := s.resolveOwnedAppForBilling(ctx, operatorUserID, in.AppID, isSuperAdmin)
	if err != nil {
		return nil, err
	}
	ownerUserID := ws.OwnerUserId
	appLabel := ws.Slug + "/" + appRec.Slug

	var plan *entity.BillingPlans
	if err := dao.BillingPlans.Ctx(ctx).Where(do.BillingPlans{Id: in.PlanID}).Scan(&plan); err != nil || plan == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标套餐不存在")
	}
	if !plan.IsEnabled || (!isSuperAdmin && !plan.IsPublic) {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "该套餐暂未开放自助选用")
	}
	if _, err := s.EnsureAccount(ctx, ownerUserID); err != nil {
		return nil, err
	}

	// 确保当前应用已有最新生效状态（处理到期自动回落）
	if _, err := s.loadAndEnsureAppActiveSub(ctx, appRec.Id); err != nil {
		return nil, err
	}
	// 若目标为免费套餐，校验非超管账号的免费套餐应用数上限（防通过付费新建再降级绕过上限）
	if IsFreePlan(plan) {
		if err := s.CheckUserFreePlanQuotaForDowngrade(ctx, ownerUserID, ws.Id, appRec.Id, isSuperAdmin); err != nil {
			return nil, err
		}
	}

	now := time.Now()
	periodEnd := now.AddDate(0, 0, defaultPlanDurationDays)
	quotaBytes, _ := json.Marshal(planQuotaFromEntity(plan))
	refKey := fmt.Sprintf("plan:%s:app%d:%d", plan.Code, appRec.Id, now.UnixNano())
	autoRenew := in.AutoRenew
	if plan.PriceMonthMicro == 0 {
		autoRenew = true
	}

	var (
		chargedMicro int64
		refundMicro  int64
		changeAction = "subscribe"
	)

	err = dao.AppSubscriptions.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		var curSub *entity.AppSubscriptions
		_ = dao.AppSubscriptions.Ctx(ctx).TX(tx).
			Where(do.AppSubscriptions{AppId: appRec.Id, Status: SubStatusActive}).
			LockUpdate().
			Scan(&curSub)

		if curSub != nil && curSub.PeriodEnd != nil && now.After(curSub.PeriodEnd.Time) {
			if _, err := dao.AppSubscriptions.Ctx(ctx).TX(tx).
				Where(do.AppSubscriptions{Id: curSub.Id}).
				Data(do.AppSubscriptions{Status: SubStatusExpired}).
				Update(); err != nil {
				return err
			}
			curSub = nil
		}

		// 若已在同档生效中则拒绝重复购买；支持向更高档升级（补差价）及向更低档降级（退差价）
		var (
			curPaidMicro   int64
			curPeriodStart time.Time
			curPeriodEnd   time.Time
		)
		if curSub != nil {
			if curSub.PlanId == plan.Id {
				return gerror.NewCode(gcode.CodeBusinessValidationFailed, "该应用当前已处于所选套餐生效期内，无需重复切换")
			}
			var curPlan *entity.BillingPlans
			_ = dao.BillingPlans.Ctx(ctx).TX(tx).Where(do.BillingPlans{Id: curSub.PlanId}).Scan(&curPlan)
			if curPlan != nil {
				if plan.PriceMonthMicro > curPlan.PriceMonthMicro {
					changeAction = "upgrade"
				} else if plan.PriceMonthMicro < curPlan.PriceMonthMicro {
					changeAction = "downgrade"
				}
			}
			curPaidMicro = curSub.PaidMicro
			if curSub.PeriodStart != nil {
				curPeriodStart = curSub.PeriodStart.Time
			}
			if curSub.PeriodEnd != nil {
				curPeriodEnd = curSub.PeriodEnd.Time
			}
			if _, err := dao.AppSubscriptions.Ctx(ctx).TX(tx).
				Where(do.AppSubscriptions{Id: curSub.Id}).
				Data(do.AppSubscriptions{Status: SubStatusCancelled}).
				Update(); err != nil {
				return err
			}
		}

		residualMicro, netCharge, netRefund := CalcPlanChangeSettlement(curPaidMicro, curPeriodStart, curPeriodEnd, now, plan.PriceMonthMicro)
		if netCharge > 0 {
			chargedMicro = netCharge
			remark := fmt.Sprintf("应用「%s」开通包月套餐「%s」（30天）", appLabel, plan.Name)
			if curSub != nil && residualMicro > 0 {
				verb := "升级"
				if changeAction == "downgrade" {
					verb = "降级"
				}
				remark = fmt.Sprintf("应用「%s」%s套餐「%s → %s」（已抵扣原套餐剩余 ¥%.2f）", appLabel, verb, curSub.PlanName, plan.Name, float64(residualMicro)/1e6)
			} else if curSub != nil {
				remark = fmt.Sprintf("应用「%s」切换套餐「%s → %s」（30天）", appLabel, curSub.PlanName, plan.Name)
			}
			if err := s.deductPlanFeeTx(ctx, tx, ownerUserID, operatorUserID, chargedMicro, refKey, remark); err != nil {
				return err
			}
		} else if netRefund > 0 {
			refundMicro = netRefund
			oldName := ""
			if curSub != nil {
				oldName = curSub.PlanName
			}
			remark := fmt.Sprintf("应用「%s」降级套餐「%s → %s」（差额按剩余天数折算退还余额）", appLabel, oldName, plan.Name)
			refundRefKey := fmt.Sprintf("plan_downgrade_refund:%s:app%d:%d", plan.Code, appRec.Id, now.UnixNano())
			if err := s.refundPlanBalanceTx(ctx, tx, ownerUserID, operatorUserID, refundMicro, refundRefKey, remark); err != nil {
				return err
			}
		}

		_, err := dao.AppSubscriptions.Ctx(ctx).TX(tx).Data(do.AppSubscriptions{
			AppId:             appRec.Id,
			UserId:            ownerUserID,
			PlanId:            plan.Id,
			PlanCode:          plan.Code,
			PlanName:          plan.Name,
			Status:            SubStatusActive,
			PeriodStart:       gtime.New(now),
			PeriodEnd:         gtime.New(periodEnd),
			OveragePayg:       in.OveragePayg,
			AutoRenew:         autoRenew,
			PaidMicro:         plan.PriceMonthMicro,
			QuotaSnapshotJson: string(quotaBytes),
		}).Insert()
		return err
	})
	if err != nil {
		return nil, err
	}

	s.meter.InvalidateAppSubscriptionCache(appRec.Id)
	s.meter.InvalidateUserCache(ownerUserID)
	s.SyncAppPGRoleLoginByID(ctx, appRec.Id)
	audit.Record(ctx, "billing.app_subscription."+changeAction, "app_subscription", fmt.Sprintf("app%d(%s)/%s", appRec.Id, appLabel, plan.Code), map[string]any{
		"app_id":        appRec.Id,
		"plan_id":       plan.Id,
		"plan_code":     plan.Code,
		"overage_payg":  in.OveragePayg,
		"auto_renew":    autoRenew,
		"charged_micro": chargedMicro,
		"refund_micro":  refundMicro,
	})
	subView, err := s.GetAppSubscription(ctx, appRec.Id)
	if err != nil {
		return nil, err
	}
	return &SubscribeAppPlanResult{
		Subscription: subView,
		ChargedMicro: chargedMicro,
		RefundMicro:  refundMicro,
	}, nil
}

// UpdateAppSubscriptionSettings 实时更新指定应用当前生效套餐的「超额转按量」与「自动续费」开关。
func (s *Service) UpdateAppSubscriptionSettings(ctx context.Context, operatorUserID int64, isSuperAdmin bool, appID int64, overagePayg, autoRenew bool) (*AppSubscriptionView, error) {
	appRec, ws, err := s.resolveOwnedAppForBilling(ctx, operatorUserID, appID, isSuperAdmin)
	if err != nil {
		return nil, err
	}
	sub, err := s.loadAndEnsureAppActiveSub(ctx, appRec.Id)
	if err != nil || sub == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "未找到该应用的生效套餐")
	}
	if sub.PlanCode == FreePlanCode {
		autoRenew = true
	}
	if _, err = dao.AppSubscriptions.Ctx(ctx).
		Where(do.AppSubscriptions{Id: sub.Id}).
		Data(do.AppSubscriptions{
			OveragePayg: overagePayg,
			AutoRenew:   autoRenew,
		}).Update(); err != nil {
		return nil, gerror.Wrap(err, "更新应用套餐超额开关失败")
	}
	s.meter.InvalidateAppSubscriptionCache(appRec.Id)
	s.meter.InvalidateUserCache(ws.OwnerUserId)
	s.SyncAppPGRoleLoginByID(ctx, appRec.Id)
	audit.Record(ctx, "billing.app_subscription.settings", "app_subscription", fmt.Sprintf("app%d(%s/%s)", appRec.Id, ws.Slug, appRec.Slug), map[string]any{
		"app_id":       appRec.Id,
		"overage_payg": overagePayg,
		"auto_renew":   autoRenew,
	})
	return s.GetAppSubscription(ctx, appRec.Id)
}

// DowngradeAppSubscriptionToFree 退订指定应用的付费套餐，按剩余天数折算退还至个人账户余额，并立即切换回默认「免费版」（平台不存在无套餐/纯按量模式）。
func (s *Service) DowngradeAppSubscriptionToFree(ctx context.Context, operatorUserID int64, isSuperAdmin bool, appID int64) (int64, *AppSubscriptionView, error) {
	appRec, ws, err := s.resolveOwnedAppForBilling(ctx, operatorUserID, appID, isSuperAdmin)
	if err != nil {
		return 0, nil, err
	}
	ownerUserID := ws.OwnerUserId
	appLabel := ws.Slug + "/" + appRec.Slug

	sub, err := s.loadAndEnsureAppActiveSub(ctx, appRec.Id)
	if err != nil || sub == nil {
		return 0, nil, gerror.NewCode(gcode.CodeNotFound, "未找到该应用的生效套餐")
	}
	freePlan, err := s.findDefaultFreePlan(ctx)
	if err != nil {
		return 0, nil, err
	}
	if sub.PlanId == freePlan.Id || sub.PlanCode == FreePlanCode {
		return 0, nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "该应用当前已处于免费版套餐，无需退订")
	}
	// 退订切回免费版时校验非超管账号的免费套餐应用数上限
	if err := s.CheckUserFreePlanQuotaForDowngrade(ctx, ownerUserID, ws.Id, appRec.Id, isSuperAdmin); err != nil {
		return 0, nil, err
	}

	now := time.Now()
	periodEnd := now.AddDate(0, 0, defaultPlanDurationDays)
	freeQuotaBytes, _ := json.Marshal(planQuotaFromEntity(freePlan))

	var (
		periodStart time.Time
		periodEndAt time.Time
	)
	if sub.PeriodStart != nil {
		periodStart = sub.PeriodStart.Time
	}
	if sub.PeriodEnd != nil {
		periodEndAt = sub.PeriodEnd.Time
	}
	_, _, refundMicro := CalcPlanChangeSettlement(sub.PaidMicro, periodStart, periodEndAt, now, 0)

	err = dao.AppSubscriptions.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		if _, err := dao.AppSubscriptions.Ctx(ctx).TX(tx).
			Where(do.AppSubscriptions{Id: sub.Id}).
			Data(do.AppSubscriptions{Status: SubStatusCancelled}).
			Update(); err != nil {
			return err
		}
		if refundMicro > 0 {
			if _, err := s.EnsureAccount(ctx, ownerUserID); err != nil {
				return err
			}
			refKey := fmt.Sprintf("plan_refund:appsub%d:%d", sub.Id, now.UnixNano())
			remark := fmt.Sprintf("应用「%s」退订套餐「%s」切回免费版，按剩余天数折算退还", appLabel, sub.PlanName)
			if err := s.refundPlanBalanceTx(ctx, tx, ownerUserID, operatorUserID, refundMicro, refKey, remark); err != nil {
				return err
			}
		}

		// 立即切回默认免费版（保留原超额转按量开关设置）
		_, err := dao.AppSubscriptions.Ctx(ctx).TX(tx).Data(do.AppSubscriptions{
			AppId:             appRec.Id,
			UserId:            ownerUserID,
			PlanId:            freePlan.Id,
			PlanCode:          freePlan.Code,
			PlanName:          freePlan.Name,
			Status:            SubStatusActive,
			PeriodStart:       gtime.New(now),
			PeriodEnd:         gtime.New(periodEnd),
			OveragePayg:       sub.OveragePayg,
			AutoRenew:         true,
			PaidMicro:         0,
			QuotaSnapshotJson: string(freeQuotaBytes),
		}).Insert()
		return err
	})
	if err != nil {
		return 0, nil, gerror.Wrap(err, "退订应用付费套餐失败")
	}

	s.meter.InvalidateAppSubscriptionCache(appRec.Id)
	s.meter.InvalidateUserCache(ownerUserID)
	s.SyncAppPGRoleLoginByID(ctx, appRec.Id)
	audit.Record(ctx, "billing.app_subscription.downgrade_free", "app_subscription", fmt.Sprintf("app%d(%s)/%s", appRec.Id, appLabel, sub.PlanCode), map[string]any{
		"app_id":          appRec.Id,
		"subscription_id": sub.Id,
		"refund_micro":    refundMicro,
	})
	newSub, err := s.GetAppSubscription(ctx, appRec.Id)
	return refundMicro, newSub, err
}

// AdminSavePlan 由超管创建或修改包月套餐模板（价格、状态与十四项配额）。
func (s *Service) AdminSavePlan(ctx context.Context, operatorUserID int64, in SavePlanInput) (*PlanView, error) {
	code := strings.ToLower(strings.TrimSpace(in.Code))
	name := strings.TrimSpace(in.Name)
	if code == "" || name == "" {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "套餐编码与名称不能为空")
	}
	if in.PriceMonthMicro < 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "套餐月价不能为负数")
	}
	if in.QuotaMonthlyVCPUSec < 0 || in.QuotaMonthlyGBs < 0 || in.QuotaMonthlyInvocations < 0 || in.QuotaMonthlyFnEgressMB < 0 ||
		in.QuotaDBStorageMB < 0 || in.QuotaDailyRU < 0 || in.QuotaDailyWU < 0 ||
		in.QuotaDBCollections < 0 || in.QuotaDBIndexes < 0 ||
		in.QuotaCloudStorageMB < 0 || in.QuotaMonthlyStorageDownloadOps < 0 || in.QuotaMonthlyStorageUploadOps < 0 ||
		in.QuotaMonthlyStorageEgressMB < 0 || in.QuotaStaticStorageMB < 0 || in.QuotaMonthlyStaticEgressMB < 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "套餐配额不能为负数")
	}

	data := do.BillingPlans{
		Code:                           code,
		Name:                           name,
		Description:                    strings.TrimSpace(in.Description),
		PriceMonthMicro:                in.PriceMonthMicro,
		SortOrder:                      in.SortOrder,
		IsPublic:                       in.IsPublic,
		IsEnabled:                      in.IsEnabled,
		QuotaMonthlyVcpuSec:            in.QuotaMonthlyVCPUSec,
		QuotaMonthlyGbs:                in.QuotaMonthlyGBs,
		QuotaMonthlyInvocations:        in.QuotaMonthlyInvocations,
		QuotaMonthlyFnEgressMb:         in.QuotaMonthlyFnEgressMB,
		QuotaDbStorageMb:               in.QuotaDBStorageMB,
		QuotaDailyRu:                   in.QuotaDailyRU,
		QuotaDailyWu:                   in.QuotaDailyWU,
		QuotaDbCollections:             in.QuotaDBCollections,
		QuotaDbIndexes:                 in.QuotaDBIndexes,
		QuotaCloudStorageMb:            in.QuotaCloudStorageMB,
		QuotaMonthlyStorageDownloadOps: in.QuotaMonthlyStorageDownloadOps,
		QuotaMonthlyStorageUploadOps:   in.QuotaMonthlyStorageUploadOps,
		QuotaMonthlyStorageEgressMb:    in.QuotaMonthlyStorageEgressMB,
		QuotaStaticStorageMb:           in.QuotaStaticStorageMB,
		QuotaMonthlyStaticEgressMb:     in.QuotaMonthlyStaticEgressMB,
		AllowPgDirect:                  in.AllowPGDirect,
	}

	var targetID int64
	if in.Id > 0 {
		if _, err := dao.BillingPlans.Ctx(ctx).Where(do.BillingPlans{Id: in.Id}).Data(data).Update(); err != nil {
			return nil, gerror.Wrap(err, "更新包月套餐模板失败")
		}
		targetID = in.Id
	} else {
		var exists *entity.BillingPlans
		_ = dao.BillingPlans.Ctx(ctx).Where(do.BillingPlans{Code: code}).Scan(&exists)
		if exists != nil {
			return nil, gerror.NewCodef(gcode.CodeValidationFailed, "套餐编码 %q 已存在", code)
		}
		id, err := dao.BillingPlans.Ctx(ctx).Data(data).InsertAndGetId()
		if err != nil {
			return nil, gerror.Wrap(err, "创建包月套餐模板失败")
		}
		targetID = id
	}

	var saved *entity.BillingPlans
	if err := dao.BillingPlans.Ctx(ctx).Where(do.BillingPlans{Id: targetID}).Scan(&saved); err != nil || saved == nil {
		return nil, gerror.New("读取保存后的套餐模板失败")
	}
	s.meter.InvalidateHighestPlanCache()
	audit.Record(ctx, "billing.plan.save", "billing_plan", code, map[string]any{
		"operator_id":       operatorUserID,
		"plan_id":           targetID,
		"price_month_micro": in.PriceMonthMicro,
		"is_enabled":        in.IsEnabled,
	})
	view := toPlanView(saved)
	return &view, nil
}

// AdminListAppSubscriptions 超管查看全平台全部未删除应用的当前生效套餐列表（支持按应用名/空间名/用户名筛选）。
func (s *Service) AdminListAppSubscriptions(ctx context.Context, keyword string) ([]AppSubscriptionView, error) {
	var apps []*entity.Apps
	if err := dao.Apps.Ctx(ctx).OrderDesc(dao.Apps.Columns().Id).Scan(&apps); err != nil {
		return nil, gerror.Wrap(err, "查询全平台应用列表失败")
	}
	if len(apps) == 0 {
		return []AppSubscriptionView{}, nil
	}

	var wsList []*entity.Workspaces
	_ = dao.Workspaces.Ctx(ctx).Scan(&wsList)
	wsByID := make(map[int64]*entity.Workspaces, len(wsList))
	for _, ws := range wsList {
		wsByID[ws.Id] = ws
	}

	var users []*entity.Users
	_ = dao.Users.Ctx(ctx).Scan(&users)
	userByID := make(map[int64]*entity.Users, len(users))
	for _, u := range users {
		userByID[u.Id] = u
	}

	priceMap := s.loadPlanPriceMap(ctx)
	kw := strings.ToLower(strings.TrimSpace(keyword))

	out := make([]AppSubscriptionView, 0, len(apps))
	for _, a := range apps {
		ws := wsByID[a.WorkspaceId]
		wsSlug := ""
		username := ""
		if ws != nil {
			wsSlug = ws.Slug
			if u := userByID[ws.OwnerUserId]; u != nil {
				username = u.Username
			}
		}
		if kw != "" {
			match := strings.Contains(strings.ToLower(a.Slug), kw) ||
				strings.Contains(strings.ToLower(wsSlug), kw) ||
				strings.Contains(strings.ToLower(username), kw)
			if !match {
				continue
			}
		}
		sub, err := s.loadAndEnsureAppActiveSub(ctx, a.Id)
		if err != nil || sub == nil {
			continue
		}
		out = append(out, s.buildAppSubscriptionView(ctx, sub, a, wsSlug, username, priceMap))
	}
	return out, nil
}

// AdminAssignAppSubscription 由超管直接为指定应用分配/切换包月套餐（不扣余额；不存在无套餐选项，必须指定有效套餐 ID）。
func (s *Service) AdminAssignAppSubscription(ctx context.Context, operatorUserID, targetAppID int64, in AdminAssignAppSubscriptionInput) (*AppSubscriptionView, error) {
	if targetAppID <= 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "目标应用 ID 不合法")
	}
	if in.PlanID <= 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "所有应用必须绑定一个有效套餐（不支持无套餐纯按量模式）")
	}

	var appRec *entity.Apps
	if err := dao.Apps.Ctx(ctx).Where(do.Apps{Id: targetAppID}).Scan(&appRec); err != nil || appRec == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标应用不存在")
	}
	var ws *entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Id: appRec.WorkspaceId}).Scan(&ws); err != nil || ws == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标应用所属工作空间不存在")
	}

	var plan *entity.BillingPlans
	if err := dao.BillingPlans.Ctx(ctx).Where(do.BillingPlans{Id: in.PlanID}).Scan(&plan); err != nil || plan == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标套餐不存在")
	}
	days := in.DurationDays
	if days <= 0 {
		days = defaultPlanDurationDays
	}
	if days > 3650 {
		days = 3650
	}
	now := time.Now()
	periodEnd := now.AddDate(0, 0, days)
	quotaBytes, _ := json.Marshal(planQuotaFromEntity(plan))
	autoRenew := plan.PriceMonthMicro == 0

	err := dao.AppSubscriptions.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		if _, err := dao.AppSubscriptions.Ctx(ctx).TX(tx).
			Where(do.AppSubscriptions{AppId: targetAppID, Status: SubStatusActive}).
			Data(do.AppSubscriptions{Status: SubStatusCancelled}).
			Update(); err != nil {
			return err
		}
		_, err := dao.AppSubscriptions.Ctx(ctx).TX(tx).Data(do.AppSubscriptions{
			AppId:             targetAppID,
			UserId:            ws.OwnerUserId,
			PlanId:            plan.Id,
			PlanCode:          plan.Code,
			PlanName:          plan.Name,
			Status:            SubStatusActive,
			PeriodStart:       gtime.New(now),
			PeriodEnd:         gtime.New(periodEnd),
			OveragePayg:       in.OveragePayg,
			AutoRenew:         autoRenew,
			PaidMicro:         0,
			QuotaSnapshotJson: string(quotaBytes),
		}).Insert()
		return err
	})
	if err != nil {
		return nil, gerror.Wrap(err, "分配应用套餐失败")
	}

	s.meter.InvalidateAppSubscriptionCache(targetAppID)
	s.meter.InvalidateUserCache(ws.OwnerUserId)
	s.SyncAppPGRoleLoginByID(ctx, targetAppID)
	audit.Record(ctx, "billing.app_subscription.admin_assign", "app_subscription", fmt.Sprintf("app%d(%s/%s)/%s", targetAppID, ws.Slug, appRec.Slug, plan.Code), map[string]any{
		"operator_id":   operatorUserID,
		"app_id":        targetAppID,
		"plan_id":       plan.Id,
		"duration_days": days,
		"overage_payg":  in.OveragePayg,
		"remark":        strings.TrimSpace(in.Remark),
	})
	return s.GetAppSubscription(ctx, targetAppID)
}
