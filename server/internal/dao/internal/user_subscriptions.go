// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// UserSubscriptionsDao is the data access object for the table user_subscriptions.
type UserSubscriptionsDao struct {
	table    string                   // table is the underlying table name of the DAO.
	group    string                   // group is the database configuration group name of the current DAO.
	columns  UserSubscriptionsColumns // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler       // handlers for customized model modification.
}

// UserSubscriptionsColumns defines and stores column names for the table user_subscriptions.
type UserSubscriptionsColumns struct {
	Id                string // 订阅记录主键 ID
	UserId            string // 订阅所属个人用户 ID
	PlanId            string // 关联套餐模板 ID
	PlanCode          string // 订阅时刻套餐编码快照
	PlanName          string // 订阅时刻套餐名称快照
	Status            string // 订阅状态：active（生效中）/ expired（已到期）/ cancelled（已退订或升配替代）
	PeriodStart       string // 当前套餐周期开始时间
	PeriodEnd         string // 当前套餐周期结束时间
	OveragePayg       string // 超出套餐额度后是否自动转按量计费（false 时超额返回 429 拦截）
	AutoRenew         string // 到期后是否自动续订
	PaidMicro         string // 本次订阅实付金额（微元）
	QuotaSnapshotJson string // 订阅时刻锁定的十四项配额 JSON 快照
	CreatedAt         string // 创建时间
	UpdatedAt         string // 更新时间
}

// userSubscriptionsColumns holds the columns for the table user_subscriptions.
var userSubscriptionsColumns = UserSubscriptionsColumns{
	Id:                "id",
	UserId:            "user_id",
	PlanId:            "plan_id",
	PlanCode:          "plan_code",
	PlanName:          "plan_name",
	Status:            "status",
	PeriodStart:       "period_start",
	PeriodEnd:         "period_end",
	OveragePayg:       "overage_payg",
	AutoRenew:         "auto_renew",
	PaidMicro:         "paid_micro",
	QuotaSnapshotJson: "quota_snapshot_json",
	CreatedAt:         "created_at",
	UpdatedAt:         "updated_at",
}

// NewUserSubscriptionsDao creates and returns a new DAO object for table data access.
func NewUserSubscriptionsDao(handlers ...gdb.ModelHandler) *UserSubscriptionsDao {
	return &UserSubscriptionsDao{
		group:    "default",
		table:    "user_subscriptions",
		columns:  userSubscriptionsColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *UserSubscriptionsDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *UserSubscriptionsDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *UserSubscriptionsDao) Columns() UserSubscriptionsColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *UserSubscriptionsDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *UserSubscriptionsDao) Ctx(ctx context.Context) *gdb.Model {
	model := dao.DB().Model(dao.table)
	for _, handler := range dao.handlers {
		model = handler(model)
	}
	return model.Safe().Ctx(ctx)
}

// Transaction wraps the transaction logic using function f.
// It rolls back the transaction and returns the error if function f returns a non-nil error.
// It commits the transaction and returns nil if function f returns nil.
//
// Note: Do not commit or roll back the transaction in function f,
// as it is automatically handled by this function.
func (dao *UserSubscriptionsDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
