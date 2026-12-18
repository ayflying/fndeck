// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// Workspaces is the golang structure of table workspaces for DAO operations like Where/Data.
type Workspaces struct {
	g.Meta      `orm:"table:workspaces, do:true"`
	Id          any         // 工作空间主键 ID
	Slug        any         // 空间唯一标识（用于泛域名第二段，小写字母/数字/连字符）
	Name        any         // 空间显示名称
	OwnerUserId any         // 空间所有者用户 ID
	QuotaJson   any         // 空间资源配额配置（JSONB）
	CreatedAt   *gtime.Time // 创建时间
	UpdatedAt   *gtime.Time // 更新时间
	DeletedAt   *gtime.Time // 软删除时间
}
