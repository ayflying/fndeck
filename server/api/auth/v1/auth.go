package v1

import "github.com/gogf/gf/v2/frame/g"

// RegisterReq 用户注册请求。
// 首个注册用户自动成为 super_admin，并自动创建个人默认工作空间。
type RegisterReq struct {
	g.Meta      `path:"/auth/register" method:"post" tags:"认证" summary:"用户注册"`
	Username    string `json:"username"     v:"required|length:3,32|regex:^[a-zA-Z0-9_-]+$" dc:"登录用户名（3-32位字母数字下划线或连字符）"`
	Email       string `json:"email"        v:"required|email|max-length:128"                dc:"邮箱地址"`
	Password    string `json:"password"     v:"required|length:8,72"                       dc:"登录密码（8-72位）"`
	DisplayName string `json:"display_name" v:"max-length:64"                              dc:"显示昵称"`
}

// UserProfile 返回给前端或 CLI 的脱敏用户信息。
type UserProfile struct {
	Id          int64  `json:"id"           dc:"用户主键 ID"`
	Username    string `json:"username"     dc:"登录用户名"`
	Email       string `json:"email"        dc:"邮箱地址"`
	DisplayName string `json:"display_name" dc:"显示昵称"`
	SystemRole  string `json:"system_role"  dc:"系统级角色"`
}

// RegisterRes 用户注册响应。
type RegisterRes struct {
	User             UserProfile `json:"user"              dc:"用户信息"`
	DefaultWorkspace string      `json:"default_workspace" dc:"自动创建的默认工作空间标识"`
	AccessToken      string      `json:"access_token"      dc:"JWT 访问令牌"`
	ExpiresIn        int64       `json:"expires_in"        dc:"令牌有效期（秒）"`
}

// LoginReq 用户登录请求（支持用户名或邮箱登录）。
type LoginReq struct {
	g.Meta   `path:"/auth/login" method:"post" tags:"认证" summary:"用户登录"`
	Account  string `json:"account"  v:"required|max-length:128" dc:"用户名或邮箱"`
	Password string `json:"password" v:"required|max-length:72"  dc:"登录密码"`
}

// LoginRes 用户登录响应。
type LoginRes struct {
	User        UserProfile `json:"user"         dc:"用户信息"`
	AccessToken string      `json:"access_token" dc:"JWT 访问令牌"`
	ExpiresIn   int64       `json:"expires_in"   dc:"令牌有效期（秒）"`
}

// MeReq 获取当前认证身份信息请求。
type MeReq struct {
	g.Meta `path:"/auth/me" method:"get" tags:"认证" summary:"获取当前登录用户信息"`
}

// MeRes 获取当前认证身份信息响应。
type MeRes struct {
	User           UserProfile `json:"user"             dc:"当前用户信息"`
	AuthType       string      `json:"auth_type"        dc:"当前认证方式（jwt 或 pat）"`
	PATWorkspaceId int64       `json:"pat_workspace_id" dc:"PAT 限定的工作空间 ID（0 表示不限）"`
	PATScopes      []string    `json:"pat_scopes"       dc:"PAT 授权范围列表"`
}
