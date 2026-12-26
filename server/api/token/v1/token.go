package v1

import "github.com/gogf/gf/v2/frame/g"

// TokenItem 个人访问令牌（PAT）脱敏展示结构。
type TokenItem struct {
	Id            int64    `json:"id"             dc:"令牌主键 ID"`
	Name          string   `json:"name"           dc:"令牌备注名称"`
	TokenPrefix   string   `json:"token_prefix"   dc:"令牌前缀（用于识别）"`
	WorkspaceId   int64    `json:"workspace_id"   dc:"限定工作空间 ID（0 表示全部有权访问的工作空间）"`
	WorkspaceSlug string   `json:"workspace_slug" dc:"限定工作空间标识（空表示全部空间）"`
	WorkspaceName string   `json:"workspace_name" dc:"限定工作空间名称（空表示全部空间）"`
	Scopes        []string `json:"scopes"         dc:"授权范围列表"`
	ExpiresAt     string   `json:"expires_at"     dc:"过期时间（RFC3339，空表示永不过期）"`
	LastUsedAt    string   `json:"last_used_at"   dc:"最近使用时间"`
	Revoked       bool     `json:"revoked"        dc:"是否已吊销"`
	CreatedAt     string   `json:"created_at"     dc:"创建时间"`
}

// CreateReq 创建个人访问令牌（PAT）请求。
type CreateReq struct {
	g.Meta        `path:"/tokens" method:"post" tags:"访问令牌" summary:"创建个人访问令牌（PAT）"`
	Name          string   `json:"name"           v:"required|length:1,64" dc:"令牌备注名"`
	WorkspaceSlug string   `json:"workspace_slug" v:"max-length:64"        dc:"可选：限定仅对某个工作空间生效"`
	Scopes        []string `json:"scopes"         v:"required"             dc:"授权范围数组，例如 apps:read、apps:write 或 *"`
	ExpiresDays   int      `json:"expires_days"   v:"min:0|max:3650"       dc:"有效天数（0 表示不过期）"`
}

// CreateRes 创建个人访问令牌响应（PlainToken 仅在此处返回一次，服务端不存明文）。
type CreateRes struct {
	Token      TokenItem `json:"token"       dc:"令牌元信息"`
	PlainToken string    `json:"plain_token" dc:"完整令牌明文（仅本次返回，请妥善保存）"`
}

// ListReq 列出当前用户的个人访问令牌。
type ListReq struct {
	g.Meta `path:"/tokens" method:"get" tags:"访问令牌" summary:"获取当前用户的 PAT 列表"`
}

// ListRes 个人访问令牌列表响应。
type ListRes struct {
	Items []TokenItem `json:"items" dc:"令牌列表"`
}

// RevokeReq 吊销指定个人访问令牌。
type RevokeReq struct {
	g.Meta `path:"/tokens/{id}" method:"delete" tags:"访问令牌" summary:"吊销指定 PAT"`
	Id     int64 `in:"path" v:"required|min:1" dc:"令牌主键 ID"`
}

// RevokeRes 吊销令牌响应。
type RevokeRes struct {
	Revoked bool `json:"revoked" dc:"是否吊销成功"`
}

// UpdateReq 更新个人访问令牌作用工作空间范围（仅限登录态 JWT，本人或超管可操作；传空 workspace_slug 表示解除单空间绑定、改为全部有权访问的空间）。
type UpdateReq struct {
	g.Meta        `path:"/tokens/{id}" method:"patch" tags:"访问令牌" summary:"更新个人访问令牌作用空间"`
	Id            int64  `in:"path" v:"required|min:1" dc:"令牌主键 ID"`
	WorkspaceSlug string `json:"workspace_slug" v:"max-length:64" dc:"限定工作空间 slug；留空表示允许访问名下全部有权访问的空间"`
}

// UpdateRes 更新个人访问令牌响应。
type UpdateRes struct {
	Token TokenItem `json:"token" dc:"更新后的令牌元信息"`
}
