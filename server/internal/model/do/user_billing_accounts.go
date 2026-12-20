// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// UserBillingAccounts is the golang structure of table user_billing_accounts for DAO operations like Where/Data.
type UserBillingAccounts struct {
	g.Meta             `orm:"table:user_billing_accounts, do:true"`
	Id                 any         // 计费账户主键 ID
	UserId             any         // 关联个人用户 ID（全局唯一）
	BalanceMicro       any         // 正式可用余额（微元，可为负数表示欠费）
	FreeCreditMicro    any         // 赠送体验金或免费抵扣额度（微元，结算时优先扣减）
	CreditLimitMicro   any         // 允许透支信用额度（微元）
	TotalConsumedMicro any         // 历史累计已出账消费总额（微元）
	Status             any         // 账户状态：active（正常）/ overdue（欠费停服）/ frozen（人工冻结）
	OverdueSince       *gtime.Time // 首次进入欠费状态的时间
	CreatedAt          *gtime.Time // 创建时间
	UpdatedAt          *gtime.Time // 更新时间
}
