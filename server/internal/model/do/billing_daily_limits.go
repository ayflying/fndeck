// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// BillingDailyLimits is the golang structure of table billing_daily_limits for DAO operations like Where/Data.
type BillingDailyLimits struct {
	g.Meta              `orm:"table:billing_daily_limits, do:true"`
	Id                  any         // 上限配置主键 ID
	UserId              any         // 所属个人用户 ID
	AppId               any         // 目标应用 ID（0 表示个人账号级全局上限）
	MaxDailyGbs         any         // 云函数每日最大资源使用量（GBs，0 表示不限）
	MaxDailyInvocations any         // 云函数每日最大调用次数（0 表示不限）
	MaxDailyEgressMb    any         // 云函数每日最大出网流量（MB，0 表示不限）
	MaxDailyRu          any         // 内置数据层每日最大读操作量（RU，0 表示不限）
	MaxDailyWu          any         // 内置数据层每日最大写操作量（WU，0 表示不限）
	MaxStorageMb        any         // 内置数据层最大累计存储容量（MB，0 表示不限）
	Enabled             any         // 是否启用该上限拦截规则
	CreatedAt           *gtime.Time // 创建时间
	UpdatedAt           *gtime.Time // 更新时间
}
