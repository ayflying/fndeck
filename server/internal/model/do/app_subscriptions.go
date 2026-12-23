// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// AppSubscriptions is the golang structure of table app_subscriptions for DAO operations like Where/Data.
type AppSubscriptions struct {
	g.Meta            `orm:"table:app_subscriptions, do:true"`
	Id                any         // 订阅记录主键 ID
	AppId             any         // 所属迷你应用 ID
	UserId            any         // 结算所属个人用户 ID（工作空间所有者）
	PlanId            any         // 关联套餐模板 ID
	PlanCode          any         // 订阅时刻套餐编码快照
	PlanName          any         // 订阅时刻套餐名称快照
	Status            any         // 订阅状态：active（生效中）/ expired（已到期）/ cancelled（已降级、退订或升配替代）
	PeriodStart       *gtime.Time // 当前套餐周期开始时间
	PeriodEnd         *gtime.Time // 当前套餐周期结束时间
	OveragePayg       any         // 超出套餐额度后是否自动转按量计费（false 时超额返回 429 拦截）
	AutoRenew         any         // 到期后是否自动续订（免费套餐默认自动顺延周期）
	PaidMicro         any         // 本次订阅实付金额（微元）
	QuotaSnapshotJson any         // 订阅时刻锁定的十四项配额 JSON 快照
	CreatedAt         *gtime.Time // 创建时间
	UpdatedAt         *gtime.Time // 更新时间
}
