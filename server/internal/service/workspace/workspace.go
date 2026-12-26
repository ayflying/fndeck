// Package workspace 实现工作空间管理与全局统一的 RBAC 权限校验逻辑。
package workspace

import (
	"context"
	"strings"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"

	v1 "github.com/ayflying/fndeck/server/api/workspace/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

// Service 提供工作空间与 RBAC 鉴权能力。
type Service struct{}

// New 创建工作空间服务实例。
func New() *Service {
	return &Service{}
}

// RequireWorkspaceRole 是平台所有工作空间级资源的统一 RBAC 门禁。
// 同时校验三层边界：
// 1. 工作空间存在性；
// 2. 若通过 PAT 调用，强制校验 PAT 的 workspace_id 绑定与 requiredScope（即使超管签发的受限 PAT 也不绕过）；
// 3. 用户在空间内的角色权重不低于 minRole（平台 super_admin 在满足 PAT 边界后自动具备 owner 权限）。
func (s *Service) RequireWorkspaceRole(
	ctx context.Context,
	workspaceSlug string,
	minRole string,
	requiredScope string,
) (*entity.Workspaces, string, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, "", err
	}

	var ws *entity.Workspaces
	err = dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Slug: strings.TrimSpace(workspaceSlug)}).Scan(&ws)
	if err != nil {
		return nil, "", gerror.Wrap(err, "查询工作空间失败")
	}
	if ws == nil {
		return nil, "", gerror.NewCode(gcode.CodeNotFound, "工作空间不存在")
	}

	if err = s.checkPATBoundaries(ctx, authUser, ws, requiredScope); err != nil {
		return nil, "", err
	}

	if authUser.IsSuperAdmin() {
		return ws, consts.WorkspaceRoleOwner, nil
	}

	var member *entity.WorkspaceMembers
	err = dao.WorkspaceMembers.Ctx(ctx).
		Where(do.WorkspaceMembers{WorkspaceId: ws.Id, UserId: authUser.UserId}).
		Scan(&member)
	if err != nil {
		return nil, "", gerror.Wrap(err, "查询工作空间成员权限失败")
	}
	if member == nil {
		return nil, "", gerror.NewCode(gcode.CodeNotAuthorized, "无权访问该工作空间")
	}
	if consts.WorkspaceRoleRank(member.Role) < consts.WorkspaceRoleRank(minRole) {
		return nil, "", gerror.NewCode(gcode.CodeNotAuthorized, "当前空间角色权限不足")
	}

	return ws, member.Role, nil
}

// List 返回当前认证用户有权访问的工作空间列表。
func (s *Service) List(ctx context.Context) (*v1.ListRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}

	var (
		members []*entity.WorkspaceMembers
		items   = make([]v1.WorkspaceItem, 0)
	)
	err = dao.WorkspaceMembers.Ctx(ctx).
		Where(do.WorkspaceMembers{UserId: authUser.UserId}).
		OrderAsc(dao.WorkspaceMembers.Columns().Id).
		Scan(&members)
	if err != nil {
		return nil, gerror.Wrap(err, "查询用户工作空间列表失败")
	}

	seenWS := make(map[int64]bool, len(members))
	for _, m := range members {
		if !authUser.AllowsWorkspace(m.WorkspaceId) {
			continue
		}
		var ws *entity.Workspaces
		if scanErr := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Id: m.WorkspaceId}).Scan(&ws); scanErr != nil {
			return nil, gerror.Wrap(scanErr, "读取工作空间详情失败")
		}
		if ws == nil {
			continue
		}
		seenWS[ws.Id] = true
		items = append(items, v1.WorkspaceItem{
			Id:          ws.Id,
			Slug:        ws.Slug,
			Name:        ws.Name,
			Role:        m.Role,
			OwnerUserId: ws.OwnerUserId,
		})
	}

	// 补充用户仅作为单应用直邀协作者（app_members）可访问的工作空间，便于 Web 空间切换与 MCP 发现跨空间协作应用
	var appMembers []*entity.AppMembers
	if amErr := dao.AppMembers.Ctx(ctx).Where(do.AppMembers{UserId: authUser.UserId}).Scan(&appMembers); amErr == nil && len(appMembers) > 0 {
		appIDs := make([]int64, 0, len(appMembers))
		for _, am := range appMembers {
			appIDs = append(appIDs, am.AppId)
		}
		var sharedApps []*entity.Apps
		if appErr := dao.Apps.Ctx(ctx).WhereIn(dao.Apps.Columns().Id, appIDs).Scan(&sharedApps); appErr == nil {
			extraWSIDs := make([]int64, 0)
			for _, a := range sharedApps {
				if !seenWS[a.WorkspaceId] && authUser.AllowsWorkspace(a.WorkspaceId) {
					seenWS[a.WorkspaceId] = true
					extraWSIDs = append(extraWSIDs, a.WorkspaceId)
				}
			}
			if len(extraWSIDs) > 0 {
				var extraWS []*entity.Workspaces
				if wsErr := dao.Workspaces.Ctx(ctx).WhereIn(dao.Workspaces.Columns().Id, extraWSIDs).OrderAsc(dao.Workspaces.Columns().Id).Scan(&extraWS); wsErr == nil {
					for _, ws := range extraWS {
						items = append(items, v1.WorkspaceItem{
							Id:          ws.Id,
							Slug:        ws.Slug,
							Name:        ws.Name,
							Role:        RoleAppCollaborator,
							OwnerUserId: ws.OwnerUserId,
						})
					}
				}
			}
		}
	}
	return &v1.ListRes{Items: items}, nil
}

// Create 创建新的工作空间并将当前用户设为 workspace_owner。
func (s *Service) Create(ctx context.Context, req *v1.CreateReq) (*v1.CreateRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	// 限定单空间的 PAT 禁止越界创建新工作空间
	if authUser.AuthType == consts.AuthTypePAT && authUser.PATWorkspaceId > 0 {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "限定单空间的 PAT 不允许创建新工作空间")
	}
	if !authUser.HasScope(consts.ScopeAppsWrite) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前访问令牌缺少写权限")
	}

	// 限制普通用户可创建的自有工作空间数量，防无限新建空间绕过资源治理边界
	const maxOwnedWorkspacesPerUser = 5
	if !authUser.IsSuperAdmin() {
		ownedCount, cntErr := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{OwnerUserId: authUser.UserId}).Count()
		if cntErr != nil {
			return nil, gerror.Wrap(cntErr, "统计名下工作空间数量失败")
		}
		if ownedCount >= maxOwnedWorkspacesPerUser {
			return nil, gerror.NewCodef(gcode.CodeNotAuthorized, "普通账号最多创建 %d 个自有工作空间", maxOwnedWorkspacesPerUser)
		}
	}

	var (
		slug = strings.ToLower(strings.TrimSpace(req.Slug))
		name = strings.TrimSpace(req.Name)
	)
	exists, err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Slug: slug}).Count()
	if err != nil {
		return nil, gerror.Wrap(err, "校验工作空间标识唯一性失败")
	}
	if exists > 0 {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "工作空间标识已被使用")
	}

	var wsId int64
	err = g.DB().Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		var txErr error
		wsId, txErr = dao.Workspaces.Ctx(ctx).Data(do.Workspaces{
			Slug:        slug,
			Name:        name,
			OwnerUserId: authUser.UserId,
			QuotaJson:   `{"max_apps":20,"max_pg_schemas":5,"allow_custom_image":false}`,
		}).InsertAndGetId()
		if txErr != nil {
			return gerror.Wrap(txErr, "创建工作空间失败")
		}
		_, txErr = dao.WorkspaceMembers.Ctx(ctx).Data(do.WorkspaceMembers{
			WorkspaceId: wsId,
			UserId:      authUser.UserId,
			Role:        consts.WorkspaceRoleOwner,
		}).Insert()
		if txErr != nil {
			return gerror.Wrap(txErr, "创建工作空间所有者关系失败")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return &v1.CreateRes{
		Workspace: v1.WorkspaceItem{
			Id:          wsId,
			Slug:        slug,
			Name:        name,
			Role:        consts.WorkspaceRoleOwner,
			OwnerUserId: authUser.UserId,
		},
	}, nil
}

// ListMembers 列出指定工作空间的全部成员（至少需要 viewer 权限）。
func (s *Service) ListMembers(ctx context.Context, req *v1.ListMembersReq) (*v1.ListMembersRes, error) {
	ws, _, err := s.RequireWorkspaceRole(ctx, req.Ws, consts.WorkspaceRoleViewer, consts.ScopeAppsRead)
	if err != nil {
		return nil, err
	}

	var members []*entity.WorkspaceMembers
	err = dao.WorkspaceMembers.Ctx(ctx).
		Where(do.WorkspaceMembers{WorkspaceId: ws.Id}).
		OrderAsc(dao.WorkspaceMembers.Columns().Id).
		Scan(&members)
	if err != nil {
		return nil, gerror.Wrap(err, "查询空间成员失败")
	}

	items := make([]v1.MemberItem, 0, len(members))
	for _, m := range members {
		var u *entity.Users
		if scanErr := dao.Users.Ctx(ctx).Where(do.Users{Id: m.UserId}).Scan(&u); scanErr != nil {
			return nil, gerror.Wrap(scanErr, "读取成员用户信息失败")
		}
		if u == nil {
			continue
		}
		items = append(items, v1.MemberItem{
			UserId:      u.Id,
			Username:    u.Username,
			Email:       u.Email,
			DisplayName: u.DisplayName,
			Role:        m.Role,
		})
	}
	return &v1.ListMembersRes{Items: items}, nil
}

// UpsertMember 邀请新成员加入空间或更新已有成员的角色（仅 workspace_owner 或 super_admin 可操作）。
func (s *Service) UpsertMember(ctx context.Context, req *v1.UpsertMemberReq) (*v1.UpsertMemberRes, error) {
	ws, _, err := s.RequireWorkspaceRole(ctx, req.Ws, consts.WorkspaceRoleOwner, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}

	target, err := s.ResolveActiveUser(ctx, req.UserId, req.Account)
	if err != nil {
		return nil, err
	}

	// 禁止降级空间原始所有者自身权限，防止空间无人管理
	if target.Id == ws.OwnerUserId && req.Role != consts.WorkspaceRoleOwner {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "不能降低空间所有者的角色权限")
	}

	var existing *entity.WorkspaceMembers
	err = dao.WorkspaceMembers.Ctx(ctx).
		Where(do.WorkspaceMembers{WorkspaceId: ws.Id, UserId: target.Id}).
		Scan(&existing)
	if err != nil {
		return nil, gerror.Wrap(err, "检查空间成员记录失败")
	}

	if existing == nil {
		_, err = dao.WorkspaceMembers.Ctx(ctx).Data(do.WorkspaceMembers{
			WorkspaceId: ws.Id,
			UserId:      target.Id,
			Role:        req.Role,
		}).Insert()
	} else {
		_, err = dao.WorkspaceMembers.Ctx(ctx).
			Where(do.WorkspaceMembers{Id: existing.Id}).
			Data(do.WorkspaceMembers{Role: req.Role}).
			Update()
	}
	if err != nil {
		return nil, gerror.Wrap(err, "保存空间成员角色失败")
	}

	return &v1.UpsertMemberRes{
		Member: v1.MemberItem{
			UserId:      target.Id,
			Username:    target.Username,
			Email:       target.Email,
			DisplayName: target.DisplayName,
			Role:        req.Role,
		},
	}, nil
}
