// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// Apps is the golang structure for table apps.
type Apps struct {
	Id              int64       `json:"id"              orm:"id"                ` // 应用主键 ID
	WorkspaceId     int64       `json:"workspaceId"     orm:"workspace_id"      ` // 所属工作空间 ID
	PoolId          int64       `json:"poolId"          orm:"pool_id"           ` // 目标调度节点池 ID
	AssignedNodeId  int64       `json:"assignedNodeId"  orm:"assigned_node_id"  ` // 当前绑定执行节点 ID
	Slug            string      `json:"slug"            orm:"slug"              ` // 应用短名（空间内唯一，构成泛域名第一段）
	Mode            string      `json:"mode"            orm:"mode"              ` // 运行轨道：code（代码热加载）/ image（自定义镜像）
	Runtime         string      `json:"runtime"         orm:"runtime"           ` // 代码运行时：node / python（mode=code 时有效）
	ActiveReleaseId int64       `json:"activeReleaseId" orm:"active_release_id" ` // 当前生效的发布版本 ID
	AuthMode        string      `json:"authMode"        orm:"auth_mode"         ` // 公网访问控制：public / token
	AccessTokenHash string      `json:"accessTokenHash" orm:"access_token_hash" ` // 应用访问令牌 SHA-256 哈希（auth_mode=token 时有效）
	DataTokenHash   string      `json:"dataTokenHash"   orm:"data_token_hash"   ` // 应用内置数据 API 专属令牌 SHA-256 哈希
	EnablePostgres  bool        `json:"enablePostgres"  orm:"enable_postgres"   ` // 是否开启独立 PostgreSQL Schema
	PgSchemaName    string      `json:"pgSchemaName"    orm:"pg_schema_name"    ` // 自动分配的独立 PostgreSQL Schema 名称
	PgDsnCipher     string      `json:"pgDsnCipher"     orm:"pg_dsn_cipher"     ` // 加密存储的独立 PostgreSQL 连接串（AES-256-GCM）
	ScaleConfigJson string      `json:"scaleConfigJson" orm:"scale_config_json" ` // 扩缩容与资源上限配置（JSONB）
	RateLimitQps    int         `json:"rateLimitQps"    orm:"rate_limit_qps"    ` // 网关入口默认 QPS 限流阈值
	Status          string      `json:"status"          orm:"status"            ` // 应用当前状态：created / deploying / sleeping / running / error
	CreatedAt       *gtime.Time `json:"createdAt"       orm:"created_at"        ` // 创建时间
	UpdatedAt       *gtime.Time `json:"updatedAt"       orm:"updated_at"        ` // 更新时间
	DeletedAt       *gtime.Time `json:"deletedAt"       orm:"deleted_at"        ` // 软删除时间
}
