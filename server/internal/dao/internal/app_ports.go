// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// AppPortsDao is the data access object for the table app_ports.
type AppPortsDao struct {
	table    string             // table is the underlying table name of the DAO.
	group    string             // group is the database configuration group name of the current DAO.
	columns  AppPortsColumns    // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler // handlers for customized model modification.
}

// AppPortsColumns defines and stores column names for the table app_ports.
type AppPortsColumns struct {
	Id            string // 端口映射主键 ID
	AppId         string // 所属应用 ID
	Protocol      string // 传输层协议：tcp 或 udp（KCP/游戏服选 udp）
	ContainerPort string // 容器内部业务监听端口（1~65535）
	PublicPort    string // 边缘网关公网端口池自动分配或指定的对外端口
	Enabled       string // 是否启用对外转发
	Note          string // 端口用途备注（如 KCP战斗服、TCP游戏网关）
	CreatedAt     string // 创建时间
	UpdatedAt     string // 更新时间
	DeletedAt     string // 软删除时间
}

// appPortsColumns holds the columns for the table app_ports.
var appPortsColumns = AppPortsColumns{
	Id:            "id",
	AppId:         "app_id",
	Protocol:      "protocol",
	ContainerPort: "container_port",
	PublicPort:    "public_port",
	Enabled:       "enabled",
	Note:          "note",
	CreatedAt:     "created_at",
	UpdatedAt:     "updated_at",
	DeletedAt:     "deleted_at",
}

// NewAppPortsDao creates and returns a new DAO object for table data access.
func NewAppPortsDao(handlers ...gdb.ModelHandler) *AppPortsDao {
	return &AppPortsDao{
		group:    "default",
		table:    "app_ports",
		columns:  appPortsColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *AppPortsDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *AppPortsDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *AppPortsDao) Columns() AppPortsColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *AppPortsDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *AppPortsDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *AppPortsDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
