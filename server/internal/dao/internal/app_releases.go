// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// AppReleasesDao is the data access object for the table app_releases.
type AppReleasesDao struct {
	table    string             // table is the underlying table name of the DAO.
	group    string             // group is the database configuration group name of the current DAO.
	columns  AppReleasesColumns // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler // handlers for customized model modification.
}

// AppReleasesColumns defines and stores column names for the table app_releases.
type AppReleasesColumns struct {
	Id             string // 发布版本主键 ID
	AppId          string // 所属应用 ID
	VersionNo      string // 应用内递增版本号
	Mode           string // 本次发布轨道：code / image
	ArtifactPath   string // 代码包相对路径（位于 Hub 本地持久化卷）
	ArtifactSha256 string // 代码包内容 SHA-256 校验值
	DepsHash       string // 依赖清单规范化哈希（用于命中节点缓存）
	EntryPoint     string // 热加载代码入口文件
	ImageRef       string // 自定义容器镜像地址
	ContainerPort  string // 容器监听端口
	Status         string // 发布状态：pending / building_deps / active / superseded / failed
	BuildLogs      string // 装包或发布阶段摘要日志
	Note           string // 发布备注说明
	CreatedBy      string // 发布操作人用户 ID
	CreatedAt      string // 创建时间
	UpdatedAt      string // 更新时间
	CommandJson    string // 自定义容器镜像覆盖启动命令 JSON 数组（如 ["node","server.js"]），代码热加载模式为空
	PortRoutesJson string // 自定义镜像多端口路径路由 JSON 数组（如 [{"path":"/api","port":8080}]），代码热加载模式为空
}

// appReleasesColumns holds the columns for the table app_releases.
var appReleasesColumns = AppReleasesColumns{
	Id:             "id",
	AppId:          "app_id",
	VersionNo:      "version_no",
	Mode:           "mode",
	ArtifactPath:   "artifact_path",
	ArtifactSha256: "artifact_sha256",
	DepsHash:       "deps_hash",
	EntryPoint:     "entry_point",
	ImageRef:       "image_ref",
	ContainerPort:  "container_port",
	Status:         "status",
	BuildLogs:      "build_logs",
	Note:           "note",
	CreatedBy:      "created_by",
	CreatedAt:      "created_at",
	UpdatedAt:      "updated_at",
	CommandJson:    "command_json",
	PortRoutesJson: "port_routes_json",
}

// NewAppReleasesDao creates and returns a new DAO object for table data access.
func NewAppReleasesDao(handlers ...gdb.ModelHandler) *AppReleasesDao {
	return &AppReleasesDao{
		group:    "default",
		table:    "app_releases",
		columns:  appReleasesColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *AppReleasesDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *AppReleasesDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *AppReleasesDao) Columns() AppReleasesColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *AppReleasesDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *AppReleasesDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *AppReleasesDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
