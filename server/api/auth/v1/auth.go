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
	AvatarUrl   string `json:"avatar_url"   dc:"用户头像地址"`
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

// UpdateProfileReq 当前登录用户自助修改个人资料（用户名、昵称、邮箱、头像地址与可选改密）。
type UpdateProfileReq struct {
	g.Meta          `path:"/auth/me" method:"patch" tags:"认证" summary:"更新当前登录用户个人资料"`
	Username        *string `json:"username"         v:"length:3,32|regex:^[a-zA-Z0-9_-]+$" dc:"新的登录用户名（3-32位字母数字下划线或连字符）"`
	DisplayName     *string `json:"display_name"     v:"max-length:64"                      dc:"显示昵称"`
	Email           *string `json:"email"            v:"email|max-length:128"               dc:"邮箱地址"`
	AvatarUrl       *string `json:"avatar_url"       v:"max-length:512"                     dc:"头像地址（支持 https URL、站内上传路径或置空）"`
	CurrentPassword *string `json:"current_password" v:"max-length:72"                      dc:"修改密码时必填的当前密码"`
	NewPassword     *string `json:"new_password"     v:"length:8,72"                        dc:"新登录密码（8-72位）"`
}

// UpdateProfileRes 更新个人资料响应（用户名变更时同步下发新 JWT 与变更后的个人默认空间标识）。
type UpdateProfileRes struct {
	User              UserProfile `json:"user"                         dc:"更新后的用户信息"`
	AccessToken       string      `json:"access_token,omitempty"       dc:"用户名变更时同步刷新的 JWT 访问令牌"`
	ExpiresIn         int64       `json:"expires_in,omitempty"         dc:"新令牌有效期（秒）"`
	DefaultWorkspace  string      `json:"default_workspace,omitempty"  dc:"用户名变更后同步更新的个人默认工作空间标识"`
	PreviousWorkspace string      `json:"previous_workspace,omitempty" dc:"变更前的个人默认工作空间标识"`
}

// UploadAvatarReq 当前登录用户上传本地图片作为头像（支持 png/jpeg/webp/gif，最大 1MB）。
type UploadAvatarReq struct {
	g.Meta      `path:"/auth/me/avatar" method:"post" tags:"认证" summary:"上传当前登录用户头像"`
	ImageBase64 string `json:"image_base64" v:"required" dc:"图片 Base64 数据（支持 data:image/...;base64, 前缀）"`
}

// UploadAvatarRes 上传用户头像响应。
type UploadAvatarRes struct {
	AvatarUrl string      `json:"avatar_url" dc:"持久化后的头像访问地址"`
	User      UserProfile `json:"user"       dc:"更新后的用户信息"`
}

// AuthConfigReq 获取登录页公开认证配置请求（免鉴权）。
type AuthConfigReq struct {
	g.Meta `path:"/auth/config" method:"get" tags:"认证" summary:"获取登录页公开认证策略（含 Casdoor 开关）"`
}

// AuthConfigRes 登录页公开认证配置响应（仅包含脱敏后的安全字段）。
type AuthConfigRes struct {
	SiteTitle             string `json:"site_title"               dc:"平台显示名称"`
	AllowRegister         bool   `json:"allow_register"           dc:"是否允许新用户自助注册"`
	CasdoorEnabled        bool   `json:"casdoor_enabled"          dc:"是否启用 Casdoor 单点登录"`
	DisableLocalUserLogin bool   `json:"disable_local_user_login" dc:"开启 Casdoor 后是否关闭普通用户账密登录（超管保留应急通道）"`
}

// CasdoorAuthorizeReq 获取 Casdoor OAuth2 授权跳转链接请求（免鉴权）。
type CasdoorAuthorizeReq struct {
	g.Meta      `path:"/auth/casdoor/authorize" method:"get" tags:"认证" summary:"获取 Casdoor OAuth2 授权跳转地址"`
	RedirectURI string `in:"query" json:"redirect_uri" v:"max-length:512" dc:"可选回调地址，未在系统管理固定配置时生效"`
}

// CasdoorAuthorizeRes 获取 Casdoor OAuth2 授权跳转链接响应。
type CasdoorAuthorizeRes struct {
	AuthorizeURL string `json:"authorize_url" dc:"Casdoor OAuth2 完整授权跳转地址"`
}

// CasdoorCallbackReq Casdoor OAuth2 回调登录请求（免鉴权）。
type CasdoorCallbackReq struct {
	g.Meta      `path:"/auth/casdoor/callback" method:"post" tags:"认证" summary:"使用 Casdoor OAuth2 授权码完成登录"`
	Code        string `json:"code"         v:"required|max-length:512" dc:"Casdoor 回调授权码"`
	State       string `json:"state"        v:"required|max-length:256" dc:"防 CSRF 状态令牌"`
	RedirectURI string `json:"redirect_uri" v:"max-length:512"          dc:"发起授权时使用的回调地址"`
}

// CasdoorCallbackRes Casdoor OAuth2 回调登录响应。
type CasdoorCallbackRes struct {
	User        UserProfile `json:"user"         dc:"用户信息"`
	AccessToken string      `json:"access_token" dc:"JWT 访问令牌"`
	ExpiresIn   int64       `json:"expires_in"   dc:"令牌有效期（秒）"`
}
