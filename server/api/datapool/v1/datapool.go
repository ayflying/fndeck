package v1

import "github.com/gogf/gf/v2/frame/g"

// DataPoolItem 数据资源池摘要（支持 PG 数据池与 Redis 数据池）。
type DataPoolItem struct {
	Id                int64   `json:"id"                 dc:"数据池主键 ID"`
	Slug              string  `json:"slug"               dc:"数据池唯一标识"`
	Name              string  `json:"name"               dc:"数据池显示名称"`
	EngineType        string  `json:"engine_type"        dc:"底层引擎类型（pg / redis）"`
	Visibility        string  `json:"visibility"         dc:"可见范围（public / whitelist / admin_only）"`
	AllowedWorkspaces []int64 `json:"allowed_workspaces" dc:"白名单空间 ID 列表"`
	IsDefault         bool    `json:"is_default"         dc:"是否为该引擎平台默认数据池"`
	Note              string  `json:"note"               dc:"备注说明"`
	OnlineNodes       int     `json:"online_nodes"       dc:"在线数据节点数"`
	TotalNodes        int     `json:"total_nodes"        dc:"数据节点总数"`
	BoundApps         int     `json:"bound_apps"         dc:"当前池内已绑定应用数"`
}

// DataNodeMemberSummary 集群/主从节点的轻量成员条目（用于树形列表零阻塞展开）。
type DataNodeMemberSummary struct {
	Addr          string `json:"addr"            dc:"脱敏成员地址（host:port）"`
	Role          string `json:"role"            dc:"成员角色（writer / reader / master / replica / sentinel）"`
	RoleLabel     string `json:"role_label"      dc:"成员角色中文说明"`
	Version       string `json:"version"         dc:"成员实例真实数据库版本号（如 PostgreSQL 19.x / Redis 8.x）"`
	Removable     bool   `json:"removable"       dc:"是否支持单独移除此成员"`
	Managed       bool   `json:"managed"         dc:"是否由算力节点自动托管部署"`
	AgentNodeName string `json:"agent_node_name" dc:"承载此成员的算力节点名称"`
}

// ManagedMemberMeta 算力节点自动托管的 PG/Redis 容器脱敏参数（供前端展示与在线修改，绝不含密码）。
type ManagedMemberMeta struct {
	Addr              string `json:"addr"               dc:"成员服务地址（host:port）"`
	SentinelAddr      string `json:"sentinel_addr"      dc:"哨兵监听地址（仅 Redis Sentinel）"`
	AgentNodeUid      string `json:"agent_node_uid"     dc:"托管所在算力节点 UID"`
	AgentNodeName     string `json:"agent_node_name"    dc:"托管所在算力节点名称"`
	ContainerName     string `json:"container_name"     dc:"数据容器名"`
	SentinelContainer string `json:"sentinel_container" dc:"哨兵容器名（仅 Redis Sentinel）"`
	VolumeName        string `json:"volume_name"        dc:"持久化数据卷名"`
	Host              string `json:"host"               dc:"对外可达宿主机 IP"`
	Port              int    `json:"port"               dc:"宿主机映射数据端口"`
	SentinelPort      int    `json:"sentinel_port"      dc:"宿主机映射哨兵端口（仅 Redis Sentinel）"`
	Role              string `json:"role"               dc:"成员角色（writer / reader / master / replica）"`
	Image             string `json:"image"              dc:"容器镜像"`
	MaxMemoryMb       int    `json:"max_memory_mb"      dc:"Redis 内存上限（MB）"`
	MaxMemoryPolicy   string `json:"max_memory_policy"  dc:"Redis 内存淘汰策略"`
	AppendOnly        bool   `json:"append_only"        dc:"Redis 是否开启 AOF 持久化"`
	MaxConnections    int    `json:"max_connections"    dc:"PostgreSQL 最大连接数"`
	SharedBuffers     string `json:"shared_buffers"     dc:"PostgreSQL shared_buffers 配置"`
	DbName            string `json:"db_name"            dc:"PostgreSQL 数据库名"`
}

// DataNodeProvisionTask 记录算力托管数据节点或集群成员后台异步部署的实时进度与步骤日志。
type DataNodeProvisionTask struct {
	Action     string   `json:"action"                dc:"任务类型（provision_node / provision_member）"`
	Target     string   `json:"target,omitempty"      dc:"目标容器名或成员地址"`
	Status     string   `json:"status"                dc:"任务状态（running / succeeded / failed）"`
	Progress   int      `json:"progress"              dc:"进度百分比（0~100）"`
	Stage      string   `json:"stage"                 dc:"当前执行阶段说明"`
	Logs       []string `json:"logs"                  dc:"带时间戳的完整创建步骤日志"`
	StartedAt  string   `json:"started_at,omitempty"  dc:"任务开始时间（RFC3339）"`
	FinishedAt string   `json:"finished_at,omitempty" dc:"任务结束时间（RFC3339）"`
	Error      string   `json:"error,omitempty"       dc:"失败原因摘要"`
}

// DataNodeItem 数据节点实例概览（绝不回显明文连接串或密码，仅展示脱敏主机摘要）。
type DataNodeItem struct {
	Id                  int64                   `json:"id"                    dc:"数据节点主键 ID"`
	PoolId              int64                   `json:"pool_id"               dc:"归属数据池 ID"`
	PoolSlug            string                  `json:"pool_slug"             dc:"归属数据池标识"`
	Name                string                  `json:"name"                  dc:"节点名称"`
	EngineType          string                  `json:"engine_type"           dc:"引擎类型（pg / redis）"`
	Mode                string                  `json:"mode"                  dc:"部署形态（standalone / primary_replica / sentinel / cluster）"`
	Version             string                  `json:"version"               dc:"真实数据库引擎版本号（如 PostgreSQL 19.x / Redis 8.x）"`
	EndpointPreview     string                  `json:"endpoint_preview"      dc:"脱敏后的主机端口摘要"`
	ReadEndpointPreview string                  `json:"read_endpoint_preview" dc:"脱敏后的只读副本主机端口摘要（仅 PG 主从）"`
	HasReadReplica      bool                    `json:"has_read_replica"      dc:"是否已配置只读从库"`
	MasterName          string                  `json:"master_name"           dc:"Redis 哨兵 Master 名称（仅 sentinel 模式）"`
	Status              string                  `json:"status"                dc:"节点状态（online / offline / draining / provisioning）"`
	BoundApps           int                     `json:"bound_apps"            dc:"当前绑定在此节点上的应用数"`
	LastCheckAt         string                  `json:"last_check_at"         dc:"最近一次连通性探测时间"`
	LastError           string                  `json:"last_error"            dc:"最近探测失败原因"`
	Managed             bool                    `json:"managed"               dc:"是否包含算力节点自动托管的容器实例"`
	ManagedMembers      []ManagedMemberMeta     `json:"managed_members"       dc:"算力托管成员参数快照（用于在线修改参数与切换模式）"`
	Members             []DataNodeMemberSummary `json:"members"               dc:"成员实例列表（用于树形展示与单独管理）"`
	ProvisionTask       *DataNodeProvisionTask  `json:"provision_task,omitempty" dc:"最近一次算力托管异步创建/扩容任务进度与日志"`
}

// ListReq 列出当前用户/空间有权查看的数据池与数据节点。
type ListReq struct {
	g.Meta        `path:"/data-pools" method:"get" tags:"数据池管理" summary:"列出可用数据池与数据节点"`
	EngineType    string `in:"query" json:"engine_type" v:"in:,pg,redis" dc:"可选：按引擎过滤（pg / redis）"`
	WorkspaceSlug string `in:"query" json:"workspace"                    dc:"可选：按工作空间过滤可见池"`
}

// ListRes 数据池与数据节点列表响应。
type ListRes struct {
	Pools []DataPoolItem `json:"pools" dc:"数据池列表"`
	Nodes []DataNodeItem `json:"nodes" dc:"数据节点列表"`
}

// UpsertPoolReq 创建或更新数据池（仅 super_admin）。
type UpsertPoolReq struct {
	g.Meta            `path:"/admin/data-pools" method:"post" tags:"数据池管理" summary:"创建或更新数据池"`
	Slug              string  `json:"slug"               v:"required|length:2,32|regex:^[a-z0-9][a-z0-9-]*[a-z0-9]$" dc:"数据池短名"`
	Name              string  `json:"name"               v:"required|length:1,64"                                    dc:"显示名称"`
	EngineType        string  `json:"engine_type"        v:"required|in:pg,redis"                                    dc:"引擎类型（pg / redis）"`
	Visibility        string  `json:"visibility"         v:"required|in:public,whitelist,admin_only"                 dc:"可见策略"`
	AllowedWorkspaces []int64 `json:"allowed_workspaces"                                                             dc:"白名单空间 ID 列表"`
	IsDefault         bool    `json:"is_default"                                                                     dc:"是否设为该引擎默认数据池"`
	Note              string  `json:"note"               v:"max-length:255"                                          dc:"备注说明"`
}

// UpsertPoolRes 创建或更新数据池响应。
type UpsertPoolRes struct {
	Pool DataPoolItem `json:"pool"`
}

// DeletePoolReq 删除空数据池（仅 super_admin，池下仍有节点时拒绝）。
type DeletePoolReq struct {
	g.Meta `path:"/admin/data-pools/{id}" method:"delete" tags:"数据池管理" summary:"删除数据池"`
	Id     int64 `in:"path" v:"required|min:1" dc:"数据池 ID"`
}

// DeletePoolRes 删除数据池响应。
type DeletePoolRes struct {
	Deleted bool `json:"deleted"`
}

// CreateNodeReq 向指定数据池纳管新的 PG / Redis 数据节点（仅 super_admin）。
type CreateNodeReq struct {
	g.Meta     `path:"/admin/data-nodes" method:"post" tags:"数据池管理" summary:"纳管新数据节点"`
	PoolSlug   string `json:"pool_slug"   v:"required|max-length:64"                           dc:"归属数据池标识"`
	Name       string `json:"name"        v:"required|length:1,64"                             dc:"节点名称"`
	Mode       string `json:"mode"        v:"in:,standalone,primary_replica,sentinel,cluster"  dc:"部署形态"`
	Dsn        string `json:"dsn"         v:"required|max-length:2048"                         dc:"主连接串（AES-256-GCM 加密保存）"`
	ReadDsn    string `json:"read_dsn"    v:"max-length:2048"                                  dc:"可选：PG 只读副本连接串"`
	MasterName string `json:"master_name" v:"max-length:64"                                    dc:"可选：Redis Sentinel Master 名称"`
	Status     string `json:"status"      v:"in:,online,offline,draining"                      dc:"初始状态（默认按探测结果）"`
}

// CreateNodeRes 纳管新数据节点响应。
type CreateNodeRes struct {
	Node DataNodeItem `json:"node"`
}

// UpdateNodeReq 更新数据节点名称、连接串、状态或所属同引擎数据池（仅 super_admin）。
type UpdateNodeReq struct {
	g.Meta     `path:"/admin/data-nodes/{id}" method:"put" tags:"数据池管理" summary:"更新数据节点配置"`
	Id         int64  `in:"path"          v:"required|min:1"                                   dc:"数据节点 ID"`
	PoolSlug   string `json:"pool_slug"   v:"max-length:64"                                    dc:"可选：调整归属同引擎数据池"`
	Name       string `json:"name"        v:"required|length:1,64"                             dc:"节点名称"`
	Mode       string `json:"mode"        v:"in:,standalone,primary_replica,sentinel,cluster"  dc:"部署形态"`
	Dsn        string `json:"dsn"         v:"max-length:2048"                                  dc:"可选：更新主连接串（留空保持不变）"`
	ReadDsn    string `json:"read_dsn"    v:"max-length:2048"                                  dc:"可选：更新只读副本连接串（传空串且 clear_read_dsn=true 清空）"`
	ClearRead  bool   `json:"clear_read_dsn"                                                   dc:"为 true 时清空只读副本连接串"`
	MasterName string `json:"master_name" v:"max-length:64"                                    dc:"可选：Redis Sentinel Master 名称"`
	Status     string `json:"status"      v:"in:,online,offline,draining"                      dc:"节点状态（online / offline / draining）"`
}

// UpdateNodeRes 更新数据节点响应。
type UpdateNodeRes struct {
	Node DataNodeItem `json:"node"`
}

// DeleteNodeReq 移除未绑定应用的数据节点（仅 super_admin）；算力托管节点默认彻底删除宿主机容器与数据卷，零残留。
type DeleteNodeReq struct {
	g.Meta        `path:"/admin/data-nodes/{id}" method:"delete" tags:"数据池管理" summary:"移除数据节点"`
	Id            int64 `in:"path"  v:"required|min:1" dc:"数据节点 ID"`
	KeepContainer bool  `in:"query" json:"keep_container" dc:"为 true 时跳过宿主机容器清理、仅删平台记录（默认 false：同步彻底删除托管容器与数据卷）"`
}

// DeleteNodeRes 移除数据节点响应。
type DeleteNodeRes struct {
	Deleted bool `json:"deleted"`
}

// TestNodeReq 实时探测 PG / Redis 连接串连通性（支持新建前预检或对已有节点 ID 探测）。
type TestNodeReq struct {
	g.Meta     `path:"/admin/data-nodes/test" method:"post" tags:"数据池管理" summary:"测试数据节点连通性"`
	NodeId     int64  `json:"node_id"                                                          dc:"可选：直接测试已纳管节点 ID"`
	EngineType string `json:"engine_type" v:"in:,pg,redis"                                     dc:"引擎类型（未传 node_id 时必填）"`
	Mode       string `json:"mode"        v:"in:,standalone,primary_replica,sentinel,cluster"  dc:"部署形态"`
	Dsn        string `json:"dsn"         v:"max-length:2048"                                  dc:"待测主连接串"`
	ReadDsn    string `json:"read_dsn"    v:"max-length:2048"                                  dc:"可选：待测只读副本连接串"`
	MasterName string `json:"master_name" v:"max-length:64"                                    dc:"可选：Redis Sentinel Master 名称"`
}

// TestNodeRes 探测结果响应。
type TestNodeRes struct {
	Ok        bool   `json:"ok"`
	LatencyMs int64  `json:"latency_ms"`
	Message   string `json:"message"`
}

// MemberComposeReq 为已有 PG 主库或 Redis 集群生成新成员的 docker-compose.yml（自动复用原密码与主节点配置）。
type MemberComposeReq struct {
	g.Meta       `path:"/admin/data-nodes/{id}/member-compose" method:"post" tags:"数据池管理" summary:"生成集群扩容成员容器编排"`
	Id           int64  `in:"path"            v:"required|min:1"            dc:"已有主节点/集群 ID"`
	Host         string `json:"host"          v:"required|max-length:128"   dc:"新成员目标服务器 IP"`
	Port         int    `json:"port"          v:"min:0|max:65535"           dc:"新成员主服务映射端口（留空用默认值）"`
	SentinelPort int    `json:"sentinel_port" v:"min:0|max:65535"           dc:"Redis 哨兵映射端口（仅 sentinel 模式，默认 26380）"`
	Role         string `json:"role"          v:"in:,master,replica"        dc:"新成员角色（Redis Cluster 可选 master/replica）"`
	MaxMemoryMb     int    `json:"max_memory_mb"     v:"min:0|max:131072"          dc:"Redis 内存上限 MB（默认 512）"`
	MemberName      string `json:"member_name"       v:"max-length:64"             dc:"可选：新成员容器名后缀"`
	PrimaryReplHost string `json:"primary_repl_host" v:"max-length:128"            dc:"可选：PG 主库复制直连内网 IP（留空沿用主库接入 IP）"`
}

// MemberComposeRes 集群扩容成员编排响应。
type MemberComposeRes struct {
	ComposeYaml           string `json:"compose_yaml"            dc:"可直接粘贴到新机器部署的 docker-compose.yml"`
	Label                 string `json:"label"                   dc:"编排标题"`
	Summary               string `json:"summary"                 dc:"操作说明与自动并入提示"`
	PreviewAddr           string `json:"preview_addr"            dc:"脱敏后的新成员预览地址"`
	EffectivePort         int    `json:"effective_port"          dc:"实际采用的主服务端口"`
	EffectiveSentinelPort int    `json:"effective_sentinel_port" dc:"实际采用的哨兵端口（仅 sentinel 模式）"`
}

// JoinMemberReq 探测新部署的集群成员并自动复用已有集群密码将其并入集群连接串。
type JoinMemberReq struct {
	g.Meta       `path:"/admin/data-nodes/{id}/join-member" method:"post" tags:"数据池管理" summary:"测试并自动并入已有数据集群"`
	Id           int64  `in:"path"            v:"required|min:1"            dc:"已有主节点/集群 ID"`
	Host         string `json:"host"          v:"required|max-length:128"   dc:"新成员服务器 IP"`
	Port         int    `json:"port"          v:"required|min:1|max:65535"  dc:"新成员主服务端口"`
	SentinelPort int    `json:"sentinel_port" v:"min:0|max:65535"           dc:"Redis 哨兵端口（仅 sentinel 模式，默认 26380）"`
	Role         string `json:"role"          v:"in:,master,replica"        dc:"新成员角色（Redis Cluster 可选 master/replica）"`
}

// JoinMemberRes 并入已有集群结果响应。
type JoinMemberRes struct {
	Ok      bool         `json:"ok"`
	Message string       `json:"message"`
	Node    DataNodeItem `json:"node"`
}

// PGActivityItem PostgreSQL 当前会话与查询活动概览。
type PGActivityItem struct {
	Pid        int    `json:"pid"         dc:"会话进程 ID"`
	Username   string `json:"username"    dc:"数据库用户"`
	State      string `json:"state"       dc:"会话状态"`
	DurationMs int64  `json:"duration_ms" dc:"当前查询已执行毫秒数"`
	Query      string `json:"query"       dc:"SQL 摘要（已截断）"`
}

// DataNodeMemberDetail 单个 PG / Redis 集群成员的实时健康与负载详情。
type DataNodeMemberDetail struct {
	Addr             string            `json:"addr"               dc:"脱敏成员地址（host:port）"`
	Role             string            `json:"role"               dc:"成员角色（writer / reader / master / replica / sentinel）"`
	RoleLabel        string            `json:"role_label"         dc:"成员角色中文标签"`
	Status           string            `json:"status"             dc:"实时探测状态（online / offline）"`
	LatencyMs        int64             `json:"latency_ms"         dc:"实时探测延迟（毫秒）"`
	Version          string            `json:"version"            dc:"引擎版本号"`
	Removable        bool              `json:"removable"          dc:"是否允许单独从此集群移除"`
	Managed          bool              `json:"managed"            dc:"是否由算力节点自动托管"`
	AgentNodeUid     string            `json:"agent_node_uid"     dc:"承载该成员的算力节点 UID"`
	AgentNodeName    string            `json:"agent_node_name"    dc:"承载该成员的算力节点名"`
	ContainerName    string            `json:"container_name"     dc:"托管容器名"`
	Slots            string            `json:"slots"              dc:"Redis Cluster 持有槽位区间"`
	CpuPercent       float64           `json:"cpu_percent"        dc:"实时 CPU 百分比（-1 表示无数据）"`
	CpuSource        string            `json:"cpu_source"         dc:"CPU 数据来源（redis_process / host_agent / 空）"`
	HostNodeName     string            `json:"host_node_name"     dc:"自动匹配到的同机算力节点名"`
	HostCpuPercent   float64           `json:"host_cpu_percent"   dc:"同机算力节点宿主机 CPU 百分比（-1 表示未匹配）"`
	HostMemPercent   float64           `json:"host_mem_percent"   dc:"同机算力节点宿主机内存百分比（-1 表示未匹配）"`
	MemoryUsedBytes  int64             `json:"memory_used_bytes"  dc:"Redis 已用内存字节数"`
	MemoryLimitBytes int64             `json:"memory_limit_bytes" dc:"Redis 内存上限字节数"`
	MemoryPercent    float64           `json:"memory_percent"     dc:"内存使用率百分比（-1 表示无上限或无数据）"`
	Connections      int64             `json:"connections"        dc:"当前客户端连接数"`
	MaxConnections   int64             `json:"max_connections"    dc:"最大允许连接数"`
	ActiveQueries    int64             `json:"active_queries"     dc:"PG 当前活跃查询数"`
	OpsPerSec        int64             `json:"ops_per_sec"        dc:"Redis 实时每秒操作数（QPS）"`
	KeyCount         int64             `json:"key_count"          dc:"Redis 总 Key 数"`
	HitRate          float64           `json:"hit_rate"           dc:"缓存命中率百分比（-1 表示无数据）"`
	DbSizeBytes      int64             `json:"db_size_bytes"      dc:"PG 当前库占用磁盘字节数"`
	ReplState        string            `json:"repl_state"         dc:"主从同步状态与延迟摘要"`
	UptimeSec        int64             `json:"uptime_sec"         dc:"实例已运行时长（秒）"`
	Error            string            `json:"error"              dc:"探测失败原因"`
	ExtraStats       map[string]string `json:"extra_stats"        dc:"补充运行参数与状态键值"`
	TopQueries       []PGActivityItem  `json:"top_queries"        dc:"PG 当前活跃会话列表"`
}

// DataNodeBoundAppItem 绑定在当前数据节点上的应用及独立 Schema 空间占用。
type DataNodeBoundAppItem struct {
	AppId           int64  `json:"app_id"            dc:"应用 ID"`
	WorkspaceSlug   string `json:"workspace_slug"    dc:"所属空间标识"`
	AppSlug         string `json:"app_slug"          dc:"应用标识"`
	PgSchemaName    string `json:"pg_schema_name"    dc:"PG 独立 Schema 名（仅 PG 节点）"`
	SchemaSizeBytes int64  `json:"schema_size_bytes" dc:"Schema 占用磁盘字节数"`
}

// DetailNodeReq 获取指定数据集群及所有成员的实时拓扑、负载指标与绑定应用详情。
type DetailNodeReq struct {
	g.Meta `path:"/data-nodes/{id}/detail" method:"get" tags:"数据池管理" summary:"查看数据集群与成员实时详情"`
	Id     int64 `in:"path" v:"required|min:1" dc:"数据节点/集群 ID"`
}

// DetailNodeRes 数据集群与成员实时详情响应。
type DetailNodeRes struct {
	Node      DataNodeItem           `json:"node"`
	Members   []DataNodeMemberDetail `json:"members"`
	BoundApps []DataNodeBoundAppItem `json:"bound_apps"`
}

// RemoveMemberReq 从已有 PG 主从或 Redis 哨兵/分片集群中单独移除指定成员（保留主库/其余节点）；托管成员默认同步彻底删除宿主机容器与数据卷。
type RemoveMemberReq struct {
	g.Meta        `path:"/admin/data-nodes/{id}/remove-member" method:"post" tags:"数据池管理" summary:"从已有数据集群单独移除成员"`
	Id            int64  `in:"path"          v:"required|min:1"           dc:"数据节点/集群 ID"`
	Addr          string `json:"addr"        v:"required|max-length:128"  dc:"待移除的成员地址（host:port）"`
	Role          string `json:"role"        v:"max-length:32"            dc:"可选：成员角色（reader / master / replica / sentinel）"`
	KeepContainer bool   `json:"keep_container"                           dc:"为 true 时跳过宿主机容器清理、仅删集群记录（默认 false：同步彻底删除托管容器与数据卷）"`
}

// RemoveMemberRes 移除单个成员结果响应。
type RemoveMemberRes struct {
	Ok      bool         `json:"ok"`
	Message string       `json:"message"`
	Node    DataNodeItem `json:"node"`
}

// SwitchRoleReq 在线切换 Redis Cluster 成员角色（0 槽主分片转从副本，或从副本提升为主分片）。
type SwitchRoleReq struct {
	g.Meta           `path:"/admin/data-nodes/{id}/switch-role" method:"post" tags:"数据池管理" summary:"在线切换Redis Cluster成员主从角色"`
	Id               int64  `in:"path"               v:"required|min:1"            dc:"数据节点/集群 ID"`
	Addr             string `json:"addr"             v:"required|max-length:128"   dc:"待切换角色的成员地址（host:port）"`
	TargetRole       string `json:"target_role"      v:"required|in:master,replica" dc:"目标角色（master / replica）"`
	TargetMasterAddr string `json:"target_master_addr" v:"max-length:128"          dc:"转为从副本时指定跟随的主分片地址（留空自动选副本最少的主分片）"`
}

// SwitchRoleRes 角色切换响应。
type SwitchRoleRes struct {
	Ok      bool         `json:"ok"`
	Message string       `json:"message"`
	Node    DataNodeItem `json:"node"`
}

// ProvisionNodeReq 通过在线 Docker 算力节点一键自动部署新建 PG 或 Redis 托管节点/集群。
type ProvisionNodeReq struct {
	g.Meta          `path:"/admin/data-nodes/provision" method:"post" tags:"数据池管理" summary:"在算力节点自动部署并纳管数据节点"`
	PoolSlug        string `json:"pool_slug"         v:"required|max-length:64"                          dc:"归属数据池标识"`
	Name            string `json:"name"              v:"required|length:1,64"                            dc:"节点显示名称"`
	Mode            string `json:"mode"              v:"in:,standalone,primary_replica,sentinel,cluster" dc:"初始部署形态"`
	AgentNodeUid    string `json:"agent_node_uid"    v:"required|max-length:64"                          dc:"目标 Docker 算力节点 UID"`
	Host            string `json:"host"              v:"max-length:128"                                  dc:"可选：对外可达宿主机 IP（留空自动从目标算力节点上报的多 IP 池优选）"`
	Port            int    `json:"port"              v:"required|min:1|max:65535"                        dc:"宿主机映射数据端口"`
	SentinelPort    int    `json:"sentinel_port"     v:"min:0|max:65535"                                 dc:"Redis 哨兵端口（仅 sentinel 模式，默认 26380）"`
	MasterName      string `json:"master_name"       v:"max-length:64"                                   dc:"Redis 哨兵 Master 名（默认 mymaster）"`
	Image           string `json:"image"             v:"max-length:200"                                  dc:"可选自定义镜像（默认 postgres:19-alpine / redis:8-alpine）"`
	DbName          string `json:"db_name"           v:"max-length:64"                                   dc:"PG 数据库名（默认 fndeck_apps）"`
	MaxConnections  int    `json:"max_connections"   v:"min:0|max:10000"                                 dc:"PG 最大连接数（默认 200）"`
	SharedBuffers   string `json:"shared_buffers"    v:"max-length:32"                                   dc:"PG shared_buffers（默认 128MB）"`
	MaxMemoryMb     int    `json:"max_memory_mb"     v:"min:0|max:131072"                                dc:"Redis 内存上限 MB（默认 512）"`
	MaxMemoryPolicy string `json:"max_memory_policy" v:"max-length:32"                                   dc:"Redis 淘汰策略（默认 allkeys-lru）"`
	AppendOnly      *bool  `json:"append_only"                                                           dc:"Redis 是否开启 AOF（默认 true）"`
}

// ProvisionNodeRes 算力节点自动部署响应。
type ProvisionNodeRes struct {
	Node    DataNodeItem `json:"node"`
	Message string       `json:"message"`
}

// ProvisionMemberReq 通过在线 Docker 算力节点一键自动扩容 PG 只读从库或 Redis 集群新成员。
type ProvisionMemberReq struct {
	g.Meta          `path:"/admin/data-nodes/{id}/provision-member" method:"post" tags:"数据池管理" summary:"在算力节点自动部署并并入集群成员"`
	Id              int64  `in:"path"                v:"required|min:1"             dc:"已有主节点/集群 ID"`
	AgentNodeUid    string `json:"agent_node_uid"    v:"required|max-length:64"     dc:"目标 Docker 算力节点 UID"`
	Host            string `json:"host"              v:"max-length:128"             dc:"可选：新成员对外可达宿主机 IP（留空自动从目标算力节点上报的多 IP 池优选）"`
	Port            int    `json:"port"              v:"required|min:1|max:65535"   dc:"宿主机映射数据端口"`
	SentinelPort    int    `json:"sentinel_port"     v:"min:0|max:65535"            dc:"Redis 哨兵端口（仅 sentinel 模式）"`
	Role            string `json:"role"              v:"in:,master,replica"         dc:"Redis Cluster 新成员角色（master / replica）"`
	Image           string `json:"image"             v:"max-length:200"             dc:"可选自定义镜像"`
	MaxMemoryMb     int    `json:"max_memory_mb"     v:"min:0|max:131072"           dc:"Redis 内存上限 MB"`
	MaxMemoryPolicy string `json:"max_memory_policy" v:"max-length:32"              dc:"Redis 淘汰策略"`
	AppendOnly      *bool  `json:"append_only"                                      dc:"Redis AOF 开关"`
	MemberName      string `json:"member_name"       v:"max-length:64"              dc:"可选容器名后缀"`
	PrimaryReplHost string `json:"primary_repl_host" v:"max-length:128"             dc:"可选：PG 主库复制直连内网 IP（留空沿用主库接入 IP）"`
}

// ProvisionMemberRes 算力节点自动扩容响应。
type ProvisionMemberRes struct {
	Ok      bool         `json:"ok"`
	Message string       `json:"message"`
	Node    DataNodeItem `json:"node"`
}

// UpdateManagedNodeReq 在线修改算力托管 PG/Redis 的运行参数与部署模式（保留数据卷原地热改或无损重建）。
type UpdateManagedNodeReq struct {
	g.Meta          `path:"/admin/data-nodes/{id}/update-managed" method:"post" tags:"数据池管理" summary:"在线修改托管数据节点参数与运行模式"`
	Id              int64  `in:"path"                v:"required|min:1"                                  dc:"数据节点/集群 ID"`
	TargetAddr      string `json:"target_addr"       v:"max-length:128"                                  dc:"可选：仅修改指定成员（留空修改主/全部托管成员）"`
	Mode            string `json:"mode"              v:"in:,standalone,primary_replica,sentinel,cluster" dc:"可选：切换部署模式（如 standalone ↔ sentinel ↔ cluster）"`
	Host            string `json:"host"              v:"max-length:128"                                  dc:"可选：修改宿主机对外可达 IP（仅单成员修改时生效）"`
	Port            int    `json:"port"              v:"min:0|max:65535"                                 dc:"可选：修改数据映射端口（仅单成员修改时生效）"`
	SentinelPort    int    `json:"sentinel_port"     v:"min:0|max:65535"                                 dc:"可选：修改或启用哨兵端口（默认 26380）"`
	MasterName      string `json:"master_name"       v:"max-length:64"                                   dc:"可选：哨兵 Master 名称"`
	Image           string `json:"image"             v:"max-length:200"                                  dc:"可选：更新容器镜像"`
	MaxConnections  int    `json:"max_connections"   v:"min:0|max:10000"                                 dc:"PG 最大连接数"`
	SharedBuffers   string `json:"shared_buffers"    v:"max-length:32"                                   dc:"PG shared_buffers"`
	MaxMemoryMb     int    `json:"max_memory_mb"     v:"min:0|max:131072"                                dc:"Redis 内存上限 MB"`
	MaxMemoryPolicy string `json:"max_memory_policy" v:"max-length:32"                                   dc:"Redis 内存淘汰策略"`
	AppendOnly      *bool  `json:"append_only"                                                           dc:"Redis AOF 开关"`
}

// UpdateManagedNodeRes 修改托管节点参数/模式响应。
type UpdateManagedNodeRes struct {
	Ok      bool         `json:"ok"`
	Message string       `json:"message"`
	Node    DataNodeItem `json:"node"`
}

// DataNodeAppMigrationItem 数据节点级平滑迁移任务摘要（用于同池/跨集群批量迁移进度追踪）。
type DataNodeAppMigrationItem struct {
	Id                int64  `json:"id"                   dc:"迁移任务 ID"`
	AppId             int64  `json:"app_id"               dc:"应用 ID"`
	WorkspaceSlug     string `json:"workspace_slug"       dc:"所属工作空间标识"`
	AppSlug           string `json:"app_slug"             dc:"应用标识"`
	SourcePgNodeId    int64  `json:"source_pg_node_id"    dc:"源 PG 节点 ID"`
	TargetPgNodeId    int64  `json:"target_pg_node_id"    dc:"目标 PG 节点 ID"`
	SourceRedisNodeId int64  `json:"source_redis_node_id" dc:"源 Redis 节点 ID"`
	TargetRedisNodeId int64  `json:"target_redis_node_id" dc:"目标 Redis 节点 ID"`
	MigratePg         bool   `json:"migrate_pg"           dc:"是否迁移 PG Schema"`
	MigrateRedis      bool   `json:"migrate_redis"        dc:"是否迁移 Redis KV"`
	Status            string `json:"status"               dc:"状态（running / succeeded / rolled_back / failed）"`
	Stage             string `json:"stage"                dc:"当前执行阶段"`
	Progress          int    `json:"progress"             dc:"进度百分比（0-100）"`
	RetryCount        int    `json:"retry_count"          dc:"已自动重试次数"`
	MaxRetries        int    `json:"max_retries"          dc:"单阶段最大重试次数"`
	ErrorMessage      string `json:"error_message"        dc:"失败或回退原因"`
	LogsText          string `json:"logs_text"            dc:"阶段执行日志"`
	StartedAt         string `json:"started_at"           dc:"开始时间"`
	FinishedAt        string `json:"finished_at"          dc:"结束时间"`
}

// DataNodeAppMigrationSkipped 批量迁移中被跳过的应用说明。
type DataNodeAppMigrationSkipped struct {
	AppId         int64  `json:"app_id"         dc:"应用 ID"`
	WorkspaceSlug string `json:"workspace_slug" dc:"所属空间标识"`
	AppSlug       string `json:"app_slug"       dc:"应用标识"`
	Reason        string `json:"reason"         dc:"跳过原因"`
}

// MigrateNodeAppsReq 将源数据节点/集群下的绑定应用平滑迁移至同引擎目标集群（支持同数据池跨集群升级如 PG16→PG19，也支持跨同引擎池）。
type MigrateNodeAppsReq struct {
	g.Meta       `path:"/admin/data-nodes/{id}/migrate-apps" method:"post" tags:"数据池管理" summary:"将数据集群下绑定应用平滑迁移至目标集群"`
	Id           int64   `in:"path"           v:"required|min:1" dc:"源数据节点/集群 ID"`
	TargetNodeId int64   `json:"target_node_id" v:"required|min:1" dc:"目标数据节点/集群 ID（必须同引擎且在线）"`
	AppIds       []int64 `json:"app_ids"                         dc:"可选：仅迁移指定应用 ID 列表（留空则迁移该集群全部绑定应用）"`
	DrainSource  *bool   `json:"drain_source"                    dc:"是否在迁移前自动将源集群切换为排空（draining）状态，默认 true"`
}

// MigrateNodeAppsRes 数据集群应用平滑迁移提交响应。
type MigrateNodeAppsRes struct {
	SourceNodeId   int64                         `json:"source_node_id"   dc:"源数据节点 ID"`
	TargetNodeId   int64                         `json:"target_node_id"   dc:"目标数据节点 ID"`
	SourceNodeName string                        `json:"source_node_name" dc:"源数据节点名称"`
	TargetNodeName string                        `json:"target_node_name" dc:"目标数据节点名称"`
	Drained        bool                          `json:"drained"          dc:"源节点当前是否已切换为排空状态"`
	Started        []DataNodeAppMigrationItem    `json:"started"          dc:"已排队启动的迁移任务列表"`
	Skipped        []DataNodeAppMigrationSkipped `json:"skipped"          dc:"跳过的应用列表"`
	Message        string                        `json:"message"          dc:"操作摘要"`
}

// ListNodeMigrationsReq 查询与指定数据节点/集群相关的近期应用平滑迁移任务进度。
type ListNodeMigrationsReq struct {
	g.Meta `path:"/admin/data-nodes/{id}/migrations" method:"get" tags:"数据池管理" summary:"查询数据集群近期应用迁移进度"`
	Id     int64 `in:"path"  v:"required|min:1"  dc:"数据节点/集群 ID"`
	Limit  int   `in:"query" v:"min:0|max:100"   dc:"返回条数上限（默认 30，最大 100）"`
}

// ListNodeMigrationsRes 数据集群近期应用迁移任务列表响应。
type ListNodeMigrationsRes struct {
	Items        []DataNodeAppMigrationItem `json:"items"         dc:"迁移任务列表"`
	RunningCount int                        `json:"running_count" dc:"当前运行中的任务数量"`
}
