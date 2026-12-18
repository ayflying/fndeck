package admin

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/admin/v1"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/audit"
)

// ListGroups 查询平台全部用户组（含配额模板、授权节点池与组成员列表）。
func (s *Service) ListGroups(ctx context.Context) (*v1.ListGroupsRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}

	var groups []*entity.UserGroups
	if err := dao.UserGroups.Ctx(ctx).OrderDesc(dao.UserGroups.Columns().Id).Scan(&groups); err != nil {
		return nil, gerror.Wrap(err, "查询用户组列表失败")
	}

	membersByGroup := loadGroupMembersMap(ctx)
	items := make([]v1.AdminGroupItem, 0, len(groups))
	for _, grp := range groups {
		items = append(items, toAdminGroupItem(grp, membersByGroup[grp.Id]))
	}
	return &v1.ListGroupsRes{Items: items}, nil
}

// CreateGroup 新建平台用户组。
func (s *Service) CreateGroup(ctx context.Context, req *v1.CreateGroupReq) (*v1.CreateGroupRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}

	slug := strings.ToLower(strings.TrimSpace(req.Slug))
	if cnt, _ := dao.UserGroups.Ctx(ctx).Where(do.UserGroups{Slug: slug}).Count(); cnt > 0 {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "用户组标识 slug 已存在")
	}

	quota := normalizeGroupQuota(req.Quota)
	quotaBytes, _ := json.Marshal(quota)
	pools := req.AllowedPoolIds
	if pools == nil {
		pools = []int64{}
	}
	poolBytes, _ := json.Marshal(pools)

	groupID, err := dao.UserGroups.Ctx(ctx).Data(do.UserGroups{
		Slug:           slug,
		Name:           strings.TrimSpace(req.Name),
		Description:    strings.TrimSpace(req.Description),
		QuotaJson:      string(quotaBytes),
		AllowedPoolIds: string(poolBytes),
	}).InsertAndGetId()
	if err != nil {
		return nil, gerror.Wrap(err, "创建用户组失败")
	}

	if len(req.MemberUserIds) > 0 {
		_ = replaceGroupMembers(ctx, groupID, req.MemberUserIds)
	}

	var created *entity.UserGroups
	_ = dao.UserGroups.Ctx(ctx).Where(do.UserGroups{Id: groupID}).Scan(&created)
	members := loadGroupMembersMap(ctx)[groupID]
	audit.Record(ctx, "group.create", "group", slug, map[string]any{
		"group_id":         groupID,
		"name":             strings.TrimSpace(req.Name),
		"allowed_pool_ids": pools,
	})
	return &v1.CreateGroupRes{Group: toAdminGroupItem(created, members)}, nil
}

// UpdateGroup 更新用户组基础信息、配额模板、授权节点池与组成员列表。
func (s *Service) UpdateGroup(ctx context.Context, req *v1.UpdateGroupReq) (*v1.UpdateGroupRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}

	var target *entity.UserGroups
	if err := dao.UserGroups.Ctx(ctx).Where(do.UserGroups{Id: req.Id}).Scan(&target); err != nil || target == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "用户组不存在")
	}

	updateData := do.UserGroups{}
	hasFields := false
	if req.Name != nil {
		updateData.Name = strings.TrimSpace(*req.Name)
		hasFields = true
	}
	if req.Description != nil {
		updateData.Description = strings.TrimSpace(*req.Description)
		hasFields = true
	}
	if req.Quota != nil {
		b, _ := json.Marshal(normalizeGroupQuota(req.Quota))
		updateData.QuotaJson = string(b)
		hasFields = true
	}
	if req.AllowedPoolIds != nil {
		b, _ := json.Marshal(*req.AllowedPoolIds)
		updateData.AllowedPoolIds = string(b)
		hasFields = true
	}
	if hasFields {
		if _, err := dao.UserGroups.Ctx(ctx).Where(do.UserGroups{Id: target.Id}).Data(updateData).Update(); err != nil {
			return nil, gerror.Wrap(err, "更新用户组失败")
		}
	}
	if req.MemberUserIds != nil {
		if err := replaceGroupMembers(ctx, target.Id, *req.MemberUserIds); err != nil {
			return nil, err
		}
	}

	var refreshed *entity.UserGroups
	_ = dao.UserGroups.Ctx(ctx).Where(do.UserGroups{Id: target.Id}).Scan(&refreshed)
	members := loadGroupMembersMap(ctx)[target.Id]
	audit.Record(ctx, "group.update", "group", target.Slug, map[string]any{
		"group_id": target.Id,
		"name":     refreshed.Name,
	})
	return &v1.UpdateGroupRes{Group: toAdminGroupItem(refreshed, members)}, nil
}

// DeleteGroup 软删除用户组并清理成员关联。
func (s *Service) DeleteGroup(ctx context.Context, req *v1.DeleteGroupReq) (*v1.DeleteGroupRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	_, _ = dao.UserGroupMembers.Ctx(ctx).Where(do.UserGroupMembers{GroupId: req.Id}).Delete()
	if _, err := dao.UserGroups.Ctx(ctx).Where(do.UserGroups{Id: req.Id}).Delete(); err != nil {
		return nil, gerror.Wrap(err, "删除用户组失败")
	}
	audit.Record(ctx, "group.delete", "group", "group#"+strconv.FormatInt(req.Id, 10), map[string]any{
		"group_id": req.Id,
	})
	return &v1.DeleteGroupRes{Deleted: true}, nil
}

func replaceGroupMembers(ctx context.Context, groupID int64, userIDs []int64) error {
	if _, err := dao.UserGroupMembers.Ctx(ctx).Where(do.UserGroupMembers{GroupId: groupID}).Delete(); err != nil {
		return gerror.Wrap(err, "清理用户组旧成员失败")
	}
	seen := make(map[int64]struct{}, len(userIDs))
	for _, uid := range userIDs {
		if uid <= 0 {
			continue
		}
		if _, dup := seen[uid]; dup {
			continue
		}
		seen[uid] = struct{}{}
		_, _ = dao.UserGroupMembers.Ctx(ctx).Data(do.UserGroupMembers{
			GroupId: groupID,
			UserId:  uid,
		}).Insert()
	}
	return nil
}

func loadGroupMembersMap(ctx context.Context) map[int64][]v1.GroupMemberBrief {
	var users []*entity.Users
	_ = dao.Users.Ctx(ctx).Scan(&users)
	userByID := make(map[int64]v1.GroupMemberBrief, len(users))
	for _, u := range users {
		userByID[u.Id] = v1.GroupMemberBrief{
			Id:          u.Id,
			Username:    u.Username,
			DisplayName: u.DisplayName,
			Email:       u.Email,
		}
	}

	var links []*entity.UserGroupMembers
	_ = dao.UserGroupMembers.Ctx(ctx).Scan(&links)
	res := make(map[int64][]v1.GroupMemberBrief)
	for _, l := range links {
		if ub, ok := userByID[l.UserId]; ok {
			res[l.GroupId] = append(res[l.GroupId], ub)
		}
	}
	return res
}

func normalizeGroupQuota(in *v1.GroupQuota) v1.GroupQuota {
	q := v1.GroupQuota{
		MaxApps:          10,
		MaxReplicas:      5,
		MaxCPUCores:      1.0,
		MaxMemoryMB:      512,
		AllowCustomImage: false,
		AllowPostgres:    true,
	}
	if in != nil {
		if in.MaxApps > 0 {
			q.MaxApps = in.MaxApps
		}
		if in.MaxReplicas > 0 {
			q.MaxReplicas = in.MaxReplicas
		}
		if in.MaxCPUCores > 0 {
			q.MaxCPUCores = in.MaxCPUCores
		}
		if in.MaxMemoryMB >= 64 {
			q.MaxMemoryMB = in.MaxMemoryMB
		}
		q.AllowCustomImage = in.AllowCustomImage
		q.AllowPostgres = in.AllowPostgres
	}
	return q
}

func toAdminGroupItem(grp *entity.UserGroups, members []v1.GroupMemberBrief) v1.AdminGroupItem {
	var quota v1.GroupQuota
	if grp.QuotaJson != "" {
		_ = json.Unmarshal([]byte(grp.QuotaJson), &quota)
	}
	quota = normalizeGroupQuota(&quota)

	var poolIDs []int64
	if grp.AllowedPoolIds != "" {
		_ = json.Unmarshal([]byte(grp.AllowedPoolIds), &poolIDs)
	}
	if poolIDs == nil {
		poolIDs = []int64{}
	}
	if members == nil {
		members = []v1.GroupMemberBrief{}
	}
	return v1.AdminGroupItem{
		Id:             grp.Id,
		Slug:           grp.Slug,
		Name:           grp.Name,
		Description:    grp.Description,
		Quota:          quota,
		AllowedPoolIds: poolIDs,
		Members:        members,
		CreatedAt:      formatTime(grp.CreatedAt),
	}
}
