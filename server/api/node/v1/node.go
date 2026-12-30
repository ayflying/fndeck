package v1

import "github.com/gogf/gf/v2/frame/g"

// NodePoolItem 节点池摘要信息。
type NodePoolItem struct {
	Id                 int64   `json:"id"                    dc:"节点池主键 ID"`
	Slug               string  `json:"slug"                  dc:"节点池唯一标识"`
	Name               string  `json:"name"                  dc:"节点池显示名称"`
	DriverType         string  `json:"driver_type"           dc:"底层驱动类型（k3s-knative / docker）"`
	Visibility         string  `json:"visibility"            dc:"可见策略（public / whitelist / admin_only）"`
	AllowedWorkspaces  []int64 `json:"allowed_workspaces"    dc:"白名单空间 ID 列表"`
	DefaultPgPoolId    int64   `json:"default_pg_pool_id"    dc:"默认关联的 PG 数据池 ID（0 跟随平台默认）"`
	DefaultRedisPoolId int64   `json:"default_redis_pool_id" dc:"默认关联的 Redis 数据池 ID（0 跟随平台默认）"`
	OnlineNodes        int     `json:"online_nodes"          dc:"当前在线节点数"`
	TotalNodes         int     `json:"total_nodes"           dc:"节点总数"`
}

// NodeItem 节点运行概览信息。
type NodeItem struct {
	Id               int64   `json:"id"                 dc:"节点主键 ID"`
	NodeUid          string  `json:"node_uid"           dc:"节点全局唯一标识"`
	PoolId           int64   `json:"pool_id"            dc:"归属节点池 ID"`
	PoolSlug         string  `json:"pool_slug"          dc:"归属节点池标识"`
	Name             string  `json:"name"               dc:"节点名称"`
	Region           string  `json:"region"             dc:"所属地域/机房分组（如 cn-east / hk，用于同区网关亲和调度）"`
	DriverType       string  `json:"driver_type"        dc:"驱动类型"`
	DirectIngressUrl string  `json:"direct_ingress_url" dc:"可选直连入口地址"`
	Status           string  `json:"status"             dc:"在线状态（online / offline / draining）"`
	Draining         bool    `json:"draining"           dc:"是否处于排空维护态（停止调度新应用并摘除边缘入口流量）"`
	TunnelAlive      bool    `json:"tunnel_alive"       dc:"当前 Hub 加密隧道是否在线"`
	Arch             string  `json:"arch"               dc:"CPU 架构"`
	ClientIp         string   `json:"client_ip"          dc:"在线隧道来源 IP"`
	HostIps          []string `json:"host_ips,omitempty" dc:"节点上报的候选可达 IP 列表"`
	CpuPercent        float64  `json:"cpu_percent"         dc:"最近上报 CPU 使用率（-1 表示无数据）"`
	MemPercent        float64  `json:"mem_percent"         dc:"最近上报内存使用率（-1 表示无数据）"`
	DiskPercent       float64  `json:"disk_percent"        dc:"最近上报磁盘使用率（-1 表示无数据）"`
	LastHeartbeatAt   string   `json:"last_heartbeat_at"   dc:"最近心跳时间"`
	AgentVersion      string   `json:"agent_version"       dc:"Agent 当前运行版本号"`
	BuildCommit       string   `json:"build_commit"        dc:"Agent 构建短提交号"`
	RunningImage      string   `json:"running_image"       dc:"Agent 当前运行容器镜像"`
	SelfUpdateCapable bool     `json:"self_update_capable" dc:"是否具备在线自动更新能力"`
	SelfUpdateMethod  string   `json:"self_update_method"  dc:"自更新方式（docker / k3s / none）"`
	SelfUpdateHint    string   `json:"self_update_hint"    dc:"不支持自更新时的原因提示"`
	UpdateAvailable   bool     `json:"update_available"    dc:"是否存在新版本可更新"`
	UpdateStatus      string   `json:"update_status"       dc:"最近自更新状态（updating / succeeded / up_to_date / failed / unsupported）"`
	UpdateMessage     string   `json:"update_message"      dc:"最近自更新状态说明"`
}

// UpsertPoolReq 创建或更新节点池请求（仅 super_admin）。
type UpsertPoolReq struct {
	g.Meta             `path:"/admin/node-pools" method:"post" tags:"节点管理" summary:"创建或更新节点池"`
	Id                 int64   `json:"id"                                                                                dc:"可选：编辑已有节点池时传入主键 ID（支持原地修改 slug 而不新增）"`
	Slug               string  `json:"slug"                  v:"required|length:2,32|regex:^[a-z0-9][a-z0-9-]*[a-z0-9]$" dc:"节点池短名"`
	Name               string  `json:"name"                  v:"required|length:1,64"                                    dc:"节点池名称"`
	DriverType         string  `json:"driver_type"           v:"required|in:k3s-knative,docker"                          dc:"驱动类型"`
	Visibility         string  `json:"visibility"            v:"required|in:public,whitelist,admin_only"                 dc:"可见范围"`
	AllowedWorkspaces  []int64 `json:"allowed_workspaces"                                                                dc:"白名单空间 ID 列表"`
	DefaultLimitsJson  string  `json:"default_limits_json"                                                               dc:"默认资源上限 JSON"`
	DefaultPgPoolId    int64   `json:"default_pg_pool_id"                                                                dc:"可选：默认亲和 PG 数据池 ID"`
	DefaultRedisPoolId int64   `json:"default_redis_pool_id"                                                             dc:"可选：默认亲和 Redis 数据池 ID"`
}

// UpsertPoolRes 创建或更新节点池响应。
type UpsertPoolRes struct {
	Pool NodePoolItem `json:"pool" dc:"节点池信息"`
}

// DeletePoolReq 删除空计算节点池请求（仅 super_admin，池下仍有节点或应用时拒绝）。
type DeletePoolReq struct {
	g.Meta `path:"/admin/node-pools/{id}" method:"delete" tags:"节点管理" summary:"删除空计算节点池"`
	Id     int64 `in:"path" v:"required|min:1" dc:"节点池主键 ID"`
}

// DeletePoolRes 删除计算节点池响应。
type DeletePoolRes struct {
	Deleted bool `json:"deleted"`
}

// IssueBootstrapTokenReq 签发 Agent 接入令牌请求（仅 super_admin）。
type IssueBootstrapTokenReq struct {
	g.Meta           `path:"/admin/nodes/bootstrap-token" method:"post" tags:"节点管理" summary:"签发 Agent 接入令牌"`
	PoolSlug         string `json:"pool_slug"          v:"required|max-length:64"    dc:"目标节点池 slug"`
	NodeName         string `json:"node_name"          v:"required|length:1,64"      dc:"节点名称"`
	Region           string `json:"region"             v:"max-length:64"             dc:"可选：所属地域/机房分组（如 cn-east / hk，用于与同区边缘网关亲和调度）"`
	Arch             string `json:"arch"               v:"in:,amd64,arm64"           dc:"可选：预设 CPU 架构（amd64 / arm64）"`
	DirectIngressUrl string `json:"direct_ingress_url" v:"max-length:255"            dc:"可选：K3s 直连入口地址"`
}

// IssueBootstrapTokenRes 签发 Agent 接入令牌响应。
type IssueBootstrapTokenRes struct {
	NodeUid     string `json:"node_uid"        dc:"节点全局唯一标识（FNDECK_NODE_UID）"`
	AgentToken  string `json:"agent_token"     dc:"Agent 认证令牌（用于启动 Agent）"`
	DriverType  string `json:"driver_type"     dc:"目标驱动类型"`
	ConnectPath string `json:"connect_path"    dc:"Hub WebSocket 接入路径"`
	Regenerated bool   `json:"regenerated"     dc:"本次是否重新生成了新令牌"`
}

// UpdateNodeReq 修改计算节点配置请求（仅 super_admin）。
type UpdateNodeReq struct {
	g.Meta           `path:"/admin/nodes/{id}" method:"put" tags:"节点管理" summary:"修改计算节点配置"`
	Id               int64  `in:"path"                v:"required|min:1"         dc:"节点主键 ID"`
	PoolSlug         string `json:"pool_slug"         v:"max-length:64"          dc:"可选：调整归属节点池 slug"`
	NodeName         string `json:"node_name"         v:"required|length:1,64"   dc:"节点名称"`
	Region           string `json:"region"            v:"max-length:64"          dc:"可选：所属地域/机房分组（如 cn-east / hk，用于同区亲和调度）"`
	Arch             string `json:"arch"              v:"in:,amd64,arm64"        dc:"可选：CPU 架构（amd64 / arm64）"`
	DirectIngressUrl string `json:"direct_ingress_url" v:"max-length:255"        dc:"可选：直连入口地址（留空表示走加密隧道）"`
}

// UpdateNodeRes 修改计算节点配置响应。
type UpdateNodeRes struct {
	Node NodeItem `json:"node" dc:"更新后的节点信息"`
}

// GetBootstrapTokenReq 再次查看尚未接入节点的连接令牌请求（仅 super_admin）。
type GetBootstrapTokenReq struct {
	g.Meta     `path:"/admin/nodes/{id}/bootstrap-token" method:"post" tags:"节点管理" summary:"查看或重置未接入节点令牌"`
	Id         int64 `in:"path"         v:"required|min:1" dc:"节点主键 ID"`
	Regenerate bool  `json:"regenerate"                    dc:"是否主动重新签发新令牌（使旧令牌失效）"`
}

// GetBootstrapTokenRes 再次查看尚未接入节点的连接令牌响应。
type GetBootstrapTokenRes struct {
	NodeUid     string `json:"node_uid"        dc:"节点全局唯一标识（FNDECK_NODE_UID）"`
	AgentToken  string `json:"agent_token"     dc:"Agent 认证令牌（仅首次成功连接前可查看）"`
	DriverType  string `json:"driver_type"     dc:"目标驱动类型"`
	ConnectPath string `json:"connect_path"    dc:"Hub WebSocket 接入路径"`
	Regenerated bool   `json:"regenerated"     dc:"本次是否自动或手动重新生成了新令牌"`
}

// ListReq 查看当前空间有权调度的节点池与在线节点概览。
type ListReq struct {
	g.Meta        `path:"/nodes" method:"get" tags:"节点管理" summary:"列出可用节点池与节点状态"`
	WorkspaceSlug string `in:"query" json:"workspace" dc:"可选：按指定工作空间过滤可见节点池"`
}

// ListRes 节点池与节点列表响应。
type ListRes struct {
	HubVersion     string         `json:"hub_version"      dc:"当前 Hub 控制面版本号"`
	HubBuildCommit string         `json:"hub_build_commit" dc:"当前 Hub 控制面构建短提交号"`
	Pools          []NodePoolItem `json:"pools"            dc:"可用节点池列表"`
	Nodes          []NodeItem     `json:"nodes"            dc:"在线与已接入节点列表"`
}

// DeleteNodeReq 超管移除离线或废弃计算节点。
type DeleteNodeReq struct {
	g.Meta `path:"/admin/nodes/{id}" method:"delete" tags:"节点管理" summary:"移除计算节点"`
	Id     int64 `in:"path" v:"required|min:1" dc:"节点主键 ID"`
}

// DeleteNodeRes 移除计算节点响应。
type DeleteNodeRes struct {
	Deleted bool `json:"deleted"`
}

// NodeMetricPoint 算力节点单分钟历史资源采样点。
type NodeMetricPoint struct {
	Time    int64              `json:"time"    dc:"采样时间戳（秒）"`
	Metrics map[string]float64 `json:"metrics" dc:"资源指标快照（cpu_percent/mem_percent/disk_percent 等）"`
}

// NodeHostedAppItem 运行在当前算力节点/同池的应用摘要。
type NodeHostedAppItem struct {
	AppId         int64  `json:"app_id"         dc:"应用 ID"`
	WorkspaceSlug string `json:"workspace_slug" dc:"所属空间标识"`
	AppSlug       string `json:"app_slug"       dc:"应用标识"`
	Mode          string `json:"mode"           dc:"运行轨道（code / image）"`
	Status        string `json:"status"         dc:"应用状态"`
	HostedOnNode  bool   `json:"hosted_on_node" dc:"是否已确认由当前算力节点承载"`
	Replicas      int    `json:"replicas"       dc:"当前活跃副本数"`
}

// DetailNodeReq 获取单台算力节点的实时指标、历史趋势与托管应用详情。
type DetailNodeReq struct {
	g.Meta  `path:"/nodes/{id}/detail" method:"get" tags:"节点管理" summary:"查看算力节点详情与实时资源指标"`
	Id      int64 `in:"path"  v:"required|min:1"       dc:"计算节点 ID"`
	Minutes int   `in:"query" v:"min:0|max:1440"       dc:"历史趋势窗口分钟数（默认 60，最大 1440）"`
}

// DetailNodeRes 算力节点详情响应。
type DetailNodeRes struct {
	HubVersion     string              `json:"hub_version"      dc:"当前 Hub 控制面版本号"`
	HubBuildCommit string              `json:"hub_build_commit" dc:"当前 Hub 控制面构建短提交号"`
	Node           NodeItem            `json:"node"             dc:"节点基本信息"`
	Pool           NodePoolItem        `json:"pool"             dc:"所属计算池信息"`
	Metrics        map[string]float64  `json:"metrics"          dc:"最新一次完整宿主机心跳指标"`
	History        []NodeMetricPoint   `json:"history"          dc:"时间窗口内资源历史趋势点"`
	HostedApps     []NodeHostedAppItem `json:"hosted_apps"      dc:"所属池与当前节点托管的应用列表"`
	TunnelAlive    bool                `json:"tunnel_alive"     dc:"当前 Hub 隧道会话是否在线"`
}

// UpgradeNodeReq 触发单台在线算力节点 Agent 自更新请求（仅 super_admin）。
type UpgradeNodeReq struct {
	g.Meta       `path:"/admin/nodes/{id}/upgrade" method:"post" tags:"节点管理" summary:"触发单台算力节点 Agent 在线更新"`
	Id           int64  `in:"path"           v:"required|min:1"  dc:"节点主键 ID"`
	TargetImage  string `json:"target_image" v:"max-length:255"  dc:"可选：显式指定目标镜像（留空保留节点原镜像仓库前缀）"`
	ForceRestart bool   `json:"force_restart"                    dc:"即使本地镜像摘要一致也强制重建容器"`
}

// UpgradeNodeRes 单台算力节点自更新响应。
type UpgradeNodeRes struct {
	Status      string `json:"status"       dc:"触发状态（updating / up_to_date / unsupported）"`
	Method      string `json:"method"       dc:"更新方式（docker / k3s / none）"`
	Message     string `json:"message"      dc:"状态说明"`
	TargetImage string `json:"target_image" dc:"实际拉取的目标镜像"`
}

// UpgradeAllNodesReq 触发全部待更新在线算力节点金丝雀顺序滚动更新请求（仅 super_admin）。
type UpgradeAllNodesReq struct {
	g.Meta       `path:"/admin/nodes/upgrade-all" method:"post" tags:"节点管理" summary:"金丝雀滚动更新全部待更新算力节点"`
	ForceRestart bool `json:"force_restart" dc:"是否强制对全部在线具备自更新能力的节点执行拉取更新"`
}

// UpgradeAllNodesRes 批量金丝雀滚动更新启动响应。
type UpgradeAllNodesRes struct {
	Started   bool     `json:"started"    dc:"是否已启动后台顺序滚动更新"`
	Total     int      `json:"total"      dc:"本批计划更新节点总数"`
	NodeUids  []string `json:"node_uids"  dc:"本批待更新节点 UID 列表"`
	Skipped   int      `json:"skipped"    dc:"跳过数量（离线/已是最新/不支持自更新）"`
	Message   string   `json:"message"    dc:"执行说明"`
}

// AutoUpdateConfigView 算力节点与边缘网关自动更新策略配置。
type AutoUpdateConfigView struct {
	AutoUpdateAgent            bool   `json:"auto_update_agent"              dc:"是否开启算力节点 Agent 自动更新"`
	AutoUpdateGateway          bool   `json:"auto_update_gateway"            dc:"是否开启边缘网关自动更新"`
	CheckIntervalMin           int    `json:"check_interval_min"             dc:"自动巡检间隔（分钟，范围 2~1440）"`
	CanaryWaitSec              int    `json:"canary_wait_sec"                dc:"金丝雀单台确认重连等待上限（秒，范围 20~300）"`
	LongConnDrainTimeoutSec    int    `json:"long_conn_drain_timeout_sec"    dc:"活跃长连接排空等待上限（秒，默认 60，范围 0~300）"`
	GatewayPreDrainSec         int    `json:"gateway_pre_drain_sec"          dc:"边缘网关排空摘流缓冲等待（秒，默认 10，范围 2~60）"`
	MaintenanceWindow          string `json:"maintenance_window"             dc:"可选自动更新维护时间窗（HH:MM-HH:MM，留空表示全天允许）"`
	DeferSingleReplicaWhenBusy bool   `json:"defer_single_replica_when_busy" dc:"单副本组件（单节点池/单台网关）有活跃长连接时延后自动更新"`
	AgentImageOverride         string `json:"agent_image_override"           dc:"可选：全局覆盖 Agent 目标镜像（留空保留各节点原镜像源）"`
	GatewayImageOverride       string `json:"gateway_image_override"         dc:"可选：全局覆盖边缘网关目标镜像（留空保留各网关原镜像源）"`
}

// GetAutoUpdateConfigReq 查询算力节点与边缘网关自动更新策略及当前滚动进度（仅 super_admin）。
type GetAutoUpdateConfigReq struct {
	g.Meta `path:"/admin/auto-update/config" method:"get" tags:"节点管理" summary:"查询节点与网关自动更新配置"`
}

// HubInstanceItem 集群内单个 Hub 副本的运行态与在线观测摘要。
type HubInstanceItem struct {
	Id                string   `json:"id"                 dc:"Hub 实例唯一标识（集群模式为 FNDECK_HUB_PEER_URL）"`
	Hostname          string   `json:"hostname"           dc:"显示主机名（管理员可自定义编辑，留空回退系统主机名）"`
	SystemHostname    string   `json:"system_hostname"    dc:"容器或宿主机原始系统主机名"`
	Region            string   `json:"region"             dc:"所属地域/机房标签"`
	Note              string   `json:"note"               dc:"节点备注说明"`
	PeerUrl           string   `json:"peer_url"           dc:"Hub 副本间主通讯地址"`
	PeerUrls          []string `json:"peer_urls"          dc:"Hub 副本对外可达的全部候选通讯地址池（局域网/组网/显式配置）"`
	Role              string   `json:"role"               dc:"Hub 运行角色（all / control）"`
	Version           string   `json:"version"            dc:"运行版本号"`
	Commit            string   `json:"commit"             dc:"构建短提交号"`
	UpdateAvailable   bool     `json:"update_available"   dc:"是否落后于集群最新版本"`
	Status            string   `json:"status"             dc:"标准运行状态（online / draining / offline）"`
	Online            bool     `json:"online"             dc:"是否在线"`
	Draining          bool     `json:"draining"           dc:"是否处于排空停机态"`
	IsCurrent         bool     `json:"is_current"         dc:"是否为当前响应本次请求的 Hub 副本"`
	ConnectedAgents   int      `json:"connected_agents"   dc:"本副本当前直连的在线算力节点 Agent 数"`
	ConnectedGateways int      `json:"connected_gateways" dc:"本副本当前直连的在线边缘网关数"`
	StartedAt         string   `json:"started_at"         dc:"进程启动时间（RFC3339）"`
	UpdatedAt         string   `json:"updated_at"         dc:"最近一次集群心跳上报时间（RFC3339）"`
}

// GetAutoUpdateConfigRes 查询自动更新策略响应。
type GetAutoUpdateConfigRes struct {
	HubVersion            string               `json:"hub_version"             dc:"当前 Hub 版本号"`
	HubBuildCommit        string               `json:"hub_build_commit"        dc:"当前 Hub 构建短提交号"`
	HubLatestVersion      string               `json:"hub_latest_version"      dc:"集群内观测到的最新 Hub 版本号"`
	HubLatestCommit       string               `json:"hub_latest_commit"       dc:"集群内观测到的最新 Hub 构建短提交号"`
	HubClusterMode        bool                 `json:"hub_cluster_mode"        dc:"当前是否处于多 Hub 集群模式"`
	HubClusterReady       bool                 `json:"hub_cluster_ready"       dc:"多 Hub 版本共识门禁是否已就绪"`
	HubOnlineCount        int                  `json:"hub_online_count"        dc:"当前在线 Hub 副本数"`
	HubExpectedCount      int                  `json:"hub_expected_count"      dc:"集群预期 Hub 副本数"`
	HubClusterMessage     string               `json:"hub_cluster_message"     dc:"Hub 版本共识状态说明"`
	HubInstances          []HubInstanceItem    `json:"hub_instances"           dc:"集群内全部已登记 Hub 实例（含在线、排空与近期离线节点）"`
	Config                AutoUpdateConfigView `json:"config"                  dc:"当前生效的自动更新策略"`
	AgentRolloutRunning   bool                 `json:"agent_rollout_running"   dc:"当前是否有 Agent 批量滚动更新任务运行中"`
	GatewayRolloutRunning bool                 `json:"gateway_rollout_running" dc:"当前是否有边缘网关批量滚动更新任务运行中"`
}

// HubConnectedAgentItem 直连在指定 Hub 副本上的算力节点摘要。
type HubConnectedAgentItem struct {
	NodeId   int64  `json:"node_id"   dc:"算力节点主键 ID"`
	NodeUid  string `json:"node_uid"  dc:"算力节点 UID"`
	Name     string `json:"name"      dc:"算力节点名称"`
	PoolSlug string `json:"pool_slug" dc:"归属节点池标识"`
	Region   string `json:"region"    dc:"所属地域"`
	Status   string `json:"status"    dc:"运行状态"`
	Arch     string `json:"arch"      dc:"CPU 架构"`
}

// HubConnectedGatewayItem 直连在指定 Hub 副本上的边缘网关摘要。
type HubConnectedGatewayItem struct {
	GatewayId  int64  `json:"gateway_id"  dc:"边缘网关主键 ID"`
	GatewayUid string `json:"gateway_uid" dc:"边缘网关 UID"`
	Name       string `json:"name"        dc:"边缘网关名称"`
	Region     string `json:"region"      dc:"所属区域"`
	Status     string `json:"status"      dc:"运行状态"`
	Version    string `json:"version"     dc:"程序版本号"`
}

// GetHubDetailReq 查看单个 Hub 控制面节点详情请求（仅 super_admin）。
type GetHubDetailReq struct {
	g.Meta `path:"/admin/hubs/detail" method:"get" tags:"节点管理" summary:"查看 Hub 控制面节点详情"`
	Id     string `in:"query" v:"required" dc:"Hub 实例唯一标识"`
}

// GetHubDetailRes 单个 Hub 控制面节点详情响应。
type GetHubDetailRes struct {
	HubVersion        string                    `json:"hub_version"         dc:"当前响应 Hub 版本号"`
	HubBuildCommit    string                    `json:"hub_build_commit"    dc:"当前响应 Hub 构建短提交号"`
	HubLatestVersion  string                    `json:"hub_latest_version"  dc:"集群最新 Hub 版本号"`
	HubLatestCommit   string                    `json:"hub_latest_commit"   dc:"集群最新 Hub 构建短提交号"`
	HubClusterMode    bool                      `json:"hub_cluster_mode"    dc:"是否处于多 Hub 集群模式"`
	HubClusterReady   bool                      `json:"hub_cluster_ready"   dc:"多 Hub 版本共识是否就绪"`
	HubClusterMessage string                    `json:"hub_cluster_message" dc:"多 Hub 共识状态说明"`
	Hub               HubInstanceItem           `json:"hub"                 dc:"Hub 实例完整信息"`
	ConnectedAgents   []HubConnectedAgentItem   `json:"connected_agents"    dc:"直连在该 Hub 上的算力节点列表"`
	ConnectedGateways []HubConnectedGatewayItem `json:"connected_gateways"  dc:"直连在该 Hub 上的边缘网关列表"`
}

// UpdateHubReq 编辑 Hub 控制面节点展示信息（主机名、地域、备注，仅 super_admin）。
type UpdateHubReq struct {
	g.Meta   `path:"/admin/hubs/update" method:"put" tags:"节点管理" summary:"编辑 Hub 控制面节点信息"`
	Id       string `json:"id"       v:"required|max-length:255" dc:"Hub 实例唯一标识"`
	Hostname string `json:"hostname" v:"max-length:128"          dc:"自定义显示主机名（留空恢复系统默认主机名）"`
	Region   string `json:"region"   v:"max-length:64"           dc:"所属地域/机房标签"`
	Note     string `json:"note"     v:"max-length:255"          dc:"节点备注说明"`
}

// UpdateHubRes 编辑 Hub 控制面节点信息响应。
type UpdateHubRes struct {
	Hub HubInstanceItem `json:"hub" dc:"更新后的 Hub 节点信息"`
}

// DrainHubReq 切换 Hub 控制面节点排空维护状态请求（仅 super_admin）。
type DrainHubReq struct {
	g.Meta   `path:"/admin/hubs/drain" method:"post" tags:"节点管理" summary:"切换 Hub 控制面节点排空维护状态"`
	Id       string `json:"id"       v:"required|max-length:255" dc:"Hub 实例唯一标识"`
	Draining bool   `json:"draining"                             dc:"true=开启排空维护（/health 返回 503），false=恢复正常服务"`
}

// DrainHubRes 切换 Hub 排空维护状态响应。
type DrainHubRes struct {
	Hub     HubInstanceItem `json:"hub"     dc:"更新后的 Hub 节点信息"`
	Message string          `json:"message" dc:"操作结果说明"`
}

// DeleteHubReq 删除离线或已下线的 Hub 控制面节点记录请求（仅 super_admin）。
type DeleteHubReq struct {
	g.Meta `path:"/admin/hubs" method:"delete" tags:"节点管理" summary:"删除已下线的 Hub 控制面节点记录"`
	Id     string `in:"query" v:"required|max-length:255" dc:"Hub 实例唯一标识"`
}

// DeleteHubRes 删除 Hub 节点记录响应。
type DeleteHubRes struct {
	Deleted bool   `json:"deleted" dc:"是否已删除"`
	Message string `json:"message" dc:"删除结果说明"`
}

// SaveAutoUpdateConfigReq 保存并热生效算力节点与边缘网关自动更新策略（仅 super_admin）。
type SaveAutoUpdateConfigReq struct {
	g.Meta                     `path:"/admin/auto-update/config" method:"put" tags:"节点管理" summary:"保存节点与网关自动更新配置"`
	AutoUpdateAgent            bool   `json:"auto_update_agent"                                 dc:"是否开启算力节点 Agent 自动更新"`
	AutoUpdateGateway          bool   `json:"auto_update_gateway"                               dc:"是否开启边缘网关自动更新"`
	CheckIntervalMin           int    `json:"check_interval_min"             v:"min:0|max:1440" dc:"巡检间隔（分钟，默认 10）"`
	CanaryWaitSec              int    `json:"canary_wait_sec"                v:"min:0|max:300"  dc:"金丝雀单台等待上限（秒，默认 90）"`
	LongConnDrainTimeoutSec    int    `json:"long_conn_drain_timeout_sec"    v:"min:0|max:300"  dc:"活跃长连接排空等待上限（秒，默认 60）"`
	GatewayPreDrainSec         int    `json:"gateway_pre_drain_sec"          v:"min:0|max:60"   dc:"边缘网关排空摘流等待（秒，默认 10）"`
	MaintenanceWindow          string `json:"maintenance_window"             v:"max-length:32"  dc:"可选自动更新维护时间窗（HH:MM-HH:MM，留空表示全天）"`
	DeferSingleReplicaWhenBusy *bool  `json:"defer_single_replica_when_busy"                    dc:"单副本组件有活跃长连接时是否延后自动更新（默认 true）"`
	AgentImageOverride         string `json:"agent_image_override"           v:"max-length:255" dc:"可选：全局覆盖 Agent 目标镜像"`
	GatewayImageOverride       string `json:"gateway_image_override"         v:"max-length:255" dc:"可选：全局覆盖边缘网关目标镜像"`
}

// SaveAutoUpdateConfigRes 保存自动更新策略响应。
type SaveAutoUpdateConfigRes struct {
	Config AutoUpdateConfigView `json:"config" dc:"已热生效的自动更新策略"`
}

// NodeEvictAppResult 算力节点排空驱逐时的单个应用处理结果。
type NodeEvictAppResult struct {
	AppId          int64  `json:"app_id"           dc:"应用 ID"`
	WorkspaceSlug  string `json:"workspace_slug"   dc:"所属工作空间标识"`
	AppSlug        string `json:"app_slug"         dc:"应用标识"`
	Action         string `json:"action"           dc:"处理动作（moved / removed_replica / reassigned / skipped / failed）"`
	TargetNodeName string `json:"target_node_name" dc:"承接目标算力节点名称（若有）"`
	Message        string `json:"message"          dc:"处理说明"`
}

// DrainNodeReq 开启/取消算力节点排空维护并可选一键平滑驱逐应用请求（仅 super_admin）。
type DrainNodeReq struct {
	g.Meta       `path:"/admin/nodes/{id}/drain" method:"post" tags:"节点管理" summary:"开启/取消算力节点排空维护并可选平滑驱逐应用"`
	Id           int64 `in:"path"           v:"required|min:1" dc:"算力节点主键 ID"`
	Draining     bool  `json:"draining"                        dc:"true=开启排空维护，false=取消排空恢复在线调度"`
	EvictApps    bool  `json:"evict_apps"                      dc:"仅 draining=true 生效：是否将本节点上的应用零停机平滑驱逐至同池其他在线节点"`
	TargetNodeId int64 `json:"target_node_id"                  dc:"可选：显式指定同池目标在线算力节点 ID（0 表示自动按负载均衡选择）"`
}

// DrainNodeRes 算力节点排空与驱逐响应。
type DrainNodeRes struct {
	Node         NodeItem             `json:"node"          dc:"更新后的算力节点信息"`
	EvictedCount int                  `json:"evicted_count" dc:"成功驱逐/摘除的应用数量"`
	SkippedCount int                  `json:"skipped_count" dc:"跳过的应用数量"`
	FailedCount  int                  `json:"failed_count"  dc:"驱逐失败的应用数量（失败应用保持原位不中断）"`
	Items        []NodeEvictAppResult `json:"items"         dc:"逐应用驱逐明细"`
	Message      string               `json:"message"       dc:"中文操作结果摘要"`
}

// IssueHubJoinTokenReq 签发新 Hub 副本一次性集群加入令牌请求（仅 super_admin）。
type IssueHubJoinTokenReq struct {
	g.Meta            `path:"/admin/hubs/join-token" method:"post" tags:"节点管理" summary:"签发新 Hub 副本一次性集群加入令牌"`
	TtlSec            int    `json:"ttl_sec"             v:"min:0|max:3600" dc:"令牌有效期（秒，默认 600，范围 60~3600）"`
	PgHostOverride    string `json:"pg_host_override"    v:"max-length:255" dc:"可选：覆盖共享 PostgreSQL 对外主机:端口（逗号分隔）"`
	RedisHostOverride string `json:"redis_host_override" v:"max-length:255" dc:"可选：覆盖共享 Redis 对外主机:端口（逗号分隔）"`
}

// IssueHubJoinTokenRes 签发新 Hub 副本一次性集群加入令牌响应。
type IssueHubJoinTokenRes struct {
	JoinToken        string   `json:"join_token"        dc:"一次性 Hub 入群令牌（fnh_ 前缀，仅展示一次、用完即焚）"`
	ExpiresAt        string   `json:"expires_at"        dc:"令牌过期时间（RFC3339）"`
	TtlSec           int      `json:"ttl_sec"           dc:"令牌有效秒数"`
	BootstrapHubs    []string `json:"bootstrap_hubs"    dc:"当前集群可供新 Hub 引导连接的在线 Hub 地址池"`
	ExpectedReplicas int      `json:"expected_replicas" dc:"加入新副本后建议的集群预期副本数"`
}
