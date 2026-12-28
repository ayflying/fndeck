package billing

import (
	"context"
	"fmt"
	"strings"

	"github.com/gogf/gf/v2/frame/g"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/alert"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
	"github.com/ayflying/fndeck/server/internal/service/pgschema"
)

// IsAppPGDirectAllowed 判断指定应用当前生效套餐是否允许容器通过 DATABASE_URL 直连独立 PostgreSQL Schema。
// 规则：
//  1. 优先读取应用当前生效订阅关联的 billing_plans.allow_pg_direct（超管在套餐管理页热修改后立即生效）；
//  2. 若原套餐模板已被删除，回退读取订阅购买时保存的 quota_snapshot_json.allow_pg_direct；
//  3. 免费版套餐默认关闭（false），付费套餐默认开启（true），有效防止免费档绕过代理滥用直连。
func (s *Service) IsAppPGDirectAllowed(ctx context.Context, appID int64) bool {
	if appID <= 0 {
		return false
	}
	sub, err := s.loadAndEnsureAppActiveSub(ctx, appID)
	if err != nil || sub == nil {
		return false
	}
	if sub.PlanId > 0 {
		var plan *entity.BillingPlans
		if qErr := dao.BillingPlans.Ctx(ctx).Where(do.BillingPlans{Id: sub.PlanId}).Scan(&plan); qErr == nil && plan != nil {
			return plan.AllowPgDirect
		}
	}
	return parseQuotaSnapshot(sub.QuotaSnapshotJson).AllowPGDirect
}

// ShouldBlockAppPGLogin 判断应用专属 PG 角色是否应因欠费、冻结、套餐超限或防刷日总量超限而被封禁登录（NOLOGIN）。
// 注意：刻意不触发瞬时 QPS 限流，避免正常突发请求误杀持久直连会话。
func (s *Service) ShouldBlockAppPGLogin(ctx context.Context, ownerUserID, appID int64) (bool, *BlockReason) {
	if ownerUserID <= 0 || appID <= 0 {
		return false, nil
	}

	// 1. 独立防刷日总量护栏（仅检查日累计数据读写总量，跳过瞬时 QPS）
	antiCfg := CurrentAntiAbuseConfig()
	if antiCfg.Enabled {
		todayGlobal := s.meter.GetGlobalTodayUsage(ctx)
		if reason := CheckAntiAbuseDaily(antiCfg.Global, todayGlobal, "GLOBAL", "全平台", CheckKindDataWrite); reason != nil {
			return true, reason
		}
		todayUser := s.meter.GetTodayUsage(ctx, ownerUserID, 0)
		if reason := CheckAntiAbuseDaily(antiCfg.PerUser, todayUser, "USER", "单用户", CheckKindDataWrite); reason != nil {
			return true, reason
		}
	}

	cfg := CurrentConfig()
	if !cfg.Enabled {
		return false, nil
	}

	// 2. 账户欠费或冻结强制拦截
	if reason := s.meter.checkAccountEnforce(ctx, cfg, ownerUserID); reason != nil {
		return true, reason
	}

	// 3. 应用生效套餐数据层配额拦截（仅关闭「超额转按量」且 DB 容量/日 RU/日 WU 耗尽时封禁）
	if reason := s.meter.checkActiveSubscriptionOverage(ctx, ownerUserID, appID, CheckKindDataWrite, 0); reason != nil {
		return true, reason
	}
	if reason := s.meter.checkActiveSubscriptionOverage(ctx, ownerUserID, appID, CheckKindDataRead, 0); reason != nil {
		return true, reason
	}
	return false, nil
}

// SyncAppPGRoleLogin 对单个已开通独立 PG 的应用幂等对账其专属 PG 角色的 LOGIN / NOLOGIN 状态：
//   - 若应用正在跨节点池数据迁移冻结中，直接跳过不干涉；
//   - 仅当目标状态与 PG 实际 rolcanlogin 不一致时才执行 ALTER ROLE 与踢连接，避免无谓 DDL 负载；
//   - 封禁时同步清理 Hub 租户连接池并发送告警通知；欠费补足或额度重置后自动恢复 LOGIN。
func (s *Service) SyncAppPGRoleLogin(ctx context.Context, a *entity.Apps, ownerUserID int64) {
	if a == nil || !a.EnablePostgres || strings.TrimSpace(a.PgSchemaName) == "" || ownerUserID <= 0 {
		return
	}
	if migrationguard.IsAppDataFrozen(ctx, a.Id) {
		return
	}

	roleName := pgschema.RoleNameForApp(a.WorkspaceId, a.Id)
	if !pgschema.IsSafeIdentifier(roleName) {
		return
	}

	execDB, _, err := pgschema.ResolveExecPoolWithNodeID(ctx, a.PgNodeId, a.PgDsnCipher, false)
	if err != nil || execDB == nil {
		return
	}

	canLogin, exists, err := pgschema.GetRoleCanLogin(ctx, execDB, roleName)
	if err != nil || !exists {
		return
	}

	blocked, reason := s.ShouldBlockAppPGLogin(ctx, ownerUserID, a.Id)
	wantLogin := !blocked
	if canLogin == wantLogin {
		return
	}

	if err := pgschema.SetRoleLoginOnDB(ctx, execDB, roleName, wantLogin); err != nil {
		g.Log().Warningf(ctx, "同步应用 app_id=%d PG 角色 %s 登录状态(allow=%v)失败: %v", a.Id, roleName, wantLogin, err)
		return
	}

	if !wantLogin {
		pgschema.CloseTenantPool(a.PgDsnCipher)
		msg := "账户欠费或触发数据库配额上限，已自动暂停该应用 PostgreSQL 角色登录并断开现有直连会话"
		code := "PG_DIRECT_BLOCKED"
		if reason != nil {
			msg = fmt.Sprintf("%s；已自动暂停 PostgreSQL 角色 %s 登录并断开直连会话，恢复额度或次日重置后将自动解锁。", reason.Message, roleName)
			code = reason.Code
		}
		g.Log().Warningf(ctx, "应用 app_id=%d PG 角色 %s 已自动封禁登录: %s", a.Id, roleName, msg)
		alert.DispatchAsync(alert.EventPayload{
			UserID:     ownerUserID,
			EventType:  alert.EventBillingLimitExceeded,
			Severity:   alert.SeverityCritical,
			Title:      fmt.Sprintf("应用 #%d PostgreSQL 直连已自动暂停", a.Id),
			Content:    msg,
			ResourceID: fmt.Sprintf("app:%d:pg_login:%s", a.Id, code),
		})
	} else {
		g.Log().Infof(ctx, "应用 app_id=%d PG 角色 %s 额度/账户已恢复，已自动解除登录封禁", a.Id, roleName)
	}
}

// SyncAppPGRoleLoginByID 按应用 ID 即时同步其 PG 角色登录权限（供套餐升级、开启超额按量等场景调用）。
func (s *Service) SyncAppPGRoleLoginByID(ctx context.Context, appID int64) {
	if appID <= 0 {
		return
	}
	var a *entity.Apps
	if err := dao.Apps.Ctx(ctx).Where(do.Apps{Id: appID}).Scan(&a); err != nil || a == nil || !a.EnablePostgres {
		return
	}
	var ws *entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Id: a.WorkspaceId}).Scan(&ws); err != nil || ws == nil {
		return
	}
	s.SyncAppPGRoleLogin(ctx, a, ws.OwnerUserId)
}

// SyncUserPGRoleLogins 即时同步指定用户名下全部独立 PG 应用的角色登录状态（供欠费触发、管理员调账/解冻调用）。
func (s *Service) SyncUserPGRoleLogins(ctx context.Context, userID int64) {
	if userID <= 0 {
		return
	}
	var wsList []*entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{OwnerUserId: userID}).Scan(&wsList); err != nil || len(wsList) == 0 {
		return
	}
	wsIDs := make([]int64, 0, len(wsList))
	for _, ws := range wsList {
		wsIDs = append(wsIDs, ws.Id)
	}
	var apps []*entity.Apps
	if err := dao.Apps.Ctx(ctx).
		WhereIn(dao.Apps.Columns().WorkspaceId, wsIDs).
		Where(do.Apps{EnablePostgres: true}).
		Scan(&apps); err != nil || len(apps) == 0 {
		return
	}
	for _, a := range apps {
		s.SyncAppPGRoleLogin(ctx, a, userID)
	}
}

// ReconcileAllPGRoleLogins 全量巡检所有已开通独立 PG 的应用，统一兜底处理欠费、每日 RU/WU/容量超限封号及次日自动解锁。
func (s *Service) ReconcileAllPGRoleLogins(ctx context.Context) {
	var apps []*entity.Apps
	if err := dao.Apps.Ctx(ctx).Where(do.Apps{EnablePostgres: true}).Scan(&apps); err != nil || len(apps) == 0 {
		return
	}
	wsOwners := loadWorkspaceOwnersMap(ctx)
	for _, a := range apps {
		ownerID := wsOwners[a.WorkspaceId]
		if ownerID <= 0 {
			continue
		}
		s.SyncAppPGRoleLogin(ctx, a, ownerID)
	}
}
