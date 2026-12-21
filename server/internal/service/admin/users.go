package admin

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/os/gtime"

	v1 "github.com/ayflying/fndeck/server/api/admin/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
)

// ListUsers 按关键词、启用状态和用户组筛选平台用户列表。
func (s *Service) ListUsers(ctx context.Context, req *v1.ListUsersReq) (*v1.ListUsersRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}

	var users []*entity.Users
	m := dao.Users.Ctx(ctx).OrderDesc(dao.Users.Columns().Id)
	if req.Status != nil {
		m = m.Where(do.Users{Status: *req.Status})
	}
	if err := m.Scan(&users); err != nil {
		return nil, gerror.Wrap(err, "查询用户列表失败")
	}

	userGroupsMap := loadUserGroupsMap(ctx)
	kw := strings.ToLower(strings.TrimSpace(req.Keyword))

	items := make([]v1.AdminUserItem, 0, len(users))
	for _, u := range users {
		if kw != "" {
			if !strings.Contains(strings.ToLower(u.Username), kw) &&
				!strings.Contains(strings.ToLower(u.Email), kw) &&
				!strings.Contains(strings.ToLower(u.DisplayName), kw) {
				continue
			}
		}
		groups := userGroupsMap[u.Id]
		if groups == nil {
			groups = []v1.GroupBrief{}
		}
		if req.GroupId > 0 && !containsGroup(groups, req.GroupId) {
			continue
		}
		items = append(items, toAdminUserItem(u, groups))
	}
	return &v1.ListUsersRes{Items: items}, nil
}

// CreateUser 由超管直接新建用户，自动创建个人工作空间并加入指定用户组。
func (s *Service) CreateUser(ctx context.Context, req *v1.CreateUserReq) (*v1.CreateUserRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}

	username := strings.ToLower(strings.TrimSpace(req.Username))
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if cnt, _ := dao.Users.Ctx(ctx).Where(do.Users{Username: username}).Count(); cnt > 0 {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "用户名已被占用")
	}
	if cnt, _ := dao.Users.Ctx(ctx).Where(do.Users{Email: email}).Count(); cnt > 0 {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "邮箱已被占用")
	}

	passHash, err := crypto.HashPassword(req.Password)
	if err != nil {
		return nil, err
	}
	role := strings.TrimSpace(req.SystemRole)
	if role == "" {
		role = consts.SystemRoleUser
	}
	displayName := strings.TrimSpace(req.DisplayName)
	if displayName == "" {
		displayName = username
	}

	userID, err := dao.Users.Ctx(ctx).Data(do.Users{
		Username:     username,
		Email:        email,
		PasswordHash: passHash,
		DisplayName:  displayName,
		SystemRole:   role,
		Status:       consts.UserStatusActive,
	}).InsertAndGetId()
	if err != nil {
		return nil, gerror.Wrap(err, "创建用户失败")
	}

	// 自动为新用户创建个人默认工作空间，保证登录即可部署应用
	defaultQuota, _ := json.Marshal(map[string]any{
		"max_apps":           10,
		"allow_custom_image": role == consts.SystemRoleSuperAdmin,
	})
	wsID, wsErr := dao.Workspaces.Ctx(ctx).Data(do.Workspaces{
		Slug:        username,
		Name:        displayName + " 的空间",
		OwnerUserId: userID,
		QuotaJson:   string(defaultQuota),
	}).InsertAndGetId()
	if wsErr == nil && wsID > 0 {
		_, _ = dao.WorkspaceMembers.Ctx(ctx).Data(do.WorkspaceMembers{
			WorkspaceId: wsID,
			UserId:      userID,
			Role:        consts.WorkspaceRoleOwner,
		}).Insert()
	}

	if len(req.GroupIds) > 0 {
		_ = replaceUserGroupMemberships(ctx, userID, req.GroupIds)
	}

	var created *entity.Users
	_ = dao.Users.Ctx(ctx).Where(do.Users{Id: userID}).Scan(&created)
	groups := loadUserGroupsMap(ctx)[userID]
	if groups == nil {
		groups = []v1.GroupBrief{}
	}
	audit.Record(ctx, "user.create", "user", username, map[string]any{
		"user_id":     userID,
		"system_role": role,
		"group_ids":   req.GroupIds,
	})
	return &v1.CreateUserRes{User: toAdminUserItem(created, groups)}, nil
}

// UpdateUser 更新用户基础资料、角色、禁用状态、密码与所属用户组。
func (s *Service) UpdateUser(ctx context.Context, req *v1.UpdateUserReq) (*v1.UpdateUserRes, error) {
	actor, err := requireSuperAdmin(ctx)
	if err != nil {
		return nil, err
	}

	var target *entity.Users
	if err = dao.Users.Ctx(ctx).Where(do.Users{Id: req.Id}).Scan(&target); err != nil {
		return nil, gerror.Wrap(err, "查询目标用户失败")
	}
	if target == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "用户不存在")
	}

	updateData := do.Users{}
	hasFields := false

	if req.Email != nil {
		newEmail := strings.ToLower(strings.TrimSpace(*req.Email))
		if newEmail != target.Email {
			if cnt, _ := dao.Users.Ctx(ctx).Where(do.Users{Email: newEmail}).Count(); cnt > 0 {
				return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "邮箱已被其他账号使用")
			}
			updateData.Email = newEmail
			hasFields = true
		}
	}
	if req.DisplayName != nil {
		updateData.DisplayName = strings.TrimSpace(*req.DisplayName)
		hasFields = true
	}
	if req.SystemRole != nil && *req.SystemRole != target.SystemRole {
		if target.Id == actor.UserId && *req.SystemRole != consts.SystemRoleSuperAdmin {
			return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "不能降级当前登录的超级管理员账号")
		}
		updateData.SystemRole = *req.SystemRole
		hasFields = true
	}
	if req.Status != nil && *req.Status != target.Status {
		if target.Id == actor.UserId && *req.Status == consts.UserStatusDisabled {
			return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "不能禁用当前登录的管理员账号")
		}
		updateData.Status = *req.Status
		hasFields = true
	}
	if req.Password != nil && strings.TrimSpace(*req.Password) != "" {
		hash, hashErr := crypto.HashPassword(*req.Password)
		if hashErr != nil {
			return nil, hashErr
		}
		updateData.PasswordHash = hash
		hasFields = true
	}

	if hasFields {
		if _, err = dao.Users.Ctx(ctx).Where(do.Users{Id: target.Id}).Data(updateData).Update(); err != nil {
			return nil, gerror.Wrap(err, "更新用户信息失败")
		}
	}
	if req.GroupIds != nil {
		if err = replaceUserGroupMemberships(ctx, target.Id, *req.GroupIds); err != nil {
			return nil, err
		}
	}

	var refreshed *entity.Users
	_ = dao.Users.Ctx(ctx).Where(do.Users{Id: target.Id}).Scan(&refreshed)
	groups := loadUserGroupsMap(ctx)[target.Id]
	if groups == nil {
		groups = []v1.GroupBrief{}
	}
	audit.Record(ctx, "user.update", "user", target.Username, map[string]any{
		"user_id":        target.Id,
		"system_role":    refreshed.SystemRole,
		"status":         refreshed.Status,
		"password_reset": req.Password != nil && strings.TrimSpace(*req.Password) != "",
	})
	return &v1.UpdateUserRes{User: toAdminUserItem(refreshed, groups)}, nil
}

// DeleteUser 软删除指定用户（禁止删除自己或系统最后一个超管）。
func (s *Service) DeleteUser(ctx context.Context, req *v1.DeleteUserReq) (*v1.DeleteUserRes, error) {
	actor, err := requireSuperAdmin(ctx)
	if err != nil {
		return nil, err
	}
	if req.Id == actor.UserId {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "不能删除当前登录账号")
	}

	var target *entity.Users
	if err = dao.Users.Ctx(ctx).Where(do.Users{Id: req.Id}).Scan(&target); err != nil || target == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "用户不存在")
	}
	if target.SystemRole == consts.SystemRoleSuperAdmin {
		cnt, _ := dao.Users.Ctx(ctx).Where(do.Users{SystemRole: consts.SystemRoleSuperAdmin}).Count()
		if cnt <= 1 {
			return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "至少保留一个超级管理员账号")
		}
	}

	_, _ = dao.UserGroupMembers.Ctx(ctx).Where(do.UserGroupMembers{UserId: target.Id}).Delete()
	if _, err = dao.Users.Ctx(ctx).Where(do.Users{Id: target.Id}).Delete(); err != nil {
		return nil, gerror.Wrap(err, "删除用户失败")
	}
	audit.Record(ctx, "user.delete", "user", target.Username, map[string]any{
		"user_id": target.Id,
	})
	return &v1.DeleteUserRes{Deleted: true}, nil
}

func replaceUserGroupMemberships(ctx context.Context, userID int64, groupIDs []int64) error {
	if _, err := dao.UserGroupMembers.Ctx(ctx).Where(do.UserGroupMembers{UserId: userID}).Delete(); err != nil {
		return gerror.Wrap(err, "清理用户旧分组关系失败")
	}
	seen := make(map[int64]struct{}, len(groupIDs))
	for _, gid := range groupIDs {
		if gid <= 0 {
			continue
		}
		if _, dup := seen[gid]; dup {
			continue
		}
		seen[gid] = struct{}{}
		_, _ = dao.UserGroupMembers.Ctx(ctx).Data(do.UserGroupMembers{
			GroupId: gid,
			UserId:  userID,
		}).Insert()
	}
	return nil
}

func loadUserGroupsMap(ctx context.Context) map[int64][]v1.GroupBrief {
	var groups []*entity.UserGroups
	_ = dao.UserGroups.Ctx(ctx).Scan(&groups)
	groupByID := make(map[int64]v1.GroupBrief, len(groups))
	for _, grp := range groups {
		groupByID[grp.Id] = v1.GroupBrief{Id: grp.Id, Slug: grp.Slug, Name: grp.Name}
	}

	var links []*entity.UserGroupMembers
	_ = dao.UserGroupMembers.Ctx(ctx).Scan(&links)
	res := make(map[int64][]v1.GroupBrief)
	for _, l := range links {
		if gb, ok := groupByID[l.GroupId]; ok {
			res[l.UserId] = append(res[l.UserId], gb)
		}
	}
	return res
}

func containsGroup(groups []v1.GroupBrief, groupID int64) bool {
	for _, g := range groups {
		if g.Id == groupID {
			return true
		}
	}
	return false
}

func toAdminUserItem(u *entity.Users, groups []v1.GroupBrief) v1.AdminUserItem {
	return v1.AdminUserItem{
		Id:          u.Id,
		Username:    u.Username,
		Email:       u.Email,
		DisplayName: u.DisplayName,
		AvatarUrl:   u.AvatarUrl,
		SystemRole:  u.SystemRole,
		Status:      u.Status,
		Groups:      groups,
		LastLoginAt: formatTime(u.LastLoginAt),
		CreatedAt:   formatTime(u.CreatedAt),
	}
}

func formatTime(t *gtime.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.Time.Format(time.RFC3339)
}
