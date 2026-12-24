// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// BillingUsageHourlyDao is the data access object for the table billing_usage_hourly.
type BillingUsageHourlyDao struct {
	table    string                    // table is the underlying table name of the DAO.
	group    string                    // group is the database configuration group name of the current DAO.
	columns  BillingUsageHourlyColumns // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler        // handlers for customized model modification.
}

// BillingUsageHourlyColumns defines and stores column names for the table billing_usage_hourly.
type BillingUsageHourlyColumns struct {
	Id                  string // 小时账单主键 ID
	HourBucket          string // 整点小时槽位时间
	UserId              string // 结算个人用户 ID（空间所有者）
	WorkspaceId         string // 所属工作空间 ID
	AppId               string // 对应应用 ID
	PoolId              string // 结算时所属节点池 ID
	PoolMultiplier      string // 结算时节点池费率倍率快照
	FnInvocations       string // 本小时云函数有效调用次数
	FnGbs               string // 本小时云函数活跃资源使用量（GBs）
	FnIdleGbs           string // 本小时云函数常驻保活使用量（GBs）
	FnEgressBytes       string // 本小时云函数网关出网流量（字节）
	DbStorageBytes      string // 本小时采样的数据层存储占用均值（字节）
	DbRu                string // 本小时数据层读操作量（RU）
	DbWu                string // 本小时数据层写操作量（WU）
	CostFnMicro         string // 本小时云函数计算部分费用（微元）
	CostDbMicro         string // 本小时内置数据层部分费用（微元）
	CostTotalMicro      string // 本小时合计应付费用（微元）
	PricingSnapshotJson string // 结算时刻生效单价快照 JSON（用于历史对账）
	SettledAt           string // 结算完成时间
	CreatedAt           string // 创建时间
	UpdatedAt           string // 更新时间
	StorageBytes        string // 本小时采样的应用云存储占用容量（字节）
	StorageUploadOps    string // 本小时应用云存储上传请求次数
	StorageDownloadOps  string // 本小时应用云存储下载请求次数
	StorageEgressBytes  string // 本小时应用云存储下载出网流量（字节）
	StaticBytes         string // 本小时采样的前端静态托管生效容量（字节）
	StaticRequests      string // 本小时前端静态托管访问次数
	StaticEgressBytes   string // 本小时前端静态托管出网流量（字节）
	FnVcpuSec           string // 本小时云函数活跃 CPU 使用量（vCPU·秒）
	FnIdleVcpuSec       string // 本小时云函数常驻保活 CPU 使用量（vCPU·秒）
}

// billingUsageHourlyColumns holds the columns for the table billing_usage_hourly.
var billingUsageHourlyColumns = BillingUsageHourlyColumns{
	Id:                  "id",
	HourBucket:          "hour_bucket",
	UserId:              "user_id",
	WorkspaceId:         "workspace_id",
	AppId:               "app_id",
	PoolId:              "pool_id",
	PoolMultiplier:      "pool_multiplier",
	FnInvocations:       "fn_invocations",
	FnGbs:               "fn_gbs",
	FnIdleGbs:           "fn_idle_gbs",
	FnEgressBytes:       "fn_egress_bytes",
	DbStorageBytes:      "db_storage_bytes",
	DbRu:                "db_ru",
	DbWu:                "db_wu",
	CostFnMicro:         "cost_fn_micro",
	CostDbMicro:         "cost_db_micro",
	CostTotalMicro:      "cost_total_micro",
	PricingSnapshotJson: "pricing_snapshot_json",
	SettledAt:           "settled_at",
	CreatedAt:           "created_at",
	UpdatedAt:           "updated_at",
	StorageBytes:        "storage_bytes",
	StorageUploadOps:    "storage_upload_ops",
	StorageDownloadOps:  "storage_download_ops",
	StorageEgressBytes:  "storage_egress_bytes",
	StaticBytes:         "static_bytes",
	StaticRequests:      "static_requests",
	StaticEgressBytes:   "static_egress_bytes",
	FnVcpuSec:           "fn_vcpu_sec",
	FnIdleVcpuSec:       "fn_idle_vcpu_sec",
}

// NewBillingUsageHourlyDao creates and returns a new DAO object for table data access.
func NewBillingUsageHourlyDao(handlers ...gdb.ModelHandler) *BillingUsageHourlyDao {
	return &BillingUsageHourlyDao{
		group:    "default",
		table:    "billing_usage_hourly",
		columns:  billingUsageHourlyColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *BillingUsageHourlyDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *BillingUsageHourlyDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *BillingUsageHourlyDao) Columns() BillingUsageHourlyColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *BillingUsageHourlyDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *BillingUsageHourlyDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *BillingUsageHourlyDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
