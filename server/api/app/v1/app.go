package v1

import (
	"encoding/json"

	"github.com/gogf/gf/v2/frame/g"

	datav1 "github.com/ayflying/fndeck/server/api/data/v1"
	"github.com/ayflying/fndeck/server/internal/service/billing"
)

// ScaleConfig 应用扩缩容与资源硬上限配置。
type ScaleConfig struct {
	MinScale      int     `json:"min_scale"                 dc:"最小实例数（0 表示缩容到零；与最大实例数相等时锁定固定副本防脑裂）"`
	MaxScale      int     `json:"max_scale"                 dc:"最大实例数（支持纯 Docker 与 K3s 自动多实例，上限 20）"`
	Concurrency   int     `json:"concurrency"               dc:"单实例并发请求/长连接阈值（1~50000）"`
	IdleTimeout   int     `json:"idle_timeout"              dc:"空闲自动休眠秒数"`
	DrainGraceSec int     `json:"drain_grace_sec,omitempty" dc:"缩容/发版优雅排空宽限秒数（默认 30，范围 5~300）"`
	CPUCores      float64 `json:"cpu_cores"                 dc:"单实例 CPU 核数上限"`
	MemoryMB      int     `json:"memory_mb"                 dc:"单实例内存上限（MB）"`
	TimeoutSec    int     `json:"timeout_sec"               dc:"单请求最大超时秒数"`
}

// AppReplicaEndpoint 描述单个运行容器实例的实时状态与本地端口摘要。
type AppReplicaEndpoint struct {
	InstanceId  string         `json:"instance_id"            dc:"实例标识（如 r0 / r1）"`
	Container   string         `json:"container,omitempty"    dc:"容器名称"`
	Running     bool           `json:"running"                dc:"是否处于运行态"`
	Draining    bool           `json:"draining,omitempty"     dc:"是否正在排空等待旧连接退出"`
	ActiveConns int64  `json:"active_conns"           dc:"当前活跃连接数（含长连接）"`
	LocalPort   int    `json:"local_port,omitempty"   dc:"宿主机本地回环端口"`
}

// AppDeploymentItem 描述应用在某台算力节点上的多实例部署与健康概览。
type AppDeploymentItem struct {
	Id              int64                `json:"id"               dc:"部署记录 ID"`
	NodeId          int64                `json:"node_id"          dc:"算力节点 ID"`
	NodeUid         string               `json:"node_uid"         dc:"算力节点唯一标识"`
	NodeName        string               `json:"node_name"        dc:"算力节点名称"`
	DesiredReplicas int                  `json:"desired_replicas" dc:"本节点期望最低副本数"`
	MaxReplicas     int                  `json:"max_replicas"     dc:"本节点最大自动扩容副本数"`
	ReadyReplicas   int                  `json:"ready_replicas"   dc:"本节点当前就绪副本数"`
	ActiveConns     int                  `json:"active_conns"     dc:"本节点当前活跃连接数"`
	Weight          int                  `json:"weight"           dc:"路由权重"`
	Status          string               `json:"status"           dc:"部署状态"`
	Draining        bool                 `json:"draining"         dc:"是否排空中"`
	Instances       []AppReplicaEndpoint `json:"instances,omitempty" dc:"本节点容器实例实时清单"`
}

// AppItem 应用摘要信息。
type AppItem struct {
	Id              int64                    `json:"id"                dc:"应用主键 ID"`
	WorkspaceSlug   string                   `json:"workspace_slug"    dc:"所属工作空间标识"`
	PoolSlug        string                   `json:"pool_slug"         dc:"所属节点池标识"`
	DriverType      string                   `json:"driver_type"       dc:"底层驱动类型"`
	Slug            string                   `json:"slug"              dc:"应用短名"`
	Url             string                   `json:"url"               dc:"公网泛域名访问地址"`
	Mode            string                   `json:"mode"              dc:"运行轨道（code / image）"`
	Runtime         string                   `json:"runtime"           dc:"代码运行时（node / python）"`
	AuthMode        string                   `json:"auth_mode"         dc:"访问模式（public / token）"`
	EnablePostgres  bool                     `json:"enable_postgres"   dc:"是否开启独立 PG Schema"`
	PgSchemaName    string                   `json:"pg_schema_name"    dc:"独立 PG Schema 名称"`
	PgNodeId        int64                    `json:"pg_node_id"        dc:"绑定的 PG 数据节点 ID（0 为平台主库）"`
	RedisNodeId     int64                    `json:"redis_node_id"     dc:"绑定的 Redis 数据节点 ID（0 为平台默认/系统 Redis）"`
	ActiveReleaseId int64                    `json:"active_release_id" dc:"当前生效发布版本 ID"`
	Status          string                   `json:"status"            dc:"运行状态"`
	Replicas        int                      `json:"replicas"          dc:"当前活跃副本数"`
	RateLimitQps    int                      `json:"rate_limit_qps"    dc:"网关 QPS 限流阈值"`
	RoutingStrategy string                   `json:"routing_strategy"  dc:"多实例路由策略（least_conn / round_robin / consistent_hash）"`
	StickyKey       string                   `json:"sticky_key"        dc:"粘性路由提取键（如 query:room_id、header:X-Room-ID、client_ip）"`
	ScaleConfig     ScaleConfig              `json:"scale_config"      dc:"扩缩容与资源上限配置"`
	Deployments     []AppDeploymentItem      `json:"deployments,omitempty" dc:"跨节点多实例部署分布"`
	ActivePlan      *billing.ActivePlanBrief `json:"active_plan,omitempty" dc:"当前生效的应用包月套餐摘要"`
	CreatedAt       string                   `json:"created_at"        dc:"创建时间"`
}

// PortRoute 自定义镜像单容器多端口路径映射规则（仅纯 Docker 节点生效）。
type PortRoute struct {
	Path string `json:"path" v:"required|max-length:256" dc:"路径前缀（必须以 / 开头，如 /api、/ws）"`
	Port int    `json:"port" v:"required|min:1|max:65535" dc:"容器内目标监听端口（1~65535）"`
}

// ReleaseItem 发布版本摘要。
type ReleaseItem struct {
	Id            int64       `json:"id"                    dc:"发布版本主键 ID"`
	VersionNo     int         `json:"version_no"            dc:"递增版本号"`
	Mode          string      `json:"mode"                  dc:"发布轨道"`
	ArtifactSha   string      `json:"artifact_sha"          dc:"代码包 SHA-256"`
	DepsHash      string      `json:"deps_hash"             dc:"依赖哈希"`
	EntryPoint    string      `json:"entry_point"           dc:"代码入口文件"`
	ImageRef      string      `json:"image_ref"             dc:"自定义镜像地址"`
	ContainerPort int         `json:"container_port"        dc:"容器主监听端口"`
	PortRoutes    []PortRoute `json:"port_routes,omitempty" dc:"可选多端口路径映射（仅自定义镜像 + Docker 节点生效）"`
	Status        string      `json:"status"                dc:"发布状态"`
	Note          string      `json:"note"                  dc:"发布说明"`
	CreatedAt     string      `json:"created_at"            dc:"创建时间"`
}

// CreateReq 创建迷你应用请求（必须在网站端先选择应用套餐后提交）。
type CreateReq struct {
	g.Meta         `path:"/workspaces/{ws}/apps" method:"post" tags:"应用管理" summary:"创建迷你应用"`
	Ws             string       `in:"path" v:"required"                                                       dc:"工作空间 slug"`
	Slug           string       `json:"slug"            v:"required|length:2,32|regex:^[a-z0-9][a-z0-9-]*[a-z0-9]$" dc:"应用短名"`
	PoolSlug       string       `json:"pool_slug"       v:"required|max-length:64"                            dc:"目标节点池 slug"`
	PlanId         int64        `json:"plan_id"         v:"required|min:1"                                    dc:"必选：应用包月套餐 ID"`
	OveragePayg    bool         `json:"overage_payg"                                                          dc:"可选：套餐额度用超后是否自动转按量计费（默认关闭）"`
	Mode           string       `json:"mode"            v:"required|in:code,image"                            dc:"运行轨道（code / image）"`
	Runtime        string       `json:"runtime"         v:"in:node,bun,python,"                               dc:"代码运行时（mode=code 必填：node / bun / python）"`
	AuthMode       string       `json:"auth_mode"       v:"in:public,token,"                                  dc:"公网访问控制"`
	EnablePostgres bool         `json:"enable_postgres"                                                       dc:"是否分配独立 PostgreSQL Schema"`
	PgPoolSlug     string       `json:"pg_pool_slug"    v:"max-length:64"                                     dc:"可选：指定 PG 数据池标识（留空跟随计算池默认）"`
	RedisPoolSlug  string       `json:"redis_pool_slug" v:"max-length:64"                                     dc:"可选：指定 Redis 数据池标识（留空跟随计算池默认）"`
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

// EnvVarItem 应用自定义环境变量条目（支持在值中使用 ${VAR} 引用系统自动注入变量或拼接格式）。
type EnvVarItem struct {
	Key   string `json:"key"   dc:"环境变量键名"`
	Value string `json:"value" dc:"环境变量值（支持 ${FNDECK_PG_HOST} 等模板引用）"`
}

// SystemEnvItem 系统自动注入变量实时摘要（单行一项，敏感凭据已脱敏）。
type SystemEnvItem struct {
	Key         string `json:"key"          dc:"系统变量键名"`
	Active      bool   `json:"active"       dc:"当前是否已生效注入"`
	StatusLabel string `json:"status_label" dc:"状态标签"`
	Value       string `json:"value"        dc:"当前生效值预览（令牌/密码已脱敏）"`
	Description string `json:"description"  dc:"作用说明"`
}

// DetailRes 应用详情响应。
type DetailRes struct {
	App        AppItem         `json:"app"                   dc:"应用基础信息"`
	Releases   []ReleaseItem   `json:"releases"              dc:"最近发布版本历史"`
	EnvKeys    []string        `json:"env_keys"              dc:"已配置的环境变量键名列表"`
	EnvVars    []EnvVarItem    `json:"env_vars,omitempty"    dc:"已配置的自定义环境变量键值列表（仅开发者及以上可见）"`
	SystemEnvs []SystemEnvItem `json:"system_envs,omitempty" dc:"平台系统自动注入变量明细（一行一项，凭据已脱敏）"`
}

// DetailByIdReq 按应用唯一 ID 查看单个应用详情与版本历史（供前端 /apps/:id 路由直连与刷新恢复）。
type DetailByIdReq struct {
	g.Meta `path:"/apps/{id}" method:"get" tags:"应用管理" summary:"按应用 ID 获取应用详情"`
	Id     int64 `in:"path" v:"required|min:1" dc:"应用唯一 ID"`
}

// DetailByIdRes 按应用唯一 ID 获取详情响应。
type DetailByIdRes struct {
	App        AppItem         `json:"app"                   dc:"应用基础信息"`
	Releases   []ReleaseItem   `json:"releases"              dc:"最近发布版本历史"`
	EnvKeys    []string        `json:"env_keys"              dc:"已配置的环境变量键名列表"`
	EnvVars    []EnvVarItem    `json:"env_vars,omitempty"    dc:"已配置的自定义环境变量键值列表（仅开发者及以上可见）"`
	SystemEnvs []SystemEnvItem `json:"system_envs,omitempty" dc:"平台系统自动注入变量明细（一行一项，凭据已脱敏）"`
}

// UsageOverviewReq 查询单个应用的资源概况（云函数、云数据库、内置云存储、前端静态托管四栏统计）。
type UsageOverviewReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/usage-overview" method:"get" tags:"应用管理" summary:"获取应用资源概况"`
	Ws     string `in:"path" v:"required" dc:"工作空间 slug"`
	App    string `in:"path" v:"required" dc:"应用 slug"`
}

// UsageOverviewRes 单个应用资源概况响应。
type UsageOverviewRes struct {
	Overview billing.AppUsageOverview `json:"overview" dc:"应用四栏资源用量与生效限额概况"`
}

// UpdateReq 更新应用扩缩容、访问模式、补开独立 PG Schema 或一键迁移至新节点池。
type UpdateReq struct {
	g.Meta         `path:"/workspaces/{ws}/apps/{app}" method:"patch" tags:"应用管理" summary:"更新应用配置或迁移节点池"`
	Ws             string       `in:"path" v:"required"               dc:"工作空间 slug"`
	App            string       `in:"path" v:"required"               dc:"应用 slug"`
	PoolSlug       string       `json:"pool_slug" v:"max-length:64"   dc:"可选：切换目标节点池实现一键迁移"`
	AuthMode       string       `json:"auth_mode" v:"in:public,token," dc:"可选：切换访问控制模式"`
	EnablePostgres *bool        `json:"enable_postgres"               dc:"可选：设为 true 对已有应用补开独立 PostgreSQL Schema"`
	RateLimitQps    *int         `json:"rate_limit_qps"                                                  dc:"可选：更新网关 QPS 限流阈值"`
	RoutingStrategy string       `json:"routing_strategy" v:"in:least_conn,round_robin,consistent_hash," dc:"可选：切换多实例路由策略"`
	StickyKey       *string      `json:"sticky_key"       v:"max-length:128"                             dc:"可选：粘性路由键提取规则（如 query:room_id）"`
	ScaleConfig     *ScaleConfig `json:"scale_config"                                                    dc:"可选：更新扩缩容与资源上限"`
}

// UpdateRes 更新应用响应。
type UpdateRes struct {
	App         AppItem `json:"app"          dc:"更新后的应用信息"`
	AccessToken string  `json:"access_token" dc:"切换为 token 模式时一次性生成的新访问令牌"`
}

// DeleteReq 删除应用请求（默认彻底清理该应用全部关联数据、对象存储、独立 PG 与残留锁/缓存）。
type DeleteReq struct {
	g.Meta   `path:"/workspaces/{ws}/apps/{app}" method:"delete" tags:"应用管理" summary:"销毁应用并彻底清理关联数据"`
	Ws       string `in:"path"  v:"required" dc:"工作空间 slug"`
	App      string `in:"path"  v:"required" dc:"应用 slug"`
	KeepData bool   `in:"query" json:"keep_data" dc:"已废弃（向后兼容保留入参，销毁应用一律彻底清理全部数据）"`
}

// DeleteRes 删除应用响应。
type DeleteRes struct {
	Deleted bool `json:"deleted" dc:"是否删除成功"`
}

// DeployCodeReq 热加载代码轨道发布请求（支持 files 内联映射、file_uploads 单文件分片映射或 upload_id 短效直传压缩包）。
type DeployCodeReq struct {
	g.Meta       `path:"/workspaces/{ws}/apps/{app}/releases/code" method:"post" tags:"应用发版" summary:"上传代码包并热加载发布"`
	Ws           string            `in:"path" v:"required" dc:"工作空间 slug"`
	App          string            `in:"path" v:"required" dc:"应用 slug"`
	Files        map[string]string `json:"files"                     dc:"相对文件路径到文本源码内容的映射（小体量代码直接内联）"`
	FileUploads  map[string]string `json:"file_uploads"              dc:"可选：通过分片上传（target=file）完成的单文件映射（相对路径 -> upload_id），可与 files/upload_id 合并打包"`
	UploadId     string            `json:"upload_id"                 dc:"可选：通过 prepare_deploy_upload(target=code) 上传 .tar.gz/.zip 后获得的短效上传凭证 ID"`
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
	Port       int         `json:"port"        v:"min:1|max:65535" dc:"容器主监听端口（默认 8080，未命中路径规则的流量走主端口）"`
	PortRoutes []PortRoute `json:"port_routes"                     dc:"可选：多端口路径映射列表（仅纯 Docker 节点生效，如 [{\"path\":\"/api\",\"port\":8081}]）"`
	Command    []string    `json:"command"                         dc:"可选启动命令覆盖"`
	Note       string      `json:"note"        v:"max-length:255"  dc:"发布备注"`
}

// ReleaseFilesReq 读取指定发布版本的代码归档。
type ReleaseFilesReq struct {
	g.Meta  `path:"/workspaces/{ws}/apps/{app}/releases/{release}/files" method:"get" tags:"应用发版" summary:"读取历史版本代码文件"`
	Ws      string `in:"path" v:"required" dc:"工作空间 slug"`
	App     string `in:"path" v:"required" dc:"应用 slug"`
	Release int64  `in:"path" v:"required|min:1" dc:"发布版本 ID"`
}

// ReleaseFile 代码归档中的单个文件。
type ReleaseFile struct {
	Path    string `json:"path" dc:"归档相对路径"`
	Content string `json:"content" dc:"UTF-8 文本或二进制文件的 Base64 编码"`
	Binary  bool   `json:"binary" dc:"内容是否为 Base64 编码"`
	Size    int    `json:"size" dc:"原始字节数"`
}

// ReleaseFilesRes 版本摘要与按路径排序的文件列表。
type ReleaseFilesRes struct {
	Release ReleaseItem   `json:"release" dc:"发布版本摘要"`
	Files   []ReleaseFile `json:"files" dc:"代码文件列表"`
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
	Apply  *bool              `json:"apply"             dc:"保存后是否立即对已发布应用触发零停机滚动生效（默认 true；传 false 仅写库暂不重启）"`
}

// SetEnvRes 设置环境变量响应（仅返回生效的键名列表，永不回显密文）。
type SetEnvRes struct {
	EnvKeys      []string `json:"env_keys"      dc:"当前生效的环境变量键名列表"`
	Applied      bool     `json:"applied"       dc:"是否已自动触发运行中容器零停机滚动生效"`
	ApplyMessage string   `json:"apply_message" dc:"生效状态说明"`
}

// LogsReq 查询应用运行日志或构建装包日志。
type LogsReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/logs" method:"get" tags:"应用观测" summary:"查看应用日志"`
	Ws     string `in:"path"  v:"required"            dc:"工作空间 slug"`
	App    string `in:"path"  v:"required"            dc:"应用 slug"`
	Lines    int    `in:"query" v:"min:1|max:2000"      dc:"返回最近行数（默认 100）"`
	Type     string `in:"query" v:"in:runtime,build,"   dc:"日志类型：runtime 或 build"`
	NodeUid  string `in:"query"                         dc:"可选：按指定算力节点 UID 筛选运行日志"`
	Instance string `in:"query"                         dc:"可选：按指定实例标识（如 r0）筛选运行日志"`
}

// LogsRes 应用日志响应（已做环境变量密钥脱敏）。
type LogsRes struct {
	Type  string   `json:"type"  dc:"日志类型"`
	Lines []string `json:"lines" dc:"按时间排序的脱敏日志行"`
}

// AccessStatsReq 查询应用费用去向与访问分析（直接由 OpenObserve SQL 聚合返回）。
type AccessStatsReq struct {
	g.Meta  `path:"/workspaces/{ws}/apps/{app}/access-stats" method:"get" tags:"应用观测" summary:"查看应用费用去向与访问分析"`
	Ws      string `in:"path"  v:"required" dc:"工作空间 slug"`
	App     string `in:"path"  v:"required" dc:"应用 slug"`
	Range   string `in:"query" v:"in:15m,1h,6h,24h,7d," dc:"分析时间窗（15m / 1h / 6h / 24h / 7d，默认 1h）"`
	Minutes int    `in:"query" v:"min:0|max:90" dc:"兼容旧参数的统计分钟数"`
}

// AccessStatsRes 应用费用去向与访问分析响应。
type AccessStatsRes struct {
	Stats any `json:"stats" dc:"费用去向与访问分析"`
}

// AccessLogsReq 查询应用历史扣费与访问明细。
type AccessLogsReq struct {
	g.Meta      `path:"/workspaces/{ws}/apps/{app}/access-logs" method:"get" tags:"应用观测" summary:"查询应用历史扣费与访问日志"`
	Ws          string `in:"path"  v:"required" dc:"工作空间 slug"`
	App         string `in:"path"  v:"required" dc:"应用 slug"`
	Range       string `in:"query" v:"in:15m,1h,6h,24h,7d," dc:"预设时间窗（与 from/to 二选一，默认 1h）"`
	From        string `in:"query" dc:"开始时间，RFC3339"`
	To          string `in:"query" dc:"结束时间，RFC3339"`
	Category    string `in:"query" v:"in:all,fn,cron,static,data,storage," dc:"计费分类过滤"`
	StatusGroup string `in:"query" json:"status_group" v:"in:all,error,5xx," dc:"状态码过滤：all / error(4xx+5xx) / 5xx"`
	Limit       int    `in:"query" v:"min:0|max:200" dc:"返回条数（默认 50，最大 200）"`
	Offset      int    `in:"query" v:"min:0|max:2000" dc:"分页偏移量"`
	Keyword     string `in:"query" dc:"请求路径、SQL/KV 摘要或日志关键词"`
}

// AccessLogsRes 历史访问明细响应。
type AccessLogsRes struct {
	Items []map[string]any `json:"items" dc:"访问日志明细"`
}

// AppKVListReq 管理台按前缀查看应用内置 KV 列表（服务端强制最多返回 50 条并对大值做预览截断防卡死）。
type AppKVListReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/kv" method:"get" tags:"应用数据调试" summary:"管理台查询应用 KV 列表"`
	Ws     string `in:"path"  v:"required" dc:"工作空间 slug"`
	App    string `in:"path"  v:"required" dc:"应用 slug"`
	Prefix string `in:"query" json:"prefix" dc:"可选键名前缀"`
	Limit  int    `in:"query" json:"limit"  v:"min:0" dc:"返回上限（网页预览强制上限 50）"`
}

// AppKVListRes 管理台应用 KV 列表响应。
type AppKVListRes struct {
	Backend       string          `json:"backend"                  dc:"当前 KV 存储后端（redis 或 postgres）"`
	Items         []datav1.KVItem `json:"items"                    dc:"KV 预览列表（最多 50 条）"`
	Limit         int             `json:"limit"                    dc:"本次生效的最大返回条数"`
	Truncated     bool            `json:"truncated"                dc:"是否存在超出上限未展示的更多键"`
	TruncatedKeys []string        `json:"truncated_keys,omitempty" dc:"值体积过大在列表页已截断预览的键名集合（编辑时按需拉取完整值）"`
}

// AppKVGetReq 管理台按需读取单个应用 KV 键的完整值（用于编辑列表页已截断的大值键）。
type AppKVGetReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/kv/{key}" method:"get" tags:"应用数据调试" summary:"管理台读取单个应用 KV 完整值"`
	Ws     string `in:"path" v:"required" dc:"工作空间 slug"`
	App    string `in:"path" v:"required" dc:"应用 slug"`
	Key    string `in:"path" v:"required|max-length:255" dc:"键名"`
}

// AppKVGetRes 管理台读取单个应用 KV 响应。
type AppKVGetRes struct {
	Item datav1.KVItem `json:"item" dc:"完整 KV 记录"`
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

// ==================== 自定义独立域名管理 ====================

// AppDomainItem 自定义独立域名展示结构（永不回显私钥明文，仅展示证书状态与摘要）。
type AppDomainItem struct {
	Id              int64    `json:"id"`
	Domain          string   `json:"domain"`
	Url             string   `json:"url"`
	Enabled         bool     `json:"enabled"`
	EnableHttps     bool     `json:"enable_https"`
	HasTlsCert      bool     `json:"has_tls_cert"`
	TlsCertSubject  string   `json:"tls_cert_subject"`
	TlsCertNotAfter string   `json:"tls_cert_not_after"`
	TlsCertDnsNames []string `json:"tls_cert_dns_names"`
	VerifyToken     string   `json:"verify_token"`
	VerifiedAt      string   `json:"verified_at"`
	Note            string   `json:"note"`
	CreatedAt       string   `json:"created_at"`
}

// ListDomainsReq 查询应用绑定的全部自定义独立域名。
type ListDomainsReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/domains" method:"get" tags:"应用域名" summary:"列出应用自定义域名"`
	Ws     string `in:"path" v:"required" dc:"工作空间 slug"`
	App    string `in:"path" v:"required" dc:"应用 slug"`
}

// ListDomainsRes 应用自定义域名列表响应。
type ListDomainsRes struct {
	Items []AppDomainItem `json:"items"`
}

// CreateDomainReq 为应用绑定新的自定义独立域名。
type CreateDomainReq struct {
	g.Meta      `path:"/workspaces/{ws}/apps/{app}/domains" method:"post" tags:"应用域名" summary:"绑定自定义独立域名"`
	Ws          string `in:"path" v:"required" dc:"工作空间 slug"`
	App         string `in:"path" v:"required" dc:"应用 slug"`
	Domain      string `json:"domain"       v:"required|length:4,253" dc:"完整域名（如 api.example.com）"`
	Note        string `json:"note"         v:"max-length:255"       dc:"备注说明"`
	EnableHttps *bool  `json:"enable_https"                          dc:"是否启用 HTTPS 访问（默认跟随平台协议策略）"`
	TlsCertPem  string `json:"tls_cert_pem" v:"max-length:65536"     dc:"可选：TLS 证书公钥 PEM（支持完整证书链）"`
	TlsKeyPem   string `json:"tls_key_pem"  v:"max-length:65536"     dc:"可选：TLS 证书私钥 PEM（加密存库，绝不回显）"`
}

// CreateDomainRes 绑定自定义域名响应。
type CreateDomainRes struct {
	Domain AppDomainItem `json:"domain"`
}

// UpdateDomainReq 启停或更新自定义域名备注、HTTPS 开关与 TLS 证书。
type UpdateDomainReq struct {
	g.Meta       `path:"/workspaces/{ws}/apps/{app}/domains/{domainId}" method:"patch" tags:"应用域名" summary:"更新自定义域名配置"`
	Ws           string  `in:"path" v:"required"         dc:"工作空间 slug"`
	App          string  `in:"path" v:"required"         dc:"应用 slug"`
	DomainId     int64   `in:"path" v:"required|min:1"   dc:"域名记录 ID"`
	Enabled      *bool   `json:"enabled"                 dc:"是否启用路由"`
	Note         *string `json:"note" v:"max-length:255" dc:"备注说明"`
	EnableHttps  *bool   `json:"enable_https"            dc:"是否启用 HTTPS 访问"`
	TlsCertPem   *string `json:"tls_cert_pem" v:"max-length:65536" dc:"可选：更新 TLS 证书公钥 PEM"`
	TlsKeyPem    *string `json:"tls_key_pem"  v:"max-length:65536" dc:"可选：更新 TLS 证书私钥 PEM"`
	ClearTlsCert bool    `json:"clear_tls_cert"          dc:"为 true 时清除已保存的自定义证书"`
}

// UpdateDomainRes 更新自定义域名响应。
type UpdateDomainRes struct {
	Domain AppDomainItem `json:"domain"`
}

// DeleteDomainReq 解绑并删除自定义域名。
type DeleteDomainReq struct {
	g.Meta   `path:"/workspaces/{ws}/apps/{app}/domains/{domainId}" method:"delete" tags:"应用域名" summary:"解绑自定义域名"`
	Ws       string `in:"path" v:"required"       dc:"工作空间 slug"`
	App      string `in:"path" v:"required"       dc:"应用 slug"`
	DomainId int64  `in:"path" v:"required|min:1" dc:"域名记录 ID"`
}

// DeleteDomainRes 解绑自定义域名响应。
type DeleteDomainRes struct {
	Deleted bool `json:"deleted"`
}

// ==================== 定时任务触发器（Cron） ====================

// AppCronItem 应用定时任务触发器展示结构。
type AppCronItem struct {
	Id             int64  `json:"id"`
	Name           string `json:"name"`
	Schedule       string `json:"schedule"`
	Timezone       string `json:"timezone"`
	HttpMethod     string `json:"http_method"`
	TargetPath     string `json:"target_path"`
	PayloadJson    string `json:"payload_json"`
	Enabled        bool   `json:"enabled"`
	LastRunAt      string `json:"last_run_at"`
	LastStatusCode int    `json:"last_status_code"`
	LastDurationMs int    `json:"last_duration_ms"`
	LastError      string `json:"last_error"`
	CreatedAt      string `json:"created_at"`
}

// ListCronsReq 查询应用的定时任务列表。
type ListCronsReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/crons" method:"get" tags:"定时任务" summary:"列出应用定时任务"`
	Ws     string `in:"path" v:"required" dc:"工作空间 slug"`
	App    string `in:"path" v:"required" dc:"应用 slug"`
}

// ListCronsRes 应用定时任务列表响应。
type ListCronsRes struct {
	Items []AppCronItem `json:"items"`
}

// CreateCronReq 新建应用定时任务。
type CreateCronReq struct {
	g.Meta      `path:"/workspaces/{ws}/apps/{app}/crons" method:"post" tags:"定时任务" summary:"新建应用定时任务"`
	Ws          string `in:"path" v:"required" dc:"工作空间 slug"`
	App         string `in:"path" v:"required" dc:"应用 slug"`
	Name        string `json:"name"         v:"required|length:1,64"                     dc:"任务名称"`
	Schedule    string `json:"schedule"     v:"required|length:9,64"                     dc:"5 段 Cron 表达式（分 时 日 月 周）"`
	Timezone    string `json:"timezone"     v:"max-length:64"                            dc:"调度时区（默认 Asia/Shanghai）"`
	HttpMethod  string `json:"http_method"  v:"in:GET,POST,PUT,DELETE,"                  dc:"触发 HTTP 方法（默认 POST）"`
	TargetPath  string `json:"target_path"  v:"max-length:255"                           dc:"触发路径（默认 /）"`
	PayloadJson string `json:"payload_json" v:"max-length:16384"                         dc:"可选 JSON 请求体"`
	Enabled     *bool  `json:"enabled"                                                   dc:"是否启用（默认 true）"`
}

// CreateCronRes 新建定时任务响应。
type CreateCronRes struct {
	Cron AppCronItem `json:"cron"`
}

// UpdateCronReq 更新应用定时任务。
type UpdateCronReq struct {
	g.Meta      `path:"/workspaces/{ws}/apps/{app}/crons/{cronId}" method:"patch" tags:"定时任务" summary:"更新应用定时任务"`
	Ws          string  `in:"path" v:"required"       dc:"工作空间 slug"`
	App         string  `in:"path" v:"required"       dc:"应用 slug"`
	CronId      int64   `in:"path" v:"required|min:1" dc:"定时任务 ID"`
	Name        *string `json:"name"         v:"length:1,64"`
	Schedule    *string `json:"schedule"     v:"length:9,64"`
	Timezone    *string `json:"timezone"     v:"max-length:64"`
	HttpMethod  *string `json:"http_method"  v:"in:GET,POST,PUT,DELETE"`
	TargetPath  *string `json:"target_path"  v:"max-length:255"`
	PayloadJson *string `json:"payload_json" v:"max-length:16384"`
	Enabled     *bool   `json:"enabled"`
}

// UpdateCronRes 更新定时任务响应。
type UpdateCronRes struct {
	Cron AppCronItem `json:"cron"`
}

// DeleteCronReq 删除应用定时任务。
type DeleteCronReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/crons/{cronId}" method:"delete" tags:"定时任务" summary:"删除应用定时任务"`
	Ws     string `in:"path" v:"required"       dc:"工作空间 slug"`
	App    string `in:"path" v:"required"       dc:"应用 slug"`
	CronId int64  `in:"path" v:"required|min:1" dc:"定时任务 ID"`
}

// DeleteCronRes 删除定时任务响应。
type DeleteCronRes struct {
	Deleted bool `json:"deleted"`
}

// RunCronReq 立即手动触发一次定时任务并返回执行结果。
type RunCronReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/crons/{cronId}/run" method:"post" tags:"定时任务" summary:"立即触发一次定时任务"`
	Ws     string `in:"path" v:"required"       dc:"工作空间 slug"`
	App    string `in:"path" v:"required"       dc:"应用 slug"`
	CronId int64  `in:"path" v:"required|min:1" dc:"定时任务 ID"`
}

// RunCronRes 手动触发定时任务响应。
type RunCronRes struct {
	StatusCode int         `json:"status_code"`
	DurationMs int         `json:"duration_ms"`
	Error      string      `json:"error"`
	BodySample string      `json:"body_sample"`
	Cron       AppCronItem `json:"cron"`
}

// ==================== 跨节点池异步迁移与状态追踪 ====================

// AppMigrationItem 单次跨节点池迁移任务记录与进度快照。
type AppMigrationItem struct {
	Id             int64  `json:"id"`
	AppId          int64  `json:"app_id"`
	SourcePoolSlug string `json:"source_pool_slug"`
	TargetPoolSlug string `json:"target_pool_slug"`
	MigratePg      bool   `json:"migrate_pg"`
	MigrateRedis   bool   `json:"migrate_redis"`
	DataFrozen     bool   `json:"data_frozen"`
	Status         string `json:"status"`
	Stage          string `json:"stage"`
	Progress       int    `json:"progress"`
	RetryCount     int    `json:"retry_count"`
	MaxRetries     int    `json:"max_retries"`
	ErrorMessage   string `json:"error_message"`
	LogsText       string `json:"logs_text"`
	StartedAt      string `json:"started_at"`
	FinishedAt     string `json:"finished_at"`
}

// MigrateReq 发起应用跨节点池异步迁移请求（自动解析目标 PG/Redis 数据节点，无需人工指定）。
type MigrateReq struct {
	g.Meta         `path:"/workspaces/{ws}/apps/{app}/migrate" method:"post" tags:"应用管理" summary:"发起应用跨节点池迁移"`
	Ws             string `in:"path" v:"required"                 dc:"工作空间 slug"`
	App            string `in:"path" v:"required"                 dc:"应用 slug"`
	TargetPoolSlug string `json:"target_pool_slug" v:"required|max-length:64" dc:"目标算力节点池 slug"`
}

// MigrateRes 发起跨节点池迁移响应（返回异步任务记录供前端轮询进度）。
type MigrateRes struct {
	Migration AppMigrationItem `json:"migration"`
}

// ListMigrationsReq 查询应用最近的跨节点池迁移记录与实时进度。
type ListMigrationsReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/migrations" method:"get" tags:"应用管理" summary:"查询应用迁移任务记录与进度"`
	Ws     string `in:"path" v:"required" dc:"工作空间 slug"`
	App    string `in:"path" v:"required" dc:"应用 slug"`
}

// ListMigrationsRes 应用迁移任务列表响应。
type ListMigrationsRes struct {
	Active *AppMigrationItem  `json:"active"`
	Items  []AppMigrationItem `json:"items"`
}

// ==================== 多实例端点发现 ====================

// ListEndpointsReq 查询应用的多节点实例分布与实时容器清单（供控制台与多实例服务发现）。
type ListEndpointsReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/endpoints" method:"get" tags:"多实例调度" summary:"查询应用多实例分布"`
	Ws     string `in:"path" v:"required" dc:"工作空间 slug"`
	App    string `in:"path" v:"required" dc:"应用 slug"`
}

// ListEndpointsRes 应用多实例分布响应。
type ListEndpointsRes struct {
	RoutingStrategy string              `json:"routing_strategy" dc:"当前路由策略"`
	StickyKey       string              `json:"sticky_key"       dc:"粘性路由键"`
	Deployments     []AppDeploymentItem `json:"deployments"      dc:"跨节点部署与容器实例列表"`
	GatewayHosts    []string            `json:"gateway_hosts"    dc:"当前在线边缘网关公网入口主机列表"`
}
