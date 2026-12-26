// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// Apps is the golang structure of table apps for DAO operations like Where/Data.
type Apps struct {
	g.Meta          `orm:"table:apps, do:true"`
	Id              any         // 应用主键 ID
	WorkspaceId     any         // 所属工作空间 ID
	PoolId          any         // 目标调度节点池 ID
	AssignedNodeId  any         // 当前绑定执行节点 ID
	Slug            any         // 应用短名（空间内唯一，构成泛域名第一段）
	Mode            any         // 运行轨道：code（代码热加载）/ image（自定义镜像）
	Runtime         any         // 代码运行时：node / python（mode=code 时有效）
	ActiveReleaseId any         // 当前生效的发布版本 ID
	AuthMode        any         // 公网访问控制：public / token
	AccessTokenHash any         // 应用访问令牌 SHA-256 哈希（auth_mode=token 时有效）
	DataTokenHash   any         // 应用内置数据 API 专属令牌 SHA-256 哈希
	EnablePostgres  any         // 是否开启独立 PostgreSQL Schema
	PgSchemaName    any         // 自动分配的独立 PostgreSQL Schema 名称
	PgDsnCipher     any         // 加密存储的独立 PostgreSQL 连接串（AES-256-GCM）
	ScaleConfigJson any         // 扩缩容与资源上限配置（JSONB）
	RateLimitQps    any         // 网关入口默认 QPS 限流阈值
	Status          any         // 应用当前状态：created / deploying / sleeping / running / error
	CreatedAt       *gtime.Time // 创建时间
	UpdatedAt       *gtime.Time // 更新时间
	DeletedAt       *gtime.Time // 软删除时间
	PgNodeId        any         // 应用独立 Schema 所在的 PG 数据节点 ID（0 表示沿用主库或环境变量池）
	RedisNodeId     any         // 应用 KV 缓存所在的 Redis 数据节点 ID（0 表示沿用默认或系统 Redis）
	RoutingStrategy any         // 应用多实例路由策略：least_conn（最少连接）/ round_robin（轮询）/ consistent_hash（粘性一致性哈希）
	StickyKey       any         // 粘性路由键提取规则（如 query:room_id、header:X-Room-ID、client_ip）
}
