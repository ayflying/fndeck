// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// AppEnvs is the golang structure for table app_envs.
type AppEnvs struct {
	Id             int64       `json:"id"             orm:"id"               ` // 环境变量主键 ID
	AppId          int64       `json:"appId"          orm:"app_id"           ` // 所属应用 ID
	EnvKey         string      `json:"envKey"         orm:"env_key"          ` // 环境变量键名
	EnvValueCipher string      `json:"envValueCipher" orm:"env_value_cipher" ` // 环境变量密文值（AES-256-GCM）
	IsSecret       bool        `json:"isSecret"       orm:"is_secret"        ` // 是否敏感变量（为真时永不回显明文）
	CreatedAt      *gtime.Time `json:"createdAt"      orm:"created_at"       ` // 创建时间
	UpdatedAt      *gtime.Time `json:"updatedAt"      orm:"updated_at"       ` // 更新时间
}
