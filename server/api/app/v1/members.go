package v1

import "github.com/gogf/gf/v2/frame/g"

// AppMemberItem 应用协作者展示信息。
type AppMemberItem struct {
	UserId      int64  `json:"user_id"      dc:"协作者用户 ID"`
	Username    string `json:"username"     dc:"用户名"`
	DisplayName string `json:"display_name" dc:"用户昵称"`
	Email       string `json:"email"        dc:"邮箱"`
	AvatarUrl   string `json:"avatar_url"   dc:"头像地址"`
	Role        string `json:"role"         dc:"协作角色（developer / viewer / workspace_owner）"`
	Source      string `json:"source"       dc:"权限来源：app（应用级直邀）/ workspace（继承自工作空间）"`
}

// ListMembersReq 查询指定应用的直接协作者及所属空间继承成员列表。
type ListMembersReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/members" method:"get" tags:"迷你应用" summary:"获取应用协作者列表"`
	Ws     string `in:"path" v:"required" dc:"工作空间 slug"`
	App    string `in:"path" v:"required" dc:"应用 slug"`
}

// ListMembersRes 应用协作者列表响应。
type ListMembersRes struct {
	Items            []AppMemberItem `json:"items"             dc:"应用直接协作者列表"`
	WorkspaceMembers []AppMemberItem `json:"workspace_members" dc:"所属工作空间继承成员列表（仅供参照）"`
	CanManage        bool            `json:"can_manage"        dc:"当前操作者是否有权管理该应用协作者"`
}

// UpsertMemberReq 添加或更新应用级协作者（仅所属工作空间所有者或超管可操作）。
type UpsertMemberReq struct {
	g.Meta  `path:"/workspaces/{ws}/apps/{app}/members" method:"post" tags:"迷你应用" summary:"添加或更新应用协作者"`
	Ws      string `in:"path" v:"required"                      dc:"工作空间 slug"`
	App     string `in:"path" v:"required"                      dc:"应用 slug"`
	UserId  int64  `json:"user_id" v:"min:0"                    dc:"目标用户 ID（推荐从搜索列表选中后传入）"`
	Account string `json:"account" v:"max-length:128"           dc:"目标用户的用户名、邮箱或昵称（未传 user_id 时使用）"`
	Role    string `json:"role"    v:"required|in:developer,viewer" dc:"应用协作角色（developer / viewer）"`
}

// UpsertMemberRes 添加或更新应用协作者响应。
type UpsertMemberRes struct {
	Member AppMemberItem `json:"member" dc:"生效后的应用协作者信息"`
}

// RemoveMemberReq 移除指定应用的直接协作者（仅所属工作空间所有者或超管可操作）。
type RemoveMemberReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/members/{userId}" method:"delete" tags:"迷你应用" summary:"移除应用协作者"`
	Ws     string `in:"path" v:"required"       dc:"工作空间 slug"`
	App    string `in:"path" v:"required"       dc:"应用 slug"`
	UserId int64  `in:"path" v:"required|min:1" dc:"目标协作者用户 ID"`
}

// RemoveMemberRes 移除应用协作者响应。
type RemoveMemberRes struct {
	Removed bool `json:"removed" dc:"是否已移除"`
}
