// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// AppEnvs is the golang structure of table app_envs for DAO operations like Where/Data.
type AppEnvs struct {
	g.Meta         `orm:"table:app_envs, do:true"`
	Id             any         // 环境变量主键 ID
	AppId          any         // 所属应用 ID
	EnvKey         any         // 环境变量键名
	EnvValueCipher any         // 环境变量密文值（AES-256-GCM）
	IsSecret       any         // 是否敏感变量（为真时永不回显明文）
	CreatedAt      *gtime.Time // 创建时间
	UpdatedAt      *gtime.Time // 更新时间
}
