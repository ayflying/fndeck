package v1

import "github.com/gogf/gf/v2/frame/g"

// WorkspaceItem 工作空间摘要信息。
type WorkspaceItem struct {
	Id          int64  `json:"id"            dc:"工作空间主键 ID"`
	Slug        string `json:"slug"          dc:"工作空间唯一标识（用于泛域名第二段）"`
	Name        string `json:"name"          dc:"工作空间名称"`
	Role        string `json:"role"          dc:"当前用户在该空间的角色"`
	OwnerUserId int64  `json:"owner_user_id" dc:"空间所有者用户 ID"`
}

// ListReq 列出当前用户有权限访问的工作空间列表。
type ListReq struct {
	g.Meta `path:"/workspaces" method:"get" tags:"工作空间" summary:"获取工作空间列表"`
}

// ListRes 工作空间列表响应。
type ListRes struct {
	Items []WorkspaceItem `json:"items" dc:"工作空间列表"`
}

// CreateReq 创建新的工作空间请求。
type CreateReq struct {
	g.Meta `path:"/workspaces" method:"post" tags:"工作空间" summary:"创建工作空间"`
	Slug   string `json:"slug" v:"required|length:2,32|regex:^[a-z0-9][a-z0-9-]*[a-z0-9]$" dc:"空间短名（小写字母数字连字符）"`
	Name   string `json:"name" v:"required|length:1,64"                                    dc:"空间显示名称"`
}

// CreateRes 创建工作空间响应。
type CreateRes struct {
	Workspace WorkspaceItem `json:"workspace" dc:"新建的工作空间信息"`
}

// MemberItem 工作空间成员信息。
type MemberItem struct {
	UserId      int64  `json:"user_id"      dc:"成员用户 ID"`
	Username    string `json:"username"     dc:"成员用户名"`
	Email       string `json:"email"        dc:"成员邮箱"`
	DisplayName string `json:"display_name" dc:"成员昵称"`
	Role        string `json:"role"         dc:"空间角色"`
}

// ListMembersReq 查询指定工作空间的成员列表。
type ListMembersReq struct {
	g.Meta `path:"/workspaces/{ws}/members" method:"get" tags:"工作空间" summary:"获取空间成员列表"`
	Ws     string `in:"path" v:"required" dc:"工作空间 slug"`
}

// ListMembersRes 空间成员列表响应。
type ListMembersRes struct {
	Items []MemberItem `json:"items" dc:"成员列表"`
}

// UpsertMemberReq 添加或更新工作空间成员角色（仅 workspace_owner 或 super_admin 可操作）。
type UpsertMemberReq struct {
	g.Meta  `path:"/workspaces/{ws}/members" method:"post" tags:"工作空间" summary:"添加或更新空间成员角色"`
	Ws      string `in:"path" v:"required"                                 dc:"工作空间 slug"`
	Account string `json:"account" v:"required|max-length:128"             dc:"被邀请用户的用户名或邮箱"`
	Role    string `json:"role"    v:"required|in:workspace_owner,developer,viewer" dc:"分配的空间角色"`
}

// UpsertMemberRes 添加或更新空间成员响应。
type UpsertMemberRes struct {
	Member MemberItem `json:"member" dc:"生效后的成员信息"`
}
