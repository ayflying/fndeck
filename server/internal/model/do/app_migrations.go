// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// AppMigrations is the golang structure of table app_migrations for DAO operations like Where/Data.
type AppMigrations struct {
	g.Meta                `orm:"table:app_migrations, do:true"`
	Id                    any         // 迁移任务主键 ID
	AppId                 any         // 待迁移应用 ID
	WorkspaceId           any         // 所属工作空间 ID
	OperatorUserId        any         // 发起迁移的操作用户 ID
	SourcePoolId          any         // 源计算节点池 ID
	TargetPoolId          any         // 目标计算节点池 ID
	SourcePoolSlug        any         // 源计算节点池标识
	TargetPoolSlug        any         // 目标计算节点池标识
	SourceNodeId          any         // 源执行节点 ID
	TargetNodeId          any         // 目标执行节点 ID
	SourcePgNodeId        any         // 源 PG 数据节点 ID（0 表示平台主库或未开通）
	TargetPgNodeId        any         // 目标 PG 数据节点 ID（0 表示平台主库或未开通）
	SourceRedisNodeId     any         // 源 Redis 数据节点 ID（0 表示默认/系统 Redis）
	TargetRedisNodeId     any         // 目标 Redis 数据节点 ID（0 表示默认/系统 Redis）
	SourceStatus          any         // 迁移前应用运行状态快照（用于失败回退恢复）
	SourceScaleConfigJson any         // 迁移前扩缩容配置快照 JSON（用于失败回退恢复）
	MigratePg             any         // 是否需要跨 PG 实例搬迁独立 Schema 数据
	MigrateRedis          any         // 是否需要跨 Redis 实例搬迁 KV 数据
	DataFrozen            any         // 当前是否处于数据写入冻结窗口（纯算力迁移为 false 实现零停机）
	Status                any         // 迁移总状态：running / succeeded / rolled_back / failed
	Stage                 any         // 当前执行阶段：preflight / migrate_pg / migrate_redis / deploy_target / cutover / cleanup / rolling_back / done
	Progress              any         // 迁移进度百分比（0-100）
	RetryCount            any         // 本次迁移累计自动重试次数
	MaxRetries            any         // 单阶段最大自动重试次数
	ErrorMessage          any         // 失败或触发自动回退的错误原因
	LogsText              any         // 迁移阶段时间线与重试/回退日志文本
	StartedAt             *gtime.Time // 迁移任务开始时间
	FinishedAt            *gtime.Time // 迁移任务结束时间
	CreatedAt             *gtime.Time // 记录创建时间
	UpdatedAt             *gtime.Time // 记录最后更新时间
}
