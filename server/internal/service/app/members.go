package app

import (
	"context"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

// ListMembers 列出指定应用的直接协作者及所属工作空间继承成员（任意具备该应用查看权限的成员可读）。
func (s *Service) ListMembers(ctx context.Context, req *v1.ListMembersReq) (*v1.ListMembersRes, error) {
	ws, appRec, effRole, err := s.wsSvc.RequireAppRole(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeAppsRead)
	if err != nil {
		return nil, err
	}

	var directRows []*entity.AppMembers
	if err = dao.AppMembers.Ctx(ctx).
		Where(do.AppMembers{AppId: appRec.Id}).
		OrderAsc(dao.AppMembers.Columns().Id).
		Scan(&directRows); err != nil {
		return nil, gerror.Wrap(err, "查询应用协作者列表失败")
	}

	var wsRows []*entity.WorkspaceMembers
	if err = dao.WorkspaceMembers.Ctx(ctx).
		Where(do.WorkspaceMembers{WorkspaceId: ws.Id}).
		OrderAsc(dao.WorkspaceMembers.Columns().Id).
		Scan(&wsRows); err != nil {
		return nil, gerror.Wrap(err, "查询空间继承成员失败")
	}

	userIDs := make([]int64, 0, len(directRows)+len(wsRows))
	seenUID := make(map[int64]bool, len(directRows)+len(wsRows))
	for _, r := range directRows {
		if !seenUID[r.UserId] {
			seenUID[r.UserId] = true
			userIDs = append(userIDs, r.UserId)
		}
	}
	for _, r := range wsRows {
		if !seenUID[r.UserId] {
			seenUID[r.UserId] = true
			userIDs = append(userIDs, r.UserId)
		}
	}
	userMap := make(map[int64]*entity.Users, len(userIDs))
	if len(userIDs) > 0 {
		var users []*entity.Users
		if scanErr := dao.Users.Ctx(ctx).WhereIn(dao.Users.Columns().Id, userIDs).Scan(&users); scanErr == nil {
			for _, u := range users {
				userMap[u.Id] = u
			}
		}
	}

	items := make([]v1.AppMemberItem, 0, len(directRows))
	for _, r := range directRows {
		u := userMap[r.UserId]
		if u == nil {
			continue
		}
		items = append(items, v1.AppMemberItem{
			UserId:      u.Id,
			Username:    u.Username,
			DisplayName: u.DisplayName,
			Email:       u.Email,
			AvatarUrl:   u.AvatarUrl,
			Role:        r.Role,
			Source:      "app",
		})
	}

	wsItems := make([]v1.AppMemberItem, 0, len(wsRows))
	for _, r := range wsRows {
		u := userMap[r.UserId]
		if u == nil {
			continue
		}
		wsItems = append(wsItems, v1.AppMemberItem{
			UserId:      u.Id,
			Username:    u.Username,
			DisplayName: u.DisplayName,
			Email:       u.Email,
			AvatarUrl:   u.AvatarUrl,
			Role:        r.Role,
			Source:      "workspace",
		})
	}

	canManage := consts.WorkspaceRoleRank(effRole) >= consts.WorkspaceRoleRank(consts.WorkspaceRoleOwner)
	return &v1.ListMembersRes{
		Items:            items,
		WorkspaceMembers: wsItems,
		CanManage:        canManage,
	}, nil
}

// UpsertMember 添加或更新单个应用的直接协作者（仅所属工作空间所有者或超管可操作，角色仅限 developer / viewer）。
func (s *Service) UpsertMember(ctx context.Context, req *v1.UpsertMemberReq) (*v1.UpsertMemberRes, error) {
	ws, appRec, _, err := s.wsSvc.RequireAppRole(ctx, req.Ws, req.App, consts.WorkspaceRoleOwner, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}

	target, err := s.wsSvc.ResolveActiveUser(ctx, req.UserId, req.Account)
	if err != nil {
		return nil, err
	}
	if target.Id == ws.OwnerUserId {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "该用户已是所属工作空间所有者，默认拥有应用全部权限，无需重复添加")
	}

	var existing *entity.AppMembers
	if err = dao.AppMembers.Ctx(ctx).
		Where(do.AppMembers{AppId: appRec.Id, UserId: target.Id}).
		Scan(&existing); err != nil {
		return nil, gerror.Wrap(err, "检查应用协作者记录失败")
	}
	if existing == nil {
		_, err = dao.AppMembers.Ctx(ctx).Data(do.AppMembers{
			AppId:     appRec.Id,
			UserId:    target.Id,
			Role:      req.Role,
			CreatedBy: authUser.UserId,
		}).Insert()
	} else {
		_, err = dao.AppMembers.Ctx(ctx).
			Where(do.AppMembers{Id: existing.Id}).
			Data(do.AppMembers{Role: req.Role}).
			Update()
	}
	if err != nil {
		return nil, gerror.Wrap(err, "保存应用协作者失败")
	}

	audit.Record(ctx, "app.member.upsert", "app", ws.Slug+"/"+appRec.Slug, map[string]any{
		"target_user_id":  target.Id,
		"target_username": target.Username,
		"role":            req.Role,
	})

	return &v1.UpsertMemberRes{
		Member: v1.AppMemberItem{
			UserId:      target.Id,
			Username:    target.Username,
			DisplayName: target.DisplayName,
			Email:       target.Email,
			AvatarUrl:   target.AvatarUrl,
			Role:        req.Role,
			Source:      "app",
		},
	}, nil
}

// RemoveMember 移除单个应用的直接协作者（仅所属工作空间所有者或超管可操作）。
func (s *Service) RemoveMember(ctx context.Context, req *v1.RemoveMemberReq) (*v1.RemoveMemberRes, error) {
	ws, appRec, _, err := s.wsSvc.RequireAppRole(ctx, req.Ws, req.App, consts.WorkspaceRoleOwner, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	res, err := dao.AppMembers.Ctx(ctx).
		Where(do.AppMembers{AppId: appRec.Id, UserId: req.UserId}).
		Delete()
	if err != nil {
		return nil, gerror.Wrap(err, "移除应用协作者失败")
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return nil, gerror.NewCode(gcode.CodeNotFound, "该用户不是当前应用的直接协作者")
	}
	audit.Record(ctx, "app.member.remove", "app", ws.Slug+"/"+appRec.Slug, map[string]any{
		"target_user_id": req.UserId,
	})
	return &v1.RemoveMemberRes{Removed: true}, nil
}
