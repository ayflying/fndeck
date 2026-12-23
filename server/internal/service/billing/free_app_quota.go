package billing

import (
	"context"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/policy"
)

// IsFreePlan 判断指定套餐是否为免费套餐（月费 <= 0）；收费套餐不受用户组 max_apps 数量上限限制。
func IsFreePlan(plan *entity.BillingPlans) bool {
	return plan != nil && plan.PriceMonthMicro <= 0
}

// countFreeAppsFromSnapshots 纯函数：根据应用列表、活跃订阅与套餐月费映射，统计当前处于免费套餐的应用数量。
// excludeAppID > 0 时排除该应用本身（用于已有应用变更套餐时统计“除本应用外”的其他免费应用数）。
func countFreeAppsFromSnapshots(
	apps []*entity.Apps,
	activeSubs []*entity.AppSubscriptions,
	planPriceByID map[int64]int64,
	excludeAppID int64,
) int {
	subByApp := make(map[int64]*entity.AppSubscriptions, len(activeSubs))
	for _, sub := range activeSubs {
		if sub != nil && sub.AppId > 0 {
			subByApp[sub.AppId] = sub
		}
	}
	freeCount := 0
	for _, a := range apps {
		if a == nil || a.Id <= 0 || a.Id == excludeAppID {
			continue
		}
		sub := subByApp[a.Id]
		if sub == nil {
			// 无生效订阅记录的存量应用默认按免费版计入
			freeCount++
			continue
		}
		if price, ok := planPriceByID[sub.PlanId]; ok {
			if price <= 0 {
				freeCount++
			}
			continue
		}
		// 套餐记录被清理时按编码兜底判断
		if sub.PlanCode == "" || sub.PlanCode == FreePlanCode {
			freeCount++
		}
	}
	return freeCount
}

// CountUserFreePlanApps 统计账号名下全部工作空间（可附带当前目标空间）中处于免费套餐的应用数量。
func (s *Service) CountUserFreePlanApps(ctx context.Context, ownerUserID int64, extraWorkspaceIDs []int64, excludeAppID int64) (int, error) {
	wsIDSet := make(map[int64]struct{})
	for _, id := range extraWorkspaceIDs {
		if id > 0 {
			wsIDSet[id] = struct{}{}
		}
	}
	if ownerUserID > 0 {
		var ownedWs []*entity.Workspaces
		if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{OwnerUserId: ownerUserID}).Scan(&ownedWs); err != nil {
			return 0, gerror.Wrap(err, "查询用户工作空间列表失败")
		}
		for _, ow := range ownedWs {
			if ow != nil && ow.Id > 0 {
				wsIDSet[ow.Id] = struct{}{}
			}
		}
	}
	if len(wsIDSet) == 0 {
		return 0, nil
	}
	wsIDs := make([]int64, 0, len(wsIDSet))
	for id := range wsIDSet {
		wsIDs = append(wsIDs, id)
	}

	var apps []*entity.Apps
	if err := dao.Apps.Ctx(ctx).WhereIn(dao.Apps.Columns().WorkspaceId, wsIDs).Scan(&apps); err != nil {
		return 0, gerror.Wrap(err, "查询账号名下应用列表失败")
	}
	if len(apps) == 0 {
		return 0, nil
	}

	appIDs := make([]int64, 0, len(apps))
	for _, a := range apps {
		if a != nil && a.Id > 0 && a.Id != excludeAppID {
			appIDs = append(appIDs, a.Id)
		}
	}
	if len(appIDs) == 0 {
		return 0, nil
	}

	var activeSubs []*entity.AppSubscriptions
	if err := dao.AppSubscriptions.Ctx(ctx).
		WhereIn(dao.AppSubscriptions.Columns().AppId, appIDs).
		Where(do.AppSubscriptions{Status: SubStatusActive}).
		Scan(&activeSubs); err != nil {
		return 0, gerror.Wrap(err, "查询应用生效套餐订阅失败")
	}

	var plans []*entity.BillingPlans
	if err := dao.BillingPlans.Ctx(ctx).Scan(&plans); err != nil {
		return 0, gerror.Wrap(err, "查询套餐档位列表失败")
	}
	planPriceByID := make(map[int64]int64, len(plans))
	for _, p := range plans {
		if p != nil && p.Id > 0 {
			planPriceByID[p.Id] = p.PriceMonthMicro
		}
	}

	return countFreeAppsFromSnapshots(apps, activeSubs, planPriceByID, excludeAppID), nil
}

// CheckFreePlanAppQuota 校验非超管账号的免费套餐应用数是否已达所属用户组上限（收费套餐应用不计入、不限制）。
func (s *Service) CheckFreePlanAppQuota(
	ctx context.Context,
	ownerUserID int64,
	maxFreeApps int,
	extraWorkspaceIDs []int64,
	excludeAppID int64,
) error {
	if maxFreeApps <= 0 {
		return nil
	}
	freeCount, err := s.CountUserFreePlanApps(ctx, ownerUserID, extraWorkspaceIDs, excludeAppID)
	if err != nil {
		return err
	}
	if freeCount >= maxFreeApps {
		if excludeAppID > 0 {
			return gerror.NewCodef(
				gcode.CodeNotAuthorized,
				"账号免费套餐应用数已达所属用户组上限（%d 个），无法将更多付费应用切换为免费版",
				maxFreeApps,
			)
		}
		return gerror.NewCodef(
			gcode.CodeNotAuthorized,
			"账号免费套餐应用数已达所属用户组上限（%d 个），如需继续新建请选择收费套餐",
			maxFreeApps,
		)
	}
	return nil
}

// CheckUserFreePlanQuotaForDowngrade 供付费套餐切换/退订回免费版时统一复用，防止绕过免费应用数上限。
func (s *Service) CheckUserFreePlanQuotaForDowngrade(ctx context.Context, ownerUserID, wsID, appID int64, isSuperAdmin bool) error {
	if isSuperAdmin || ownerUserID <= 0 {
		return nil
	}
	effPolicy, err := policy.ResolveUserPolicy(ctx, ownerUserID)
	if err != nil {
		return gerror.Wrap(err, "加载用户组配额策略失败")
	}
	if effPolicy == nil || effPolicy.MaxApps <= 0 {
		return nil
	}
	return s.CheckFreePlanAppQuota(ctx, ownerUserID, effPolicy.MaxApps, []int64{wsID}, appID)
}
