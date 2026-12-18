// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// ApiTokens is the golang structure of table api_tokens for DAO operations like Where/Data.
type ApiTokens struct {
	g.Meta      `orm:"table:api_tokens, do:true"`
	Id          any         // 令牌主键 ID
	UserId      any         // 令牌所属用户 ID
	WorkspaceId any         // 限定作用的工作空间 ID（NULL 表示按用户权限跨空间）
	Name        any         // 令牌备注名称
	TokenPrefix any         // 令牌明文前缀（用于界面展示识别）
	TokenHash   any         // 完整令牌 SHA-256 哈希值
	Scopes      any         // 授权范围列表（JSONB 数组）
	LastUsedAt  *gtime.Time // 最近使用时间
	ExpiresAt   *gtime.Time // 过期时间（NULL 表示永不过期）
	RevokedAt   *gtime.Time // 吊销时间
	CreatedAt   *gtime.Time // 创建时间
	UpdatedAt   *gtime.Time // 更新时间
}
