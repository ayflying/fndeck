// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// AppMigrationsDao is the data access object for the table app_migrations.
type AppMigrationsDao struct {
	table    string               // table is the underlying table name of the DAO.
	group    string               // group is the database configuration group name of the current DAO.
	columns  AppMigrationsColumns // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler   // handlers for customized model modification.
}

// AppMigrationsColumns defines and stores column names for the table app_migrations.
type AppMigrationsColumns struct {
	Id                    string // 迁移任务主键 ID
	AppId                 string // 待迁移应用 ID
	WorkspaceId           string // 所属工作空间 ID
	OperatorUserId        string // 发起迁移的操作用户 ID
	SourcePoolId          string // 源计算节点池 ID
	TargetPoolId          string // 目标计算节点池 ID
	SourcePoolSlug        string // 源计算节点池标识
	TargetPoolSlug        string // 目标计算节点池标识
	SourceNodeId          string // 源执行节点 ID
	TargetNodeId          string // 目标执行节点 ID
	SourcePgNodeId        string // 源 PG 数据节点 ID（0 表示平台主库或未开通）
	TargetPgNodeId        string // 目标 PG 数据节点 ID（0 表示平台主库或未开通）
	SourceRedisNodeId     string // 源 Redis 数据节点 ID（0 表示默认/系统 Redis）
	TargetRedisNodeId     string // 目标 Redis 数据节点 ID（0 表示默认/系统 Redis）
	SourceStatus          string // 迁移前应用运行状态快照（用于失败回退恢复）
	SourceScaleConfigJson string // 迁移前扩缩容配置快照 JSON（用于失败回退恢复）
	MigratePg             string // 是否需要跨 PG 实例搬迁独立 Schema 数据
	MigrateRedis          string // 是否需要跨 Redis 实例搬迁 KV 数据
	DataFrozen            string // 当前是否处于数据写入冻结窗口（纯算力迁移为 false 实现零停机）
	Status                string // 迁移总状态：running / succeeded / rolled_back / failed
	Stage                 string // 当前执行阶段：preflight / migrate_pg / migrate_redis / deploy_target / cutover / cleanup / rolling_back / done
	Progress              string // 迁移进度百分比（0-100）
	RetryCount            string // 本次迁移累计自动重试次数
	MaxRetries            string // 单阶段最大自动重试次数
	ErrorMessage          string // 失败或触发自动回退的错误原因
	LogsText              string // 迁移阶段时间线与重试/回退日志文本
	StartedAt             string // 迁移任务开始时间
	FinishedAt            string // 迁移任务结束时间
	CreatedAt             string // 记录创建时间
	UpdatedAt             string // 记录最后更新时间
}

// appMigrationsColumns holds the columns for the table app_migrations.
var appMigrationsColumns = AppMigrationsColumns{
	Id:                    "id",
	AppId:                 "app_id",
	WorkspaceId:           "workspace_id",
	OperatorUserId:        "operator_user_id",
	SourcePoolId:          "source_pool_id",
	TargetPoolId:          "target_pool_id",
	SourcePoolSlug:        "source_pool_slug",
	TargetPoolSlug:        "target_pool_slug",
	SourceNodeId:          "source_node_id",
	TargetNodeId:          "target_node_id",
	SourcePgNodeId:        "source_pg_node_id",
	TargetPgNodeId:        "target_pg_node_id",
	SourceRedisNodeId:     "source_redis_node_id",
	TargetRedisNodeId:     "target_redis_node_id",
	SourceStatus:          "source_status",
	SourceScaleConfigJson: "source_scale_config_json",
	MigratePg:             "migrate_pg",
	MigrateRedis:          "migrate_redis",
	DataFrozen:            "data_frozen",
	Status:                "status",
	Stage:                 "stage",
	Progress:              "progress",
	RetryCount:            "retry_count",
	MaxRetries:            "max_retries",
	ErrorMessage:          "error_message",
	LogsText:              "logs_text",
	StartedAt:             "started_at",
	FinishedAt:            "finished_at",
	CreatedAt:             "created_at",
	UpdatedAt:             "updated_at",
}

// NewAppMigrationsDao creates and returns a new DAO object for table data access.
func NewAppMigrationsDao(handlers ...gdb.ModelHandler) *AppMigrationsDao {
	return &AppMigrationsDao{
		group:    "default",
		table:    "app_migrations",
		columns:  appMigrationsColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *AppMigrationsDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *AppMigrationsDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *AppMigrationsDao) Columns() AppMigrationsColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *AppMigrationsDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *AppMigrationsDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *AppMigrationsDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
