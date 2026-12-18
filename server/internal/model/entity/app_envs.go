// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// AppEnvs is the golang structure for table app_envs.
type AppEnvs struct {
	Id             int64       `json:"id"               orm:"id"               description:"环境变量主键 ID"`            // 环境变量主键 ID
	AppId          int64       `json:"app_id"           orm:"app_id"           description:"所属应用 ID"`              // 所属应用 ID
	EnvKey         string      `json:"env_key"          orm:"env_key"          description:"环境变量键名"`               // 环境变量键名
	EnvValueCipher string      `json:"env_value_cipher" orm:"env_value_cipher" description:"环境变量密文值（AES-256-GCM）"` // 环境变量密文值（AES-256-GCM）
	IsSecret       bool        `json:"is_secret"        orm:"is_secret"        description:"是否敏感变量（为真时永不回显明文）"`    // 是否敏感变量（为真时永不回显明文）
	CreatedAt      *gtime.Time `json:"created_at"       orm:"created_at"       description:"创建时间"`                 // 创建时间
	UpdatedAt      *gtime.Time `json:"updated_at"       orm:"updated_at"       description:"更新时间"`                 // 更新时间
}
