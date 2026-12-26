// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// AppKv is the golang structure for table app_kv.
type AppKv struct {
	AppId     int64       `json:"appId"     orm:"app_id"     ` // 所属应用 ID（强隔离命名空间）
	KvKey     string      `json:"kvKey"     orm:"kv_key"     ` // 键名（支持按前缀查询）
	KvValue   string      `json:"kvValue"   orm:"kv_value"   ` // JSONB 格式键值内容
	ExpiresAt *gtime.Time `json:"expiresAt" orm:"expires_at" ` // 过期时间（NULL 表示永不过期）
	CreatedAt *gtime.Time `json:"createdAt" orm:"created_at" ` // 创建时间
	UpdatedAt *gtime.Time `json:"updatedAt" orm:"updated_at" ` // 更新时间
	Version   int64       `json:"version"   orm:"version"    ` // 记录版本号（每次写入/局部合并/原子增减自动递增，用于乐观锁 CAS 与安全解锁）
}
