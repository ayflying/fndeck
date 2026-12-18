// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// ApiTokens is the golang structure for table api_tokens.
type ApiTokens struct {
	Id          int64       `json:"id"          orm:"id"           ` // 令牌主键 ID
	UserId      int64       `json:"userId"      orm:"user_id"      ` // 令牌所属用户 ID
	WorkspaceId int64       `json:"workspaceId" orm:"workspace_id" ` // 限定作用的工作空间 ID（NULL 表示按用户权限跨空间）
	Name        string      `json:"name"        orm:"name"         ` // 令牌备注名称
	TokenPrefix string      `json:"tokenPrefix" orm:"token_prefix" ` // 令牌明文前缀（用于界面展示识别）
	TokenHash   string      `json:"tokenHash"   orm:"token_hash"   ` // 完整令牌 SHA-256 哈希值
	Scopes      string      `json:"scopes"      orm:"scopes"       ` // 授权范围列表（JSONB 数组）
	LastUsedAt  *gtime.Time `json:"lastUsedAt"  orm:"last_used_at" ` // 最近使用时间
	ExpiresAt   *gtime.Time `json:"expiresAt"   orm:"expires_at"   ` // 过期时间（NULL 表示永不过期）
	RevokedAt   *gtime.Time `json:"revokedAt"   orm:"revoked_at"   ` // 吊销时间
	CreatedAt   *gtime.Time `json:"createdAt"   orm:"created_at"   ` // 创建时间
	UpdatedAt   *gtime.Time `json:"updatedAt"   orm:"updated_at"   ` // 更新时间
}
