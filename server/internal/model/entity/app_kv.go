// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// AppKv is the golang structure for table app_kv.
type AppKv struct {
	AppId     int64       `json:"app_id"     orm:"app_id"     description:"所属应用 ID（强隔离命名空间）"`  // 所属应用 ID（强隔离命名空间）
	KvKey     string      `json:"kv_key"     orm:"kv_key"     description:"键名（支持按前缀查询）"`       // 键名（支持按前缀查询）
	KvValue   string      `json:"kv_value"   orm:"kv_value"   description:"JSONB 格式键值内容"`      // JSONB 格式键值内容
	ExpiresAt *gtime.Time `json:"expires_at" orm:"expires_at" description:"过期时间（NULL 表示永不过期）"` // 过期时间（NULL 表示永不过期）
	CreatedAt *gtime.Time `json:"created_at" orm:"created_at" description:"创建时间"`              // 创建时间
	UpdatedAt *gtime.Time `json:"updated_at" orm:"updated_at" description:"更新时间"`              // 更新时间
}
