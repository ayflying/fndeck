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
// 支持优先按搜索选中的 user_id 添加，兼容按用户名/邮箱/昵称（account）匹配。
type UpsertMemberReq struct {
	g.Meta  `path:"/workspaces/{ws}/members" method:"post" tags:"工作空间" summary:"添加或更新空间成员角色"`
	Ws      string `in:"path" v:"required"                                 dc:"工作空间 slug"`
	UserId  int64  `json:"user_id" v:"min:0"                               dc:"被邀请用户 ID（推荐从搜索列表选中后传入）"`
	Account string `json:"account" v:"max-length:128"                      dc:"被邀请用户的用户名、邮箱或昵称（未传 user_id 时使用）"`
	Role    string `json:"role"    v:"required|in:workspace_owner,developer,viewer" dc:"分配的空间角色"`
}

// UpsertMemberRes 添加或更新空间成员响应。
type UpsertMemberRes struct {
	Member MemberItem `json:"member" dc:"生效后的成员信息"`
}

// RemoveMemberReq 移除工作空间成员（仅 workspace_owner 或 super_admin 可操作，禁止移除空间原始所有者）。
type RemoveMemberReq struct {
	g.Meta `path:"/workspaces/{ws}/members/{userId}" method:"delete" tags:"工作空间" summary:"移除空间成员"`
	Ws     string `in:"path" v:"required"        dc:"工作空间 slug"`
	UserId int64  `in:"path" v:"required|min:1"  dc:"目标用户 ID"`
}

// RemoveMemberRes 移除空间成员响应。
type RemoveMemberRes struct {
	Removed bool `json:"removed" dc:"是否已移除"`
}

// UserCandidateItem 协作者搜索候选用户信息（邮箱已脱敏防全量泄露）。
type UserCandidateItem struct {
	UserId      int64  `json:"user_id"      dc:"用户 ID"`
	Username    string `json:"username"     dc:"用户名"`
	DisplayName string `json:"display_name" dc:"用户昵称"`
	EmailMasked string `json:"email_masked" dc:"脱敏邮箱"`
	AvatarUrl   string `json:"avatar_url"   dc:"用户头像地址"`
}

// SearchUsersReq 按昵称、用户名或邮箱模糊搜索可添加的协作者用户。
type SearchUsersReq struct {
	g.Meta `path:"/users/search" method:"get" tags:"工作空间" summary:"搜索可添加的协作者用户"`
	Q      string `in:"query" v:"required|length:1,64" dc:"搜索关键字（支持昵称、用户名或邮箱片段）"`
	Limit  int    `in:"query" v:"min:0|max:20"         dc:"最大返回数量（默认 10，最高 20）"`
}

// SearchUsersRes 协作者搜索结果响应。
type SearchUsersRes struct {
	Items []UserCandidateItem `json:"items" dc:"匹配的用户候选列表"`
}
