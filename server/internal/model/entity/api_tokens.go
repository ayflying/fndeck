// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// ApiTokens is the golang structure for table api_tokens.
type ApiTokens struct {
	Id          int64       `json:"id"           orm:"id"           description:"令牌主键 ID"`                       // 令牌主键 ID
	UserId      int64       `json:"user_id"      orm:"user_id"      description:"令牌所属用户 ID"`                     // 令牌所属用户 ID
	WorkspaceId int64       `json:"workspace_id" orm:"workspace_id" description:"限定作用的工作空间 ID（NULL 表示按用户权限跨空间）"` // 限定作用的工作空间 ID（NULL 表示按用户权限跨空间）
	Name        string      `json:"name"         orm:"name"         description:"令牌备注名称"`                        // 令牌备注名称
	TokenPrefix string      `json:"token_prefix" orm:"token_prefix" description:"令牌明文前缀（用于界面展示识别）"`              // 令牌明文前缀（用于界面展示识别）
	TokenHash   string      `json:"token_hash"   orm:"token_hash"   description:"完整令牌 SHA-256 哈希值"`              // 完整令牌 SHA-256 哈希值
	Scopes      string      `json:"scopes"       orm:"scopes"       description:"授权范围列表（JSONB 数组）"`              // 授权范围列表（JSONB 数组）
	LastUsedAt  *gtime.Time `json:"last_used_at" orm:"last_used_at" description:"最近使用时间"`                        // 最近使用时间
	ExpiresAt   *gtime.Time `json:"expires_at"   orm:"expires_at"   description:"过期时间（NULL 表示永不过期）"`             // 过期时间（NULL 表示永不过期）
	RevokedAt   *gtime.Time `json:"revoked_at"   orm:"revoked_at"   description:"吊销时间"`                          // 吊销时间
	CreatedAt   *gtime.Time `json:"created_at"   orm:"created_at"   description:"创建时间"`                          // 创建时间
	UpdatedAt   *gtime.Time `json:"updated_at"   orm:"updated_at"   description:"更新时间"`                          // 更新时间
}
