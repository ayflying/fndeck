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
	// 个人套餐订阅状态
	SubStatusActive    = "active"
	SubStatusExpired   = "expired"
	SubStatusCancelled = "cancelled"

	defaultPlanDurationDays = 30
)

// PlanQuota 描述包月套餐包含的完整四大类十四项资源额度（与防刷上限相互独立）。
type PlanQuota struct {
	QuotaMonthlyGBs                float64 `json:"quota_monthly_gbs"`                  // 云函数月度资源使用量（GBs/月）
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

// SubscriptionView 表示个人账号当前生效的包月套餐订阅及本周期用量进度。
type SubscriptionView struct {
	Id          int64              `json:"id"`
	UserID      int64              `json:"user_id"`
	PlanID      int64              `json:"plan_id"`
	PlanCode    string             `json:"plan_code"`
	PlanName    string             `json:"plan_name"`
	Status      string             `json:"status"`
	PeriodStart string             `json:"period_start"`
	PeriodEnd   string             `json:"period_end"`
	DaysLeft    int                `json:"days_left"`
	OveragePayg bool               `json:"overage_payg"`
	AutoRenew   bool               `json:"auto_renew"`
	PaidMicro   int64              `json:"paid_micro"`
	Quota       PlanQuota          `json:"quota"`
	Today       TodayUsageSnapshot `json:"today"`
	PeriodUsage MonthUsageSnapshot `json:"period_usage"`
}

// ActivePlanBrief 用于账户概览与应用详情页轻量展示当前套餐标签。
type ActivePlanBrief struct {
	PlanID      int64  `json:"plan_id"`
	PlanCode    string `json:"plan_code"`
	PlanName    string `json:"plan_name"`
	PeriodEnd   string `json:"period_end"`
	OveragePayg bool   `json:"overage_payg"`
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

// SubscribePlanInput 表示个人用户开通或升配套餐的参数。
type SubscribePlanInput struct {
	PlanID      int64
	OveragePayg bool
	AutoRenew   bool
}

// AdminAssignSubscriptionInput 表示超管为指定用户人工分配或取消套餐的参数。
type AdminAssignSubscriptionInput struct {
	PlanID       int64 // 0 表示取消当前生效套餐切回纯按量
	DurationDays int   // 默认 30 天
	OveragePayg  bool
	Remark       string
}

func planQuotaFromEntity(p *entity.BillingPlans) PlanQuota {
	if p == nil {
		return PlanQuota{}
	}
	return PlanQuota{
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
	}
}

func parseQuotaSnapshot(raw string) PlanQuota {
	var q PlanQuota
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &q)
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

// GetUserSubscription 查询个人账号当前生效套餐订阅及本周期已用进度（无生效套餐或已到期返回 nil）。
func (s *Service) GetUserSubscription(ctx context.Context, userID int64) (*SubscriptionView, error) {
	if userID <= 0 {
		return nil, nil
	}
	sub, err := s.loadAndRefreshActiveSub(ctx, userID)
	if err != nil || sub == nil {
		return nil, err
	}

	quota := parseQuotaSnapshot(sub.QuotaSnapshotJson)
	now := time.Now()
	daysLeft := int(math.Ceil(sub.PeriodEnd.Time.Sub(now).Hours() / 24.0))
	if daysLeft < 0 {
		daysLeft = 0
	}

	periodUsage := s.meter.GetPeriodUsageForUser(ctx, userID, sub.PeriodStart.Time, sub.PeriodEnd.Time)
	periodUsage.DBCollections, periodUsage.DBIndexes = CountUserDBObjects(ctx, userID)

	return &SubscriptionView{
		Id:          sub.Id,
		UserID:      sub.UserId,
		PlanID:      sub.PlanId,
		PlanCode:    sub.PlanCode,
		PlanName:    sub.PlanName,
		Status:      sub.Status,
		PeriodStart: sub.PeriodStart.Format("Y-m-d H:i:s"),
		PeriodEnd:   sub.PeriodEnd.Format("Y-m-d H:i:s"),
		DaysLeft:    daysLeft,
		OveragePayg: sub.OveragePayg,
		AutoRenew:   sub.AutoRenew,
		PaidMicro:   sub.PaidMicro,
		Quota:       quota,
		Today:       s.meter.GetTodayUsage(ctx, userID, 0),
		PeriodUsage: periodUsage,
	}, nil
}

// GetActivePlanBrief 返回指定用户当前生效套餐的轻量摘要（供账户与列表视图展示）。
func (s *Service) GetActivePlanBrief(ctx context.Context, userID int64) *ActivePlanBrief {
	sub, err := s.loadAndRefreshActiveSub(ctx, userID)
	if err != nil || sub == nil {
		return nil
	}
	return &ActivePlanBrief{
		PlanID:      sub.PlanId,
		PlanCode:    sub.PlanCode,
		PlanName:    sub.PlanName,
		PeriodEnd:   sub.PeriodEnd.Format("Y-m-d H:i:s"),
		OveragePayg: sub.OveragePayg,
	}
}

// loadAndRefreshActiveSub 加载用户当前 active 订阅；若已超过 period_end 则顺手自动标为 expired。
func (s *Service) loadAndRefreshActiveSub(ctx context.Context, userID int64) (*entity.UserSubscriptions, error) {
	var sub *entity.UserSubscriptions
	if err := dao.UserSubscriptions.Ctx(ctx).
		Where(do.UserSubscriptions{UserId: userID, Status: SubStatusActive}).
		Scan(&sub); err != nil {
		return nil, gerror.Wrap(err, "查询用户当前订阅失败")
	}
	if sub == nil {
		return nil, nil
	}
	if sub.PeriodEnd != nil && time.Now().After(sub.PeriodEnd.Time) {
		_, _ = dao.UserSubscriptions.Ctx(ctx).
			Where(do.UserSubscriptions{Id: sub.Id}).
			Data(do.UserSubscriptions{Status: SubStatusExpired}).
			Update()
		s.meter.InvalidateUserCache(userID)
		return nil, nil
	}
	return sub, nil
}

// SubscribePlan 个人用户自助开通或升配包月套餐（扣减个人账户体验金/余额，记录不可变账本流水）。
func (s *Service) SubscribePlan(ctx context.Context, userID int64, in SubscribePlanInput) (*SubscriptionView, error) {
	if userID <= 0 || in.PlanID <= 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "请选择有效的包月套餐")
	}
	var plan *entity.BillingPlans
	if err := dao.BillingPlans.Ctx(ctx).Where(do.BillingPlans{Id: in.PlanID}).Scan(&plan); err != nil || plan == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标套餐不存在")
	}
	if !plan.IsEnabled || !plan.IsPublic {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "该套餐暂未开放自助开通")
	}
	if _, err := s.EnsureAccount(ctx, userID); err != nil {
		return nil, err
	}

	now := time.Now()
	periodEnd := now.AddDate(0, 0, defaultPlanDurationDays)
	quotaBytes, _ := json.Marshal(planQuotaFromEntity(plan))
	refKey := fmt.Sprintf("plan:%s:u%d:%d", plan.Code, userID, now.UnixNano())

	err := dao.UserSubscriptions.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		var curSub *entity.UserSubscriptions
		_ = dao.UserSubscriptions.Ctx(ctx).TX(tx).
			Where(do.UserSubscriptions{UserId: userID, Status: SubStatusActive}).
			LockUpdate().
			Scan(&curSub)

		if curSub != nil && curSub.PeriodEnd != nil && now.After(curSub.PeriodEnd.Time) {
			if _, err := dao.UserSubscriptions.Ctx(ctx).TX(tx).
				Where(do.UserSubscriptions{Id: curSub.Id}).
				Data(do.UserSubscriptions{Status: SubStatusExpired}).
				Update(); err != nil {
				return err
			}
			curSub = nil
		}

		// 若当前已在同档生效中则拒绝重复购买；若是付费套餐则仅支持升配至更高价档位（降配需先退订）
		var residualMicro int64
		if curSub != nil {
			if curSub.PlanId == plan.Id {
				return gerror.NewCode(gcode.CodeBusinessValidationFailed, "您当前已处于该套餐生效期内，无需重复开通")
			}
			var curPlan *entity.BillingPlans
			_ = dao.BillingPlans.Ctx(ctx).TX(tx).Where(do.BillingPlans{Id: curSub.PlanId}).Scan(&curPlan)
			if curPlan != nil && plan.PriceMonthMicro < curPlan.PriceMonthMicro {
				return gerror.NewCode(gcode.CodeBusinessValidationFailed, "周期内不支持直接降配至更低档位，如需切换请先退订当前套餐")
			}
			if curSub.PaidMicro > 0 && curSub.PeriodStart != nil && curSub.PeriodEnd != nil {
				totalDur := curSub.PeriodEnd.Time.Sub(curSub.PeriodStart.Time).Seconds()
				remDur := curSub.PeriodEnd.Time.Sub(now).Seconds()
				if totalDur > 0 && remDur > 0 {
					residualMicro = int64(math.Floor(float64(curSub.PaidMicro) * (remDur / totalDur)))
				}
			}
			if _, err := dao.UserSubscriptions.Ctx(ctx).TX(tx).
				Where(do.UserSubscriptions{Id: curSub.Id}).
				Data(do.UserSubscriptions{Status: SubStatusCancelled}).
				Update(); err != nil {
				return err
			}
		}

		payableMicro := plan.PriceMonthMicro - residualMicro
		if payableMicro < 0 {
			payableMicro = 0
		}

		if payableMicro > 0 {
			var acct *entity.UserBillingAccounts
			if err := dao.UserBillingAccounts.Ctx(ctx).TX(tx).
				Where(do.UserBillingAccounts{UserId: userID}).
				LockUpdate().
				Scan(&acct); err != nil || acct == nil {
				return gerror.New("锁定个人计费账户失败")
			}
			if acct.Status == AccountStatusFrozen {
				return gerror.NewCode(gcode.CodeBusinessValidationFailed, "账户已被冻结，暂无法开通套餐")
			}
			avail := acct.BalanceMicro + acct.FreeCreditMicro + acct.CreditLimitMicro
			if avail < payableMicro {
				return gerror.NewCodef(gcode.CodeBusinessValidationFailed, "账户可用额度不足（需 ¥%.2f，当前可用 ¥%.2f），请联系管理员补充额度", float64(payableMicro)/1e6, float64(avail)/1e6)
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

			remark := fmt.Sprintf("开通包月套餐「%s」（30天）", plan.Name)
			if curSub != nil && residualMicro > 0 {
				remark = fmt.Sprintf("升级包月套餐「%s → %s」（已抵扣原套餐剩余 ¥%.2f）", curSub.PlanName, plan.Name, float64(residualMicro)/1e6)
			}
			if _, err := dao.BillingLedger.Ctx(ctx).TX(tx).Data(do.BillingLedger{
				UserId:               userID,
				EntryType:            LedgerTypePlanPurchase,
				AmountMicro:          -balDeduct,
				FreeCreditDeltaMicro: -freeDeduct,
				BalanceAfterMicro:    newBal,
				FreeCreditAfterMicro: newFree,
				RefKey:               refKey,
				OperatorUserId:       userID,
				Remark:               remark,
			}).Insert(); err != nil {
				return err
			}
		}

		_, err := dao.UserSubscriptions.Ctx(ctx).TX(tx).Data(do.UserSubscriptions{
			UserId:            userID,
			PlanId:            plan.Id,
			PlanCode:          plan.Code,
			PlanName:          plan.Name,
			Status:            SubStatusActive,
			PeriodStart:       gtime.New(now),
			PeriodEnd:         gtime.New(periodEnd),
			OveragePayg:       in.OveragePayg,
			AutoRenew:         in.AutoRenew,
			PaidMicro:         plan.PriceMonthMicro,
			QuotaSnapshotJson: string(quotaBytes),
		}).Insert()
		return err
	})
	if err != nil {
		return nil, err
	}

	s.meter.InvalidateUserCache(userID)
	audit.Record(ctx, "billing.subscription.subscribe", "user_subscription", fmt.Sprintf("u%d/%s", userID, plan.Code), map[string]any{
		"plan_id":      plan.Id,
		"plan_code":    plan.Code,
		"overage_payg": in.OveragePayg,
		"auto_renew":   in.AutoRenew,
	})
	return s.GetUserSubscription(ctx, userID)
}

// UpdateSubscriptionSettings 实时更新当前生效套餐的“超额转按量”与“自动续费”开关。
func (s *Service) UpdateSubscriptionSettings(ctx context.Context, userID int64, overagePayg, autoRenew bool) (*SubscriptionView, error) {
	sub, err := s.loadAndRefreshActiveSub(ctx, userID)
	if err != nil {
		return nil, err
	}
	if sub == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "当前没有生效中的包月套餐")
	}
	if _, err = dao.UserSubscriptions.Ctx(ctx).
		Where(do.UserSubscriptions{Id: sub.Id}).
		Data(do.UserSubscriptions{
			OveragePayg: overagePayg,
			AutoRenew:   autoRenew,
		}).Update(); err != nil {
		return nil, gerror.Wrap(err, "更新套餐配置失败")
	}
	s.meter.InvalidateUserCache(userID)
	return s.GetUserSubscription(ctx, userID)
}

// CancelSubscription 退订当前生效套餐并按剩余有效天数折算退还至个人账户余额（切回纯按量付费）。
func (s *Service) CancelSubscription(ctx context.Context, userID int64) (int64, error) {
	sub, err := s.loadAndRefreshActiveSub(ctx, userID)
	if err != nil {
		return 0, err
	}
	if sub == nil {
		return 0, gerror.NewCode(gcode.CodeNotFound, "当前没有生效中的包月套餐")
	}

	now := time.Now()
	var refundMicro int64
	if sub.PaidMicro > 0 && sub.PeriodStart != nil && sub.PeriodEnd != nil {
		totalDur := sub.PeriodEnd.Time.Sub(sub.PeriodStart.Time).Seconds()
		remDur := sub.PeriodEnd.Time.Sub(now).Seconds()
		if totalDur > 0 && remDur > 0 {
			refundMicro = int64(math.Floor(float64(sub.PaidMicro) * (remDur / totalDur)))
		}
	}

	err = dao.UserSubscriptions.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		if _, err := dao.UserSubscriptions.Ctx(ctx).TX(tx).
			Where(do.UserSubscriptions{Id: sub.Id}).
			Data(do.UserSubscriptions{Status: SubStatusCancelled}).
			Update(); err != nil {
			return err
		}
		if refundMicro > 0 {
			if _, err := s.EnsureAccount(ctx, userID); err != nil {
				return err
			}
			var acct *entity.UserBillingAccounts
			if err := dao.UserBillingAccounts.Ctx(ctx).TX(tx).
				Where(do.UserBillingAccounts{UserId: userID}).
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
			if _, err := dao.BillingLedger.Ctx(ctx).TX(tx).Data(do.BillingLedger{
				UserId:               userID,
				EntryType:            LedgerTypePlanRefund,
				AmountMicro:          refundMicro,
				FreeCreditDeltaMicro: 0,
				BalanceAfterMicro:    newBal,
				FreeCreditAfterMicro: acct.FreeCreditMicro,
				RefKey:               fmt.Sprintf("plan_refund:sub%d:%d", sub.Id, now.UnixNano()),
				OperatorUserId:       userID,
				Remark:               fmt.Sprintf("退订包月套餐「%s」按剩余天数折算退还", sub.PlanName),
			}).Insert(); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, gerror.Wrap(err, "退订包月套餐失败")
	}

	s.meter.InvalidateUserCache(userID)
	audit.Record(ctx, "billing.subscription.cancel", "user_subscription", fmt.Sprintf("u%d/%s", userID, sub.PlanCode), map[string]any{
		"subscription_id": sub.Id,
		"refund_micro":    refundMicro,
	})
	return refundMicro, nil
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
	if in.QuotaMonthlyGBs < 0 || in.QuotaMonthlyInvocations < 0 || in.QuotaMonthlyFnEgressMB < 0 ||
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
	audit.Record(ctx, "billing.plan.save", "billing_plan", code, map[string]any{
		"operator_id":       operatorUserID,
		"plan_id":           targetID,
		"price_month_micro": in.PriceMonthMicro,
		"is_enabled":        in.IsEnabled,
	})
	view := toPlanView(saved)
	return &view, nil
}

// AdminAssignSubscription 由超管直接为指定用户分配/切换包月套餐（不扣余额，适合测试与线下协议开通；PlanID=0 表示取消套餐切回纯按量）。
func (s *Service) AdminAssignSubscription(ctx context.Context, operatorUserID, targetUserID int64, in AdminAssignSubscriptionInput) (*SubscriptionView, error) {
	if targetUserID <= 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "目标用户 ID 不合法")
	}
	var userRec *entity.Users
	if err := dao.Users.Ctx(ctx).Where(do.Users{Id: targetUserID}).Scan(&userRec); err != nil || userRec == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标用户不存在")
	}

	if in.PlanID <= 0 {
		_, err := dao.UserSubscriptions.Ctx(ctx).
			Where(do.UserSubscriptions{UserId: targetUserID, Status: SubStatusActive}).
			Data(do.UserSubscriptions{Status: SubStatusCancelled}).
			Update()
		if err != nil {
			return nil, gerror.Wrap(err, "取消用户生效套餐失败")
		}
		s.meter.InvalidateUserCache(targetUserID)
		audit.Record(ctx, "billing.subscription.admin_clear", "user_subscription", fmt.Sprintf("u%d", targetUserID), map[string]any{
			"operator_id": operatorUserID,
			"remark":      strings.TrimSpace(in.Remark),
		})
		return nil, nil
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

	err := dao.UserSubscriptions.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		if _, err := dao.UserSubscriptions.Ctx(ctx).TX(tx).
			Where(do.UserSubscriptions{UserId: targetUserID, Status: SubStatusActive}).
			Data(do.UserSubscriptions{Status: SubStatusCancelled}).
			Update(); err != nil {
			return err
		}
		_, err := dao.UserSubscriptions.Ctx(ctx).TX(tx).Data(do.UserSubscriptions{
			UserId:            targetUserID,
			PlanId:            plan.Id,
			PlanCode:          plan.Code,
			PlanName:          plan.Name,
			Status:            SubStatusActive,
			PeriodStart:       gtime.New(now),
			PeriodEnd:         gtime.New(periodEnd),
			OveragePayg:       in.OveragePayg,
			AutoRenew:         false,
			PaidMicro:         0,
			QuotaSnapshotJson: string(quotaBytes),
		}).Insert()
		return err
	})
	if err != nil {
		return nil, gerror.Wrap(err, "分配用户套餐失败")
	}

	s.meter.InvalidateUserCache(targetUserID)
	audit.Record(ctx, "billing.subscription.admin_assign", "user_subscription", fmt.Sprintf("u%d/%s", targetUserID, plan.Code), map[string]any{
		"operator_id":   operatorUserID,
		"plan_id":       plan.Id,
		"duration_days": days,
		"overage_payg":  in.OveragePayg,
		"remark":        strings.TrimSpace(in.Remark),
	})
	return s.GetUserSubscription(ctx, targetUserID)
}
