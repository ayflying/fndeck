package v1

import (
	"encoding/json"

	"github.com/gogf/gf/v2/frame/g"

	datav1 "github.com/ayflying/fndeck/server/api/data/v1"
)

// ScaleConfig 应用扩缩容与资源硬上限配置。
type ScaleConfig struct {
	MinScale    int     `json:"min_scale"    dc:"最小实例数（0 表示缩容到零）"`
	MaxScale    int     `json:"max_scale"    dc:"最大实例数（Docker 驱动固定上限为 1）"`
	Concurrency int     `json:"concurrency"  dc:"单实例并发请求阈值"`
	IdleTimeout int     `json:"idle_timeout" dc:"空闲自动休眠秒数"`
	CPUCores    float64 `json:"cpu_cores"    dc:"单实例 CPU 核数上限"`
	MemoryMB    int     `json:"memory_mb"    dc:"单实例内存上限（MB）"`
	TimeoutSec  int     `json:"timeout_sec"  dc:"单请求最大超时秒数"`
}

// AppItem 应用摘要信息。
type AppItem struct {
	Id              int64       `json:"id"                dc:"应用主键 ID"`
	WorkspaceSlug   string      `json:"workspace_slug"    dc:"所属工作空间标识"`
	PoolSlug        string      `json:"pool_slug"         dc:"所属节点池标识"`
	DriverType      string      `json:"driver_type"       dc:"底层驱动类型"`
	Slug            string      `json:"slug"              dc:"应用短名"`
	Url             string      `json:"url"               dc:"公网泛域名访问地址"`
	Mode            string      `json:"mode"              dc:"运行轨道（code / image）"`
	Runtime         string      `json:"runtime"           dc:"代码运行时（node / python）"`
	AuthMode        string      `json:"auth_mode"         dc:"访问模式（public / token）"`
	EnablePostgres  bool        `json:"enable_postgres"   dc:"是否开启独立 PG Schema"`
	PgSchemaName    string      `json:"pg_schema_name"    dc:"独立 PG Schema 名称"`
	ActiveReleaseId int64       `json:"active_release_id" dc:"当前生效发布版本 ID"`
	Status          string      `json:"status"            dc:"运行状态"`
	Replicas        int         `json:"replicas"          dc:"当前活跃副本数"`
	RateLimitQps    int         `json:"rate_limit_qps"    dc:"网关 QPS 限流阈值"`
	ScaleConfig     ScaleConfig `json:"scale_config"      dc:"扩缩容与资源上限配置"`
	CreatedAt       string      `json:"created_at"        dc:"创建时间"`
}

// ReleaseItem 发布版本摘要。
type ReleaseItem struct {
	Id            int64  `json:"id"             dc:"发布版本主键 ID"`
	VersionNo     int    `json:"version_no"     dc:"递增版本号"`
	Mode          string `json:"mode"           dc:"发布轨道"`
	ArtifactSha   string `json:"artifact_sha"   dc:"代码包 SHA-256"`
	DepsHash      string `json:"deps_hash"      dc:"依赖哈希"`
	EntryPoint    string `json:"entry_point"    dc:"代码入口文件"`
	ImageRef      string `json:"image_ref"      dc:"自定义镜像地址"`
	ContainerPort int    `json:"container_port" dc:"容器端口"`
	Status        string `json:"status"         dc:"发布状态"`
	Note          string `json:"note"           dc:"发布说明"`
	CreatedAt     string `json:"created_at"     dc:"创建时间"`
}

// CreateReq 创建迷你应用请求。
type CreateReq struct {
	g.Meta         `path:"/workspaces/{ws}/apps" method:"post" tags:"应用管理" summary:"创建迷你应用"`
	Ws             string       `in:"path" v:"required"                                                       dc:"工作空间 slug"`
	Slug           string       `json:"slug"            v:"required|length:2,32|regex:^[a-z0-9][a-z0-9-]*[a-z0-9]$" dc:"应用短名"`
	PoolSlug       string       `json:"pool_slug"       v:"required|max-length:64"                            dc:"目标节点池 slug"`
	Mode           string       `json:"mode"            v:"required|in:code,image"                            dc:"运行轨道"`
	Runtime        string       `json:"runtime"         v:"in:node,python,"                                   dc:"代码运行时（mode=code 必填）"`
	AuthMode       string       `json:"auth_mode"       v:"in:public,token,"                                  dc:"公网访问控制"`
	EnablePostgres bool         `json:"enable_postgres"                                                       dc:"是否分配独立 PostgreSQL Schema"`
	ScaleConfig    *ScaleConfig `json:"scale_config"                                                          dc:"可选扩缩容与资源配置"`
}

// CreateRes 创建迷你应用响应。
type CreateRes struct {
	App         AppItem `json:"app"          dc:"新建的应用信息"`
	AccessToken string  `json:"access_token" dc:"当 auth_mode=token 时一次性返回的访问令牌"`
}

// ListReq 列出工作空间内的全部应用。
type ListReq struct {
	g.Meta `path:"/workspaces/{ws}/apps" method:"get" tags:"应用管理" summary:"获取应用列表"`
	Ws     string `in:"path" v:"required" dc:"工作空间 slug"`
}

// ListRes 应用列表响应。
type ListRes struct {
	Items []AppItem `json:"items" dc:"应用列表"`
}

// DetailReq 查看单个应用详情与版本历史。
type DetailReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}" method:"get" tags:"应用管理" summary:"获取应用详情"`
	Ws     string `in:"path" v:"required" dc:"工作空间 slug"`
	App    string `in:"path" v:"required" dc:"应用 slug"`
}

// DetailRes 应用详情响应（环境变量仅返回键名，不回显密文）。
type DetailRes struct {
	App      AppItem       `json:"app"      dc:"应用基础信息"`
	Releases []ReleaseItem `json:"releases" dc:"最近发布版本历史"`
	EnvKeys  []string      `json:"env_keys" dc:"已配置的环境变量键名列表"`
}

// UpdateReq 更新应用扩缩容、访问模式、补开独立 PG Schema 或一键迁移至新节点池。
type UpdateReq struct {
	g.Meta         `path:"/workspaces/{ws}/apps/{app}" method:"patch" tags:"应用管理" summary:"更新应用配置或迁移节点池"`
	Ws             string       `in:"path" v:"required"               dc:"工作空间 slug"`
	App            string       `in:"path" v:"required"               dc:"应用 slug"`
	PoolSlug       string       `json:"pool_slug" v:"max-length:64"   dc:"可选：切换目标节点池实现一键迁移"`
	AuthMode       string       `json:"auth_mode" v:"in:public,token," dc:"可选：切换访问控制模式"`
	EnablePostgres *bool        `json:"enable_postgres"               dc:"可选：设为 true 对已有应用补开独立 PostgreSQL Schema"`
	RateLimitQps   *int         `json:"rate_limit_qps"                dc:"可选：更新网关 QPS 限流阈值"`
	ScaleConfig    *ScaleConfig `json:"scale_config"                  dc:"可选：更新扩缩容与资源上限"`
}

// UpdateRes 更新应用响应。
type UpdateRes struct {
	App         AppItem `json:"app"          dc:"更新后的应用信息"`
	AccessToken string  `json:"access_token" dc:"切换为 token 模式时一次性生成的新访问令牌"`
}

// DeleteReq 删除应用请求。
type DeleteReq struct {
	g.Meta   `path:"/workspaces/{ws}/apps/{app}" method:"delete" tags:"应用管理" summary:"删除应用"`
	Ws       string `in:"path"  v:"required" dc:"工作空间 slug"`
	App      string `in:"path"  v:"required" dc:"应用 slug"`
	KeepData bool   `in:"query" json:"keep_data" dc:"是否保留内置 KV 与 PG Schema 数据"`
}

// DeleteRes 删除应用响应。
type DeleteRes struct {
	Deleted bool `json:"deleted" dc:"是否删除成功"`
}

// DeployCodeReq 热加载代码轨道发布请求。
type DeployCodeReq struct {
	g.Meta       `path:"/workspaces/{ws}/apps/{app}/releases/code" method:"post" tags:"应用发版" summary:"上传代码包并热加载发布"`
	Ws           string            `in:"path" v:"required" dc:"工作空间 slug"`
	App          string            `in:"path" v:"required" dc:"应用 slug"`
	Files        map[string]string `json:"files"        v:"required" dc:"相对文件路径到文本源码内容的映射"`
	Dependencies string            `json:"dependencies"              dc:"可选：package.json 或 requirements.txt 原文"`
	Entry        string            `json:"entry"                     dc:"可选：入口文件路径（默认 index.js 或 main.py）"`
	Note         string            `json:"note"         v:"max-length:255" dc:"发布备注"`
}

// DeployRes 发版响应（代码轨道与镜像轨道共用结构）。
type DeployRes struct {
	Release      ReleaseItem `json:"release"        dc:"新建的发布版本"`
	Url          string      `json:"url"            dc:"应用公网访问地址"`
	DepsCacheHit bool        `json:"deps_cache_hit" dc:"是否命中依赖哈希缓存"`
	BuildLogs    string      `json:"build_logs"     dc:"发版或装包阶段日志"`
}

// DeployCodeRes 代码热加载轨道发版响应（满足 gf gen ctrl 的 Req/Res 成对命名约定）。
type DeployCodeRes = DeployRes

// DeployImageRes 自定义镜像轨道发版响应（满足 gf gen ctrl 的 Req/Res 成对命名约定）。
type DeployImageRes = DeployRes

// DeployImageReq 自定义容器镜像轨道发布请求。
type DeployImageReq struct {
	g.Meta  `path:"/workspaces/{ws}/apps/{app}/releases/image" method:"post" tags:"应用发版" summary:"提交自定义容器镜像发布"`
	Ws      string   `in:"path" v:"required"                  dc:"工作空间 slug"`
	App     string   `in:"path" v:"required"                  dc:"应用 slug"`
	Image   string   `json:"image"   v:"required|max-length:255" dc:"OCI 容器镜像地址"`
	Port    int      `json:"port"    v:"min:1|max:65535"         dc:"容器监听端口（默认 8080）"`
	Command []string `json:"command"                             dc:"可选启动命令覆盖"`
	Note    string   `json:"note"    v:"max-length:255"          dc:"发布备注"`
}

// RollbackReq 一键回滚到指定版本或上一个稳定版本。
type RollbackReq struct {
	g.Meta    `path:"/workspaces/{ws}/apps/{app}/rollback" method:"post" tags:"应用发版" summary:"回滚应用版本"`
	Ws        string `in:"path" v:"required" dc:"工作空间 slug"`
	App       string `in:"path" v:"required" dc:"应用 slug"`
	ReleaseId int64  `json:"release_id"      dc:"可选目标版本 ID（为 0 则回滚到上一个活跃版本）"`
}

// RollbackRes 回滚响应。
type RollbackRes struct {
	ActiveReleaseId int64  `json:"active_release_id" dc:"回滚后当前生效的版本 ID"`
	Status          string `json:"status"            dc:"当前应用状态"`
}

// SetEnvReq 批量设置或删除加密环境变量（值为 nil 表示删除该键）。
type SetEnvReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/env" method:"put" tags:"应用配置" summary:"设置加密环境变量"`
	Ws     string             `in:"path" v:"required" dc:"工作空间 slug"`
	App    string             `in:"path" v:"required" dc:"应用 slug"`
	Vars   map[string]*string `json:"vars" v:"required" dc:"环境变量键值映射（值为 null 表示删除）"`
}

// SetEnvRes 设置环境变量响应（仅返回生效的键名列表，永不回显密文）。
type SetEnvRes struct {
	EnvKeys []string `json:"env_keys" dc:"当前生效的环境变量键名列表"`
}

// LogsReq 查询应用运行日志或构建装包日志。
type LogsReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/logs" method:"get" tags:"应用观测" summary:"查看应用日志"`
	Ws     string `in:"path"  v:"required"            dc:"工作空间 slug"`
	App    string `in:"path"  v:"required"            dc:"应用 slug"`
	Lines  int    `in:"query" v:"min:1|max:2000"      dc:"返回最近行数（默认 100）"`
	Type   string `in:"query" v:"in:runtime,build,"   dc:"日志类型：runtime 或 build"`
}

// LogsRes 应用日志响应（已做环境变量密钥脱敏）。
type LogsRes struct {
	Type  string   `json:"type"  dc:"日志类型"`
	Lines []string `json:"lines" dc:"按时间排序的脱敏日志行"`
}

// AppKVListReq 管理台按前缀查看应用内置 KV 列表。
type AppKVListReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/kv" method:"get" tags:"应用数据调试" summary:"管理台查询应用 KV 列表"`
	Ws     string `in:"path"  v:"required" dc:"工作空间 slug"`
	App    string `in:"path"  v:"required" dc:"应用 slug"`
	Prefix string `in:"query" json:"prefix" dc:"可选键名前缀"`
	Limit  int    `in:"query" json:"limit"  v:"min:0|max:500" dc:"返回上限"`
}

// AppKVListRes 管理台应用 KV 列表响应。
type AppKVListRes struct {
	Backend string          `json:"backend" dc:"当前 KV 存储后端（redis 或 postgres）"`
	Items   []datav1.KVItem `json:"items"   dc:"KV 列表"`
}

// AppKVPutReq 管理台写入或覆盖应用内置 KV 键。
type AppKVPutReq struct {
	g.Meta     `path:"/workspaces/{ws}/apps/{app}/kv/{key}" method:"put" tags:"应用数据调试" summary:"管理台写入应用 KV"`
	Ws         string          `in:"path" v:"required" dc:"工作空间 slug"`
	App        string          `in:"path" v:"required" dc:"应用 slug"`
	Key        string          `in:"path" v:"required|max-length:255" dc:"键名"`
	Value      json.RawMessage `json:"value" v:"required" dc:"JSON 值"`
	TTLSeconds int             `json:"ttl_seconds" v:"min:0" dc:"可选过期秒数"`
}

// AppKVPutRes 管理台写入应用 KV 响应。
type AppKVPutRes struct {
	Item datav1.KVItem `json:"item" dc:"写入后的 KV 记录"`
}

// AppKVDeleteReq 管理台删除应用内置 KV 键。
type AppKVDeleteReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/kv/{key}" method:"delete" tags:"应用数据调试" summary:"管理台删除应用 KV"`
	Ws     string `in:"path" v:"required" dc:"工作空间 slug"`
	App    string `in:"path" v:"required" dc:"应用 slug"`
	Key    string `in:"path" v:"required|max-length:255" dc:"键名"`
}

// AppKVDeleteRes 管理台删除应用 KV 响应。
type AppKVDeleteRes struct {
	Deleted bool `json:"deleted" dc:"是否删除成功"`
}

// AppSQLQueryReq 管理台在应用独立 PG Schema 中执行参数化 SQL。
type AppSQLQueryReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/sql" method:"post" tags:"应用数据调试" summary:"管理台执行应用独立 PG SQL"`
	Ws     string `in:"path" v:"required" dc:"工作空间 slug"`
	App    string `in:"path" v:"required" dc:"应用 slug"`
	Sql    string `json:"sql"    v:"required|max-length:32768" dc:"单条参数化 PostgreSQL SQL"`
	Params []any  `json:"params"                               dc:"可选位置参数数组"`
}

// AppSQLQueryRes 管理台 SQL 查询响应。
type AppSQLQueryRes = datav1.SQLQueryRes
