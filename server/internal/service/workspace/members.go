package workspace

import (
	"context"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/workspace/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

// RoleAppCollaborator 标记用户非整空间成员、仅作为单个或多个应用的直邀协作者访问该空间。
const RoleAppCollaborator = "app_collaborator"

// SearchUsers 按昵称、用户名或邮箱模糊搜索已启用的协作者候选用户（邮箱脱敏，最多返回 20 条）。
func (s *Service) SearchUsers(ctx context.Context, req *v1.SearchUsersReq) (*v1.SearchUsersRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if !authUser.HasScope(consts.ScopeAppsRead) && !authUser.HasScope(consts.ScopeAppsWrite) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前访问令牌无权搜索用户")
	}

	kw := strings.TrimSpace(req.Q)
	if kw == "" {
		return &v1.SearchUsersRes{Items: []v1.UserCandidateItem{}}, nil
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 20 {
		limit = 20
	}

	pattern := "%" + escapeLikeKeyword(kw) + "%"
	var users []*entity.Users
	err = dao.Users.Ctx(ctx).
		Where(do.Users{Status: consts.UserStatusActive}).
		Where("(display_name ILIKE ? ESCAPE '\\' OR username ILIKE ? ESCAPE '\\' OR email ILIKE ? ESCAPE '\\')", pattern, pattern, pattern).
		OrderAsc(dao.Users.Columns().Id).
		Limit(limit).
		Scan(&users)
	if err != nil {
		return nil, gerror.Wrap(err, "搜索用户失败")
	}

	items := make([]v1.UserCandidateItem, 0, len(users))
	for _, u := range users {
		items = append(items, v1.UserCandidateItem{
			UserId:      u.Id,
			Username:    u.Username,
			DisplayName: u.DisplayName,
			EmailMasked: MaskEmail(u.Email),
			AvatarUrl:   u.AvatarUrl,
		})
	}
	return &v1.SearchUsersRes{Items: items}, nil
}

// ResolveActiveUser 按搜索选中的 user_id（优先）或用户名/邮箱/唯一昵称解析已启用目标用户，供空间成员与应用协作者共用。
func (s *Service) ResolveActiveUser(ctx context.Context, userID int64, account string) (*entity.Users, error) {
	if userID > 0 {
		var target *entity.Users
		if err := dao.Users.Ctx(ctx).Where(do.Users{Id: userID}).Scan(&target); err != nil {
			return nil, gerror.Wrap(err, "查询目标用户失败")
		}
		if target == nil || target.Status != consts.UserStatusActive {
			return nil, gerror.NewCode(gcode.CodeNotFound, "目标用户不存在或未启用")
		}
		return target, nil
	}

	acc := strings.TrimSpace(account)
	if acc == "" {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "请先搜索并选择目标用户，或填写用户名/邮箱/昵称")
	}

	var target *entity.Users
	err := dao.Users.Ctx(ctx).
		Where(do.Users{Username: acc}).
		WhereOr(do.Users{Email: strings.ToLower(acc)}).
		Scan(&target)
	if err != nil {
		return nil, gerror.Wrap(err, "查询目标用户失败")
	}
	if target == nil {
		// 兼容直接输入精确昵称；若存在同名昵称则明确提示从搜索列表精确选择
		var matched []*entity.Users
		if err = dao.Users.Ctx(ctx).
			Where(do.Users{Status: consts.UserStatusActive, DisplayName: acc}).
			Limit(2).
			Scan(&matched); err != nil {
			return nil, gerror.Wrap(err, "按昵称查询用户失败")
		}
		if len(matched) > 1 {
			return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "存在多位相同昵称的用户，请先通过搜索列表精确选择目标用户")
		}
		if len(matched) == 1 {
			target = matched[0]
		}
	}
	if target == nil || target.Status != consts.UserStatusActive {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标用户不存在或未启用")
	}
	return target, nil
}

// RemoveMember 移除指定工作空间成员（仅 workspace_owner 或 super_admin 可操作，禁止移除空间原始所有者）。
func (s *Service) RemoveMember(ctx context.Context, req *v1.RemoveMemberReq) (*v1.RemoveMemberRes, error) {
	ws, _, err := s.RequireWorkspaceRole(ctx, req.Ws, consts.WorkspaceRoleOwner, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	if req.UserId == ws.OwnerUserId {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "不能移除工作空间的原始所有者")
	}
	res, err := dao.WorkspaceMembers.Ctx(ctx).
		Where(do.WorkspaceMembers{WorkspaceId: ws.Id, UserId: req.UserId}).
		Delete()
	if err != nil {
		return nil, gerror.Wrap(err, "移除空间成员失败")
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return nil, gerror.NewCode(gcode.CodeNotFound, "该用户不是当前工作空间的成员")
	}
	return &v1.RemoveMemberRes{Removed: true}, nil
}

// RequireAppRole 是平台所有应用级资源的统一 RBAC 门禁：
// 1. 严格校验 PAT 工作空间绑定与 scope 边界（任何应用协作者均不能绕过受限 PAT）；
// 2. 合并工作空间角色（workspace_members）与应用直邀角色（app_members），取较高权重与 minRole 比较；
// 3. 应用直邀角色仅限 developer / viewer，永远无法越权获得 workspace_owner（删除应用、管理成员、迁移节点池等高危操作仍严格限制于空间所有者/超管）。
func (s *Service) RequireAppRole(
	ctx context.Context,
	workspaceSlug string,
	appSlug string,
	minRole string,
	requiredScope string,
) (*entity.Workspaces, *entity.Apps, string, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, nil, "", err
	}

	var ws *entity.Workspaces
	if err = dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Slug: strings.TrimSpace(workspaceSlug)}).Scan(&ws); err != nil {
		return nil, nil, "", gerror.Wrap(err, "查询工作空间失败")
	}
	if ws == nil {
		return nil, nil, "", gerror.NewCode(gcode.CodeNotFound, "工作空间不存在")
	}
	if err = s.checkPATBoundaries(ctx, authUser, ws, requiredScope); err != nil {
		return nil, nil, "", err
	}

	var appRec *entity.Apps
	if err = dao.Apps.Ctx(ctx).Where(do.Apps{
		WorkspaceId: ws.Id,
		Slug:        strings.ToLower(strings.TrimSpace(appSlug)),
	}).Scan(&appRec); err != nil {
		return nil, nil, "", gerror.Wrap(err, "查询应用失败")
	}
	if appRec == nil {
		return nil, nil, "", gerror.NewCode(gcode.CodeNotFound, "应用不存在")
	}

	effRole, err := s.resolveEffectiveAppRole(ctx, authUser, ws.Id, appRec.Id)
	if err != nil {
		return nil, nil, "", err
	}
	if effRole == "" {
		return nil, nil, "", gerror.NewCode(gcode.CodeNotAuthorized, "无权访问该应用")
	}
	if consts.WorkspaceRoleRank(effRole) < consts.WorkspaceRoleRank(minRole) {
		return nil, nil, "", gerror.NewCode(gcode.CodeNotAuthorized, "当前应用协作角色权限不足")
	}
	return ws, appRec, effRole, nil
}

// RequireAppRoleByID 按应用主键 ID 执行与 RequireAppRole 完全一致的应用级与 PAT 权限校验。
func (s *Service) RequireAppRoleByID(
	ctx context.Context,
	appID int64,
	minRole string,
	requiredScope string,
) (*entity.Workspaces, *entity.Apps, string, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, nil, "", err
	}
	var appRec *entity.Apps
	if err = dao.Apps.Ctx(ctx).Where(do.Apps{Id: appID}).Scan(&appRec); err != nil {
		return nil, nil, "", gerror.Wrap(err, "查询应用记录失败")
	}
	if appRec == nil {
		return nil, nil, "", gerror.NewCode(gcode.CodeNotFound, "应用不存在")
	}
	var ws *entity.Workspaces
	if err = dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Id: appRec.WorkspaceId}).Scan(&ws); err != nil {
		return nil, nil, "", gerror.Wrap(err, "查询应用所属工作空间失败")
	}
	if ws == nil {
		return nil, nil, "", gerror.NewCode(gcode.CodeNotFound, "应用所属工作空间不存在")
	}
	if err = s.checkPATBoundaries(ctx, authUser, ws, requiredScope); err != nil {
		return nil, nil, "", err
	}
	effRole, err := s.resolveEffectiveAppRole(ctx, authUser, ws.Id, appRec.Id)
	if err != nil {
		return nil, nil, "", err
	}
	if effRole == "" {
		return nil, nil, "", gerror.NewCode(gcode.CodeNotAuthorized, "无权访问该应用")
	}
	if consts.WorkspaceRoleRank(effRole) < consts.WorkspaceRoleRank(minRole) {
		return nil, nil, "", gerror.NewCode(gcode.CodeNotAuthorized, "当前应用协作角色权限不足")
	}
	return ws, appRec, effRole, nil
}

// ResolveWorkspaceAccess 解析用户对目标工作空间的访问级别：
// 返回 (ws, role, allowedAppIDs, error)。
// - 若用户是超管或空间成员：role 为对应空间角色，allowedAppIDs 为 nil（表示全空间应用均可见）；
// - 若用户仅是该空间内部分应用的直邀协作者：role 为 RoleAppCollaborator，allowedAppIDs 为其被授权的应用 ID 集合。
func (s *Service) ResolveWorkspaceAccess(
	ctx context.Context,
	workspaceSlug string,
	requiredScope string,
) (*entity.Workspaces, string, []int64, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, "", nil, err
	}
	var ws *entity.Workspaces
	if err = dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Slug: strings.TrimSpace(workspaceSlug)}).Scan(&ws); err != nil {
		return nil, "", nil, gerror.Wrap(err, "查询工作空间失败")
	}
	if ws == nil {
		return nil, "", nil, gerror.NewCode(gcode.CodeNotFound, "工作空间不存在")
	}
	if err = s.checkPATBoundaries(ctx, authUser, ws, requiredScope); err != nil {
		return nil, "", nil, err
	}
	if authUser.IsSuperAdmin() {
		return ws, consts.WorkspaceRoleOwner, nil, nil
	}
	var member *entity.WorkspaceMembers
	if err = dao.WorkspaceMembers.Ctx(ctx).
		Where(do.WorkspaceMembers{WorkspaceId: ws.Id, UserId: authUser.UserId}).
		Scan(&member); err != nil {
		return nil, "", nil, gerror.Wrap(err, "查询工作空间成员权限失败")
	}
	if member != nil {
		return ws, member.Role, nil, nil
	}

	// 检查用户是否作为应用级直邀协作者加入该空间下的任意应用
	var appMembers []*entity.AppMembers
	if err = dao.AppMembers.Ctx(ctx).Where(do.AppMembers{UserId: authUser.UserId}).Scan(&appMembers); err != nil {
		return nil, "", nil, gerror.Wrap(err, "查询应用协作者权限失败")
	}
	if len(appMembers) == 0 {
		return nil, "", nil, gerror.NewCode(gcode.CodeNotAuthorized, "无权访问该工作空间")
	}
	candIDs := make([]int64, 0, len(appMembers))
	for _, am := range appMembers {
		candIDs = append(candIDs, am.AppId)
	}
	var wsApps []*entity.Apps
	if err = dao.Apps.Ctx(ctx).
		Where(do.Apps{WorkspaceId: ws.Id}).
		WhereIn(dao.Apps.Columns().Id, candIDs).
		Scan(&wsApps); err != nil {
		return nil, "", nil, gerror.Wrap(err, "过滤协作应用列表失败")
	}
	if len(wsApps) == 0 {
		return nil, "", nil, gerror.NewCode(gcode.CodeNotAuthorized, "无权访问该工作空间")
	}
	allowed := make([]int64, 0, len(wsApps))
	for _, a := range wsApps {
		allowed = append(allowed, a.Id)
	}
	return ws, RoleAppCollaborator, allowed, nil
}

func (s *Service) resolveEffectiveAppRole(ctx context.Context, authUser *bizctx.AuthUser, workspaceID, appID int64) (string, error) {
	if authUser.IsSuperAdmin() {
		return consts.WorkspaceRoleOwner, nil
	}
	bestRole := ""
	var wsMember *entity.WorkspaceMembers
	if err := dao.WorkspaceMembers.Ctx(ctx).
		Where(do.WorkspaceMembers{WorkspaceId: workspaceID, UserId: authUser.UserId}).
		Scan(&wsMember); err != nil {
		return "", gerror.Wrap(err, "查询工作空间成员权限失败")
	}
	if wsMember != nil {
		bestRole = wsMember.Role
	}

	var appMember *entity.AppMembers
	if err := dao.AppMembers.Ctx(ctx).
		Where(do.AppMembers{AppId: appID, UserId: authUser.UserId}).
		Scan(&appMember); err != nil {
		return "", gerror.Wrap(err, "查询应用协作者权限失败")
	}
	if appMember != nil && consts.WorkspaceRoleRank(appMember.Role) > consts.WorkspaceRoleRank(bestRole) {
		bestRole = appMember.Role
	}
	return bestRole, nil
}

func (s *Service) checkPATBoundaries(ctx context.Context, authUser *bizctx.AuthUser, ws *entity.Workspaces, requiredScope string) error {
	if !authUser.AllowsWorkspace(ws.Id) {
		boundSlug := ""
		if authUser.PATWorkspaceId > 0 {
			var boundWS *entity.Workspaces
			_ = dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Id: authUser.PATWorkspaceId}).Scan(&boundWS)
			if boundWS != nil {
				boundSlug = boundWS.Slug
			}
		}
		if boundSlug != "" {
			return gerror.NewCodef(
				gcode.CodeNotAuthorized,
				"当前访问令牌仅限定于工作空间「%s」，无权访问「%s」；请在控制台「空间与访问令牌」中将该令牌切换为「全部空间」或新建跨空间令牌",
				boundSlug, ws.Slug,
			)
		}
		return gerror.NewCode(gcode.CodeNotAuthorized, "当前访问令牌无权访问该工作空间")
	}
	if !authUser.HasScope(requiredScope) {
		return gerror.NewCode(gcode.CodeNotAuthorized, "当前访问令牌缺少所需权限范围："+requiredScope)
	}
	return nil
}

// MaskEmail 对邮箱本地部分做安全脱敏（如 alice@example.com -> al***@example.com），避免用户搜索接口暴露全量邮箱。
func MaskEmail(email string) string {
	s := strings.TrimSpace(email)
	at := strings.IndexByte(s, '@')
	if at <= 0 {
		return s
	}
	local := s[:at]
	domain := s[at:]
	runes := []rune(local)
	switch {
	case len(runes) <= 1:
		return "*" + domain
	case len(runes) == 2:
		return string(runes[:1]) + "***" + domain
	default:
		return string(runes[:2]) + "***" + domain
	}
}

func escapeLikeKeyword(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}
