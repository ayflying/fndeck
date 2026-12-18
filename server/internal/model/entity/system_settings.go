// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// SystemSettings is the golang structure for table system_settings.
type SystemSettings struct {
	Id          int64       `json:"id"          orm:"id"           ` // 配置主键 ID
	SettingKey  string      `json:"settingKey"  orm:"setting_key"  ` // 配置键名（如 otlp、s3、general）
	ValueCipher string      `json:"valueCipher" orm:"value_cipher" ` // 配置 JSON 密文（AES-256-GCM 加密编码）
	UpdatedBy   int64       `json:"updatedBy"   orm:"updated_by"   ` // 最后修改人用户 ID
	CreatedAt   *gtime.Time `json:"createdAt"   orm:"created_at"   ` // 创建时间
	UpdatedAt   *gtime.Time `json:"updatedAt"   orm:"updated_at"   ` // 更新时间
}
