// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// BillingLedger is the golang structure of table billing_ledger for DAO operations like Where/Data.
type BillingLedger struct {
	g.Meta               `orm:"table:billing_ledger, do:true"`
	Id                   any         // 流水主键 ID
	UserId               any         // 个人用户 ID
	EntryType            any         // 流水类型：usage_charge / admin_adjust / grant_credit / credit_limit / recharge / plan_purchase / plan_refund
	AmountMicro          any         // 正式余额变动金额（微元，正数入账、负数扣费）
	FreeCreditDeltaMicro any         // 赠送体验金变动金额（微元，正数发放、负数抵扣）
	BalanceAfterMicro    any         // 变动后正式余额快照（微元）
	FreeCreditAfterMicro any         // 变动后体验金快照（微元）
	RefKey               any         // 幂等业务关联键（如 hourly:2026122015:u12、adjust:<uuid>）
	OperatorUserId       any         // 操作人用户 ID（系统自动结算为 0）
	Remark               any         // 中文摘要说明
	CreatedAt            *gtime.Time // 入账时间
}
