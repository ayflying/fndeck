// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// Apps is the golang structure for table apps.
type Apps struct {
	Id              int64       `json:"id"                orm:"id"                description:"应用主键 ID"`                                                               // 应用主键 ID
	WorkspaceId     int64       `json:"workspace_id"      orm:"workspace_id"      description:"所属工作空间 ID"`                                                             // 所属工作空间 ID
	PoolId          int64       `json:"pool_id"           orm:"pool_id"           description:"目标调度节点池 ID"`                                                            // 目标调度节点池 ID
	AssignedNodeId  int64       `json:"assigned_node_id"  orm:"assigned_node_id"  description:"当前绑定执行节点 ID"`                                                           // 当前绑定执行节点 ID
	Slug            string      `json:"slug"              orm:"slug"              description:"应用短名（空间内唯一，构成泛域名第一段）"`                                                  // 应用短名（空间内唯一，构成泛域名第一段）
	Mode            string      `json:"mode"              orm:"mode"              description:"运行轨道：code（代码热加载）/ image（自定义镜像）"`                                        // 运行轨道：code（代码热加载）/ image（自定义镜像）
	Runtime         string      `json:"runtime"           orm:"runtime"           description:"代码运行时：node / python（mode=code 时有效）"`                                    // 代码运行时：node / python（mode=code 时有效）
	ActiveReleaseId int64       `json:"active_release_id" orm:"active_release_id" description:"当前生效的发布版本 ID"`                                                          // 当前生效的发布版本 ID
	AuthMode        string      `json:"auth_mode"         orm:"auth_mode"         description:"公网访问控制：public / token"`                                                 // 公网访问控制：public / token
	AccessTokenHash string      `json:"access_token_hash" orm:"access_token_hash" description:"应用访问令牌 SHA-256 哈希（auth_mode=token 时有效）"`                                // 应用访问令牌 SHA-256 哈希（auth_mode=token 时有效）
	DataTokenHash   string      `json:"data_token_hash"   orm:"data_token_hash"   description:"应用内置数据 API 专属令牌 SHA-256 哈希"`                                            // 应用内置数据 API 专属令牌 SHA-256 哈希
	EnablePostgres  bool        `json:"enable_postgres"   orm:"enable_postgres"   description:"是否开启独立 PostgreSQL Schema"`                                              // 是否开启独立 PostgreSQL Schema
	PgSchemaName    string      `json:"pg_schema_name"    orm:"pg_schema_name"    description:"自动分配的独立 PostgreSQL Schema 名称"`                                          // 自动分配的独立 PostgreSQL Schema 名称
	PgDsnCipher     string      `json:"pg_dsn_cipher"     orm:"pg_dsn_cipher"     description:"加密存储的独立 PostgreSQL 连接串（AES-256-GCM）"`                                   // 加密存储的独立 PostgreSQL 连接串（AES-256-GCM）
	ScaleConfigJson string      `json:"scale_config_json" orm:"scale_config_json" description:"扩缩容与资源上限配置（JSONB）"`                                                     // 扩缩容与资源上限配置（JSONB）
	RateLimitQps    int         `json:"rate_limit_qps"    orm:"rate_limit_qps"    description:"网关入口默认 QPS 限流阈值"`                                                       // 网关入口默认 QPS 限流阈值
	Status          string      `json:"status"            orm:"status"            description:"应用当前状态：created / deploying / sleeping / running / error"`               // 应用当前状态：created / deploying / sleeping / running / error
	CreatedAt       *gtime.Time `json:"created_at"        orm:"created_at"        description:"创建时间"`                                                                  // 创建时间
	UpdatedAt       *gtime.Time `json:"updated_at"        orm:"updated_at"        description:"更新时间"`                                                                  // 更新时间
	DeletedAt       *gtime.Time `json:"deleted_at"        orm:"deleted_at"        description:"软删除时间"`                                                                 // 软删除时间
	PgNodeId        int64       `json:"pg_node_id"        orm:"pg_node_id"        description:"应用独立 Schema 所在的 PG 数据节点 ID（0 表示沿用主库或环境变量池）"`                            // 应用独立 Schema 所在的 PG 数据节点 ID（0 表示沿用主库或环境变量池）
	RedisNodeId     int64       `json:"redis_node_id"     orm:"redis_node_id"     description:"应用 KV 缓存所在的 Redis 数据节点 ID（0 表示沿用默认或系统 Redis）"`                          // 应用 KV 缓存所在的 Redis 数据节点 ID（0 表示沿用默认或系统 Redis）
	RoutingStrategy string      `json:"routing_strategy"  orm:"routing_strategy"  description:"应用多实例路由策略：least_conn（最少连接）/ round_robin（轮询）/ consistent_hash（粘性一致性哈希）"` // 应用多实例路由策略：least_conn（最少连接）/ round_robin（轮询）/ consistent_hash（粘性一致性哈希）
	StickyKey       string      `json:"sticky_key"        orm:"sticky_key"        description:"粘性路由键提取规则（如 query:room_id、header:X-Room-ID、client_ip）"`                 // 粘性路由键提取规则（如 query:room_id、header:X-Room-ID、client_ip）
}
