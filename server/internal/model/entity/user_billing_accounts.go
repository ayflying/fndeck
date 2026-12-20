// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// UserBillingAccounts is the golang structure for table user_billing_accounts.
type UserBillingAccounts struct {
	Id                 int64       `json:"id"                   orm:"id"                   description:"计费账户主键 ID"`                                    // 计费账户主键 ID
	UserId             int64       `json:"user_id"              orm:"user_id"              description:"关联个人用户 ID（全局唯一）"`                              // 关联个人用户 ID（全局唯一）
	BalanceMicro       int64       `json:"balance_micro"        orm:"balance_micro"        description:"正式可用余额（微元，可为负数表示欠费）"`                          // 正式可用余额（微元，可为负数表示欠费）
	FreeCreditMicro    int64       `json:"free_credit_micro"    orm:"free_credit_micro"    description:"赠送体验金或免费抵扣额度（微元，结算时优先扣减）"`                     // 赠送体验金或免费抵扣额度（微元，结算时优先扣减）
	CreditLimitMicro   int64       `json:"credit_limit_micro"   orm:"credit_limit_micro"   description:"允许透支信用额度（微元）"`                                 // 允许透支信用额度（微元）
	TotalConsumedMicro int64       `json:"total_consumed_micro" orm:"total_consumed_micro" description:"历史累计已出账消费总额（微元）"`                              // 历史累计已出账消费总额（微元）
	Status             string      `json:"status"               orm:"status"               description:"账户状态：active（正常）/ overdue（欠费停服）/ frozen（人工冻结）"` // 账户状态：active（正常）/ overdue（欠费停服）/ frozen（人工冻结）
	OverdueSince       *gtime.Time `json:"overdue_since"        orm:"overdue_since"        description:"首次进入欠费状态的时间"`                                  // 首次进入欠费状态的时间
	CreatedAt          *gtime.Time `json:"created_at"           orm:"created_at"           description:"创建时间"`                                         // 创建时间
	UpdatedAt          *gtime.Time `json:"updated_at"           orm:"updated_at"           description:"更新时间"`                                         // 更新时间
}
