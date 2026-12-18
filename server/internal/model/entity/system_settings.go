// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// SystemSettings is the golang structure for table system_settings.
type SystemSettings struct {
	Id          int64       `json:"id"           orm:"id"           description:"配置主键 ID"`                      // 配置主键 ID
	SettingKey  string      `json:"setting_key"  orm:"setting_key"  description:"配置键名（如 otlp、s3、general）"`      // 配置键名（如 otlp、s3、general）
	ValueCipher string      `json:"value_cipher" orm:"value_cipher" description:"配置 JSON 密文（AES-256-GCM 加密编码）"` // 配置 JSON 密文（AES-256-GCM 加密编码）
	UpdatedBy   int64       `json:"updated_by"   orm:"updated_by"   description:"最后修改人用户 ID"`                   // 最后修改人用户 ID
	CreatedAt   *gtime.Time `json:"created_at"   orm:"created_at"   description:"创建时间"`                         // 创建时间
	UpdatedAt   *gtime.Time `json:"updated_at"   orm:"updated_at"   description:"更新时间"`                         // 更新时间
}
