// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// DataNodesDao is the data access object for the table data_nodes.
type DataNodesDao struct {
	table    string             // table is the underlying table name of the DAO.
	group    string             // group is the database configuration group name of the current DAO.
	columns  DataNodesColumns   // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler // handlers for customized model modification.
}

// DataNodesColumns defines and stores column names for the table data_nodes.
type DataNodesColumns struct {
	Id              string // 数据节点主键 ID
	PoolId          string // 归属数据池 ID
	Name            string // 数据节点名称（如 pg-243-01、redis-kv-01）
	EngineType      string // 引擎类型：pg / redis
	Mode            string // 部署形态：standalone / primary_replica / sentinel / cluster
	DsnCipher       string // 主库或集群连接串 AES-256-GCM 密文
	ReadDsnCipher   string // 可选只读副本连接串 AES-256-GCM 密文（PG 读写分离）
	ExtraJson       string // 扩展配置 JSON（如 Redis Sentinel master_name 等）
	EndpointPreview string // 脱敏后的主机端口摘要（绝不含密码，仅用于界面展示）
	Status          string // 节点状态：online / offline / draining
	LastCheckAt     string // 最近一次连通性探测时间
	LastError       string // 最近一次探测失败摘要
	CreatedAt       string // 创建时间
	UpdatedAt       string // 更新时间
	DeletedAt       string // 软删除时间
}

// dataNodesColumns holds the columns for the table data_nodes.
var dataNodesColumns = DataNodesColumns{
	Id:              "id",
	PoolId:          "pool_id",
	Name:            "name",
	EngineType:      "engine_type",
	Mode:            "mode",
	DsnCipher:       "dsn_cipher",
	ReadDsnCipher:   "read_dsn_cipher",
	ExtraJson:       "extra_json",
	EndpointPreview: "endpoint_preview",
	Status:          "status",
	LastCheckAt:     "last_check_at",
	LastError:       "last_error",
	CreatedAt:       "created_at",
	UpdatedAt:       "updated_at",
	DeletedAt:       "deleted_at",
}

// NewDataNodesDao creates and returns a new DAO object for table data access.
func NewDataNodesDao(handlers ...gdb.ModelHandler) *DataNodesDao {
	return &DataNodesDao{
		group:    "default",
		table:    "data_nodes",
		columns:  dataNodesColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *DataNodesDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *DataNodesDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *DataNodesDao) Columns() DataNodesColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *DataNodesDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *DataNodesDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *DataNodesDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
