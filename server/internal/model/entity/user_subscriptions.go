// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// UserSubscriptions is the golang structure for table user_subscriptions.
type UserSubscriptions struct {
	Id                int64       `json:"id"                  orm:"id"                  description:"订阅记录主键 ID"`                                           // 订阅记录主键 ID
	UserId            int64       `json:"user_id"             orm:"user_id"             description:"订阅所属个人用户 ID"`                                         // 订阅所属个人用户 ID
	PlanId            int64       `json:"plan_id"             orm:"plan_id"             description:"关联套餐模板 ID"`                                           // 关联套餐模板 ID
	PlanCode          string      `json:"plan_code"           orm:"plan_code"           description:"订阅时刻套餐编码快照"`                                          // 订阅时刻套餐编码快照
	PlanName          string      `json:"plan_name"           orm:"plan_name"           description:"订阅时刻套餐名称快照"`                                          // 订阅时刻套餐名称快照
	Status            string      `json:"status"              orm:"status"              description:"订阅状态：active（生效中）/ expired（已到期）/ cancelled（已退订或升配替代）"` // 订阅状态：active（生效中）/ expired（已到期）/ cancelled（已退订或升配替代）
	PeriodStart       *gtime.Time `json:"period_start"        orm:"period_start"        description:"当前套餐周期开始时间"`                                          // 当前套餐周期开始时间
	PeriodEnd         *gtime.Time `json:"period_end"          orm:"period_end"          description:"当前套餐周期结束时间"`                                          // 当前套餐周期结束时间
	OveragePayg       bool        `json:"overage_payg"        orm:"overage_payg"        description:"超出套餐额度后是否自动转按量计费（false 时超额返回 429 拦截）"`                // 超出套餐额度后是否自动转按量计费（false 时超额返回 429 拦截）
	AutoRenew         bool        `json:"auto_renew"          orm:"auto_renew"          description:"到期后是否自动续订"`                                           // 到期后是否自动续订
	PaidMicro         int64       `json:"paid_micro"          orm:"paid_micro"          description:"本次订阅实付金额（微元）"`                                        // 本次订阅实付金额（微元）
	QuotaSnapshotJson string      `json:"quota_snapshot_json" orm:"quota_snapshot_json" description:"订阅时刻锁定的十四项配额 JSON 快照"`                                // 订阅时刻锁定的十四项配额 JSON 快照
	CreatedAt         *gtime.Time `json:"created_at"          orm:"created_at"          description:"创建时间"`                                                // 创建时间
	UpdatedAt         *gtime.Time `json:"updated_at"          orm:"updated_at"          description:"更新时间"`                                                // 更新时间
}
