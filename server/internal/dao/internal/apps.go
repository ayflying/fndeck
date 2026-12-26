// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// AppsDao is the data access object for the table apps.
type AppsDao struct {
	table    string             // table is the underlying table name of the DAO.
	group    string             // group is the database configuration group name of the current DAO.
	columns  AppsColumns        // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler // handlers for customized model modification.
}

// AppsColumns defines and stores column names for the table apps.
type AppsColumns struct {
	Id              string // 应用主键 ID
	WorkspaceId     string // 所属工作空间 ID
	PoolId          string // 目标调度节点池 ID
	AssignedNodeId  string // 当前绑定执行节点 ID
	Slug            string // 应用短名（空间内唯一，构成泛域名第一段）
	Mode            string // 运行轨道：code（代码热加载）/ image（自定义镜像）
	Runtime         string // 代码运行时：node / python（mode=code 时有效）
	ActiveReleaseId string // 当前生效的发布版本 ID
	AuthMode        string // 公网访问控制：public / token
	AccessTokenHash string // 应用访问令牌 SHA-256 哈希（auth_mode=token 时有效）
	DataTokenHash   string // 应用内置数据 API 专属令牌 SHA-256 哈希
	EnablePostgres  string // 是否开启独立 PostgreSQL Schema
	PgSchemaName    string // 自动分配的独立 PostgreSQL Schema 名称
	PgDsnCipher     string // 加密存储的独立 PostgreSQL 连接串（AES-256-GCM）
	ScaleConfigJson string // 扩缩容与资源上限配置（JSONB）
	RateLimitQps    string // 网关入口默认 QPS 限流阈值
	Status          string // 应用当前状态：created / deploying / sleeping / running / error
	CreatedAt       string // 创建时间
	UpdatedAt       string // 更新时间
	DeletedAt       string // 软删除时间
	PgNodeId        string // 应用独立 Schema 所在的 PG 数据节点 ID（0 表示沿用主库或环境变量池）
	RedisNodeId     string // 应用 KV 缓存所在的 Redis 数据节点 ID（0 表示沿用默认或系统 Redis）
	RoutingStrategy string // 应用多实例路由策略：least_conn（最少连接）/ round_robin（轮询）/ consistent_hash（粘性一致性哈希）
	StickyKey       string // 粘性路由键提取规则（如 query:room_id、header:X-Room-ID、client_ip）
}

// appsColumns holds the columns for the table apps.
var appsColumns = AppsColumns{
	Id:              "id",
	WorkspaceId:     "workspace_id",
	PoolId:          "pool_id",
	AssignedNodeId:  "assigned_node_id",
	Slug:            "slug",
	Mode:            "mode",
	Runtime:         "runtime",
	ActiveReleaseId: "active_release_id",
	AuthMode:        "auth_mode",
	AccessTokenHash: "access_token_hash",
	DataTokenHash:   "data_token_hash",
	EnablePostgres:  "enable_postgres",
	PgSchemaName:    "pg_schema_name",
	PgDsnCipher:     "pg_dsn_cipher",
	ScaleConfigJson: "scale_config_json",
	RateLimitQps:    "rate_limit_qps",
	Status:          "status",
	CreatedAt:       "created_at",
	UpdatedAt:       "updated_at",
	DeletedAt:       "deleted_at",
	PgNodeId:        "pg_node_id",
	RedisNodeId:     "redis_node_id",
	RoutingStrategy: "routing_strategy",
	StickyKey:       "sticky_key",
}

// NewAppsDao creates and returns a new DAO object for table data access.
func NewAppsDao(handlers ...gdb.ModelHandler) *AppsDao {
	return &AppsDao{
		group:    "default",
		table:    "apps",
		columns:  appsColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *AppsDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *AppsDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *AppsDao) Columns() AppsColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *AppsDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *AppsDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *AppsDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
