// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// BillingLedger is the golang structure for table billing_ledger.
type BillingLedger struct {
	Id                   int64       `json:"id"                      orm:"id"                      description:"流水主键 ID"`                                                                                                 // 流水主键 ID
	UserId               int64       `json:"user_id"                 orm:"user_id"                 description:"个人用户 ID"`                                                                                                 // 个人用户 ID
	EntryType            string      `json:"entry_type"              orm:"entry_type"              description:"流水类型：usage_charge / admin_adjust / grant_credit / credit_limit / recharge / plan_purchase / plan_refund"` // 流水类型：usage_charge / admin_adjust / grant_credit / credit_limit / recharge / plan_purchase / plan_refund
	AmountMicro          int64       `json:"amount_micro"            orm:"amount_micro"            description:"正式余额变动金额（微元，正数入账、负数扣费）"`                                                                                  // 正式余额变动金额（微元，正数入账、负数扣费）
	FreeCreditDeltaMicro int64       `json:"free_credit_delta_micro" orm:"free_credit_delta_micro" description:"赠送体验金变动金额（微元，正数发放、负数抵扣）"`                                                                                 // 赠送体验金变动金额（微元，正数发放、负数抵扣）
	BalanceAfterMicro    int64       `json:"balance_after_micro"     orm:"balance_after_micro"     description:"变动后正式余额快照（微元）"`                                                                                           // 变动后正式余额快照（微元）
	FreeCreditAfterMicro int64       `json:"free_credit_after_micro" orm:"free_credit_after_micro" description:"变动后体验金快照（微元）"`                                                                                            // 变动后体验金快照（微元）
	RefKey               string      `json:"ref_key"                 orm:"ref_key"                 description:"幂等业务关联键（如 hourly:2026122015:u12、adjust:<uuid>）"`                                                          // 幂等业务关联键（如 hourly:2026122015:u12、adjust:<uuid>）
	OperatorUserId       int64       `json:"operator_user_id"        orm:"operator_user_id"        description:"操作人用户 ID（系统自动结算为 0）"`                                                                                     // 操作人用户 ID（系统自动结算为 0）
	Remark               string      `json:"remark"                  orm:"remark"                  description:"中文摘要说明"`                                                                                                  // 中文摘要说明
	CreatedAt            *gtime.Time `json:"created_at"              orm:"created_at"              description:"入账时间"`                                                                                                    // 入账时间
}
