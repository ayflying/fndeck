// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// AppMigrations is the golang structure for table app_migrations.
type AppMigrations struct {
	Id                    int64       `json:"id"                       orm:"id"                       description:"迁移任务主键 ID"`                                                                                               // 迁移任务主键 ID
	AppId                 int64       `json:"app_id"                   orm:"app_id"                   description:"待迁移应用 ID"`                                                                                                // 待迁移应用 ID
	WorkspaceId           int64       `json:"workspace_id"             orm:"workspace_id"             description:"所属工作空间 ID"`                                                                                               // 所属工作空间 ID
	OperatorUserId        int64       `json:"operator_user_id"         orm:"operator_user_id"         description:"发起迁移的操作用户 ID"`                                                                                            // 发起迁移的操作用户 ID
	SourcePoolId          int64       `json:"source_pool_id"           orm:"source_pool_id"           description:"源计算节点池 ID"`                                                                                               // 源计算节点池 ID
	TargetPoolId          int64       `json:"target_pool_id"           orm:"target_pool_id"           description:"目标计算节点池 ID"`                                                                                              // 目标计算节点池 ID
	SourcePoolSlug        string      `json:"source_pool_slug"         orm:"source_pool_slug"         description:"源计算节点池标识"`                                                                                                // 源计算节点池标识
	TargetPoolSlug        string      `json:"target_pool_slug"         orm:"target_pool_slug"         description:"目标计算节点池标识"`                                                                                               // 目标计算节点池标识
	SourceNodeId          int64       `json:"source_node_id"           orm:"source_node_id"           description:"源执行节点 ID"`                                                                                                // 源执行节点 ID
	TargetNodeId          int64       `json:"target_node_id"           orm:"target_node_id"           description:"目标执行节点 ID"`                                                                                               // 目标执行节点 ID
	SourcePgNodeId        int64       `json:"source_pg_node_id"        orm:"source_pg_node_id"        description:"源 PG 数据节点 ID（0 表示平台主库或未开通）"`                                                                              // 源 PG 数据节点 ID（0 表示平台主库或未开通）
	TargetPgNodeId        int64       `json:"target_pg_node_id"        orm:"target_pg_node_id"        description:"目标 PG 数据节点 ID（0 表示平台主库或未开通）"`                                                                             // 目标 PG 数据节点 ID（0 表示平台主库或未开通）
	SourceRedisNodeId     int64       `json:"source_redis_node_id"     orm:"source_redis_node_id"     description:"源 Redis 数据节点 ID（0 表示默认/系统 Redis）"`                                                                        // 源 Redis 数据节点 ID（0 表示默认/系统 Redis）
	TargetRedisNodeId     int64       `json:"target_redis_node_id"     orm:"target_redis_node_id"     description:"目标 Redis 数据节点 ID（0 表示默认/系统 Redis）"`                                                                       // 目标 Redis 数据节点 ID（0 表示默认/系统 Redis）
	SourceStatus          string      `json:"source_status"            orm:"source_status"            description:"迁移前应用运行状态快照（用于失败回退恢复）"`                                                                                   // 迁移前应用运行状态快照（用于失败回退恢复）
	SourceScaleConfigJson string      `json:"source_scale_config_json" orm:"source_scale_config_json" description:"迁移前扩缩容配置快照 JSON（用于失败回退恢复）"`                                                                               // 迁移前扩缩容配置快照 JSON（用于失败回退恢复）
	MigratePg             bool        `json:"migrate_pg"               orm:"migrate_pg"               description:"是否需要跨 PG 实例搬迁独立 Schema 数据"`                                                                               // 是否需要跨 PG 实例搬迁独立 Schema 数据
	MigrateRedis          bool        `json:"migrate_redis"            orm:"migrate_redis"            description:"是否需要跨 Redis 实例搬迁 KV 数据"`                                                                                  // 是否需要跨 Redis 实例搬迁 KV 数据
	DataFrozen            bool        `json:"data_frozen"              orm:"data_frozen"              description:"当前是否处于数据写入冻结窗口（纯算力迁移为 false 实现零停机）"`                                                                      // 当前是否处于数据写入冻结窗口（纯算力迁移为 false 实现零停机）
	Status                string      `json:"status"                   orm:"status"                   description:"迁移总状态：running / succeeded / rolled_back / failed"`                                                        // 迁移总状态：running / succeeded / rolled_back / failed
	Stage                 string      `json:"stage"                    orm:"stage"                    description:"当前执行阶段：preflight / migrate_pg / migrate_redis / deploy_target / cutover / cleanup / rolling_back / done"` // 当前执行阶段：preflight / migrate_pg / migrate_redis / deploy_target / cutover / cleanup / rolling_back / done
	Progress              int         `json:"progress"                 orm:"progress"                 description:"迁移进度百分比（0-100）"`                                                                                          // 迁移进度百分比（0-100）
	RetryCount            int         `json:"retry_count"              orm:"retry_count"              description:"本次迁移累计自动重试次数"`                                                                                            // 本次迁移累计自动重试次数
	MaxRetries            int         `json:"max_retries"              orm:"max_retries"              description:"单阶段最大自动重试次数"`                                                                                             // 单阶段最大自动重试次数
	ErrorMessage          string      `json:"error_message"            orm:"error_message"            description:"失败或触发自动回退的错误原因"`                                                                                          // 失败或触发自动回退的错误原因
	LogsText              string      `json:"logs_text"                orm:"logs_text"                description:"迁移阶段时间线与重试/回退日志文本"`                                                                                       // 迁移阶段时间线与重试/回退日志文本
	StartedAt             *gtime.Time `json:"started_at"               orm:"started_at"               description:"迁移任务开始时间"`                                                                                                // 迁移任务开始时间
	FinishedAt            *gtime.Time `json:"finished_at"              orm:"finished_at"              description:"迁移任务结束时间"`                                                                                                // 迁移任务结束时间
	CreatedAt             *gtime.Time `json:"created_at"               orm:"created_at"               description:"记录创建时间"`                                                                                                  // 记录创建时间
	UpdatedAt             *gtime.Time `json:"updated_at"               orm:"updated_at"               description:"记录最后更新时间"`                                                                                                // 记录最后更新时间
}
