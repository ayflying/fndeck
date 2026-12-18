// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// AppCronsDao is the data access object for the table app_crons.
type AppCronsDao struct {
	table    string             // table is the underlying table name of the DAO.
	group    string             // group is the database configuration group name of the current DAO.
	columns  AppCronsColumns    // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler // handlers for customized model modification.
}

// AppCronsColumns defines and stores column names for the table app_crons.
type AppCronsColumns struct {
	Id             string // 定时任务主键 ID
	AppId          string // 归属应用 ID
	Name           string // 任务名称（同一应用内未删除唯一）
	Schedule       string // 标准 5 段 Cron 表达式（分 时 日 月 周，如 */5 * * * *）
	Timezone       string // 调度时区（默认 Asia/Shanghai）
	HttpMethod     string // 触发 HTTP 方法（GET/POST/PUT/DELETE）
	TargetPath     string // 触发相对路径（如 /cron/sync）
	PayloadJson    string // 可选 JSON 请求体（仅非 GET 请求发送）
	Enabled        string // 是否启用该定时任务
	LastRunAt      string // 最近一次触发时间
	LastStatusCode string // 最近一次触发返回的 HTTP 状态码
	LastDurationMs string // 最近一次触发耗时（毫秒）
	LastError      string // 最近一次触发错误信息（成功为空）
	CreatedAt      string // 创建时间
	UpdatedAt      string // 更新时间
	DeletedAt      string // 软删除时间
}

// appCronsColumns holds the columns for the table app_crons.
var appCronsColumns = AppCronsColumns{
	Id:             "id",
	AppId:          "app_id",
	Name:           "name",
	Schedule:       "schedule",
	Timezone:       "timezone",
	HttpMethod:     "http_method",
	TargetPath:     "target_path",
	PayloadJson:    "payload_json",
	Enabled:        "enabled",
	LastRunAt:      "last_run_at",
	LastStatusCode: "last_status_code",
	LastDurationMs: "last_duration_ms",
	LastError:      "last_error",
	CreatedAt:      "created_at",
	UpdatedAt:      "updated_at",
	DeletedAt:      "deleted_at",
}

// NewAppCronsDao creates and returns a new DAO object for table data access.
func NewAppCronsDao(handlers ...gdb.ModelHandler) *AppCronsDao {
	return &AppCronsDao{
		group:    "default",
		table:    "app_crons",
		columns:  appCronsColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *AppCronsDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *AppCronsDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *AppCronsDao) Columns() AppCronsColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *AppCronsDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *AppCronsDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *AppCronsDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
