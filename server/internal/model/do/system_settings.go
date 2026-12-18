// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// SystemSettings is the golang structure of table system_settings for DAO operations like Where/Data.
type SystemSettings struct {
	g.Meta      `orm:"table:system_settings, do:true"`
	Id          any         // 配置主键 ID
	SettingKey  any         // 配置键名（如 otlp、s3、general）
	ValueCipher any         // 配置 JSON 密文（AES-256-GCM 加密编码）
	UpdatedBy   any         // 最后修改人用户 ID
	CreatedAt   *gtime.Time // 创建时间
	UpdatedAt   *gtime.Time // 更新时间
}
