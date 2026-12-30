package v1

import "github.com/gogf/gf/v2/frame/g"

// EdgeGatewayItem 边缘入口网关运行概览。
type EdgeGatewayItem struct {
	Id              int64          `json:"id"                dc:"边缘网关主键 ID"`
	GatewayUid      string         `json:"gateway_uid"       dc:"网关全局唯一标识（FNDECK_GATEWAY_UID）"`
	Name            string         `json:"name"              dc:"网关名称"`
	Region          string         `json:"region"            dc:"区域或分组标签"`
	PublicUrl       string         `json:"public_url"        dc:"面向公网的入口展示地址"`
	AgentWsUrl      string         `json:"agent_ws_url"      dc:"供算力节点 Agent 建连的数据隧道 WebSocket 地址"`
	PeerUrl         string         `json:"peer_url"          dc:"可选跨网关兜底转发地址"`
	Weight          int            `json:"weight"            dc:"调度权重（1~1000）"`
	MaxAgents       int            `json:"max_agents"        dc:"最大可接入 Agent 数（0 表示不限）"`
	Status          string         `json:"status"            dc:"运行状态（online / offline / draining / disabled）"`
	Draining        bool           `json:"draining"          dc:"是否处于排空维护状态"`
	ConnectedAgents int            `json:"connected_agents"  dc:"当前已连入该网关的 Agent 数"`
	ActiveConns     int            `json:"active_conns"      dc:"当前活跃公网连接数"`
	BlockedIpsCount int            `json:"blocked_ips_count" dc:"当前边缘生效的联防封禁 IP 数"`
	Version           string         `json:"version"             dc:"边缘网关程序版本号"`
	BuildCommit       string         `json:"build_commit"        dc:"边缘网关构建短提交号"`
	RunningImage      string         `json:"running_image"       dc:"边缘网关当前运行容器镜像"`
	SelfUpdateCapable bool           `json:"self_update_capable" dc:"是否具备在线自动更新能力"`
	SelfUpdateMethod  string         `json:"self_update_method"  dc:"自更新方式（docker / k3s / none）"`
	SelfUpdateHint    string         `json:"self_update_hint"    dc:"不支持自更新时的原因提示"`
	UpdateAvailable   bool           `json:"update_available"    dc:"是否存在新版本可更新"`
	UpdateStatus      string         `json:"update_status"       dc:"最近自更新状态（updating / succeeded / up_to_date / failed / unsupported）"`
	UpdateMessage     string         `json:"update_message"      dc:"最近自更新状态说明"`
	Arch              string         `json:"arch"                dc:"CPU 架构"`
	Metrics           map[string]any `json:"metrics,omitempty"   dc:"心跳上报的流量、排队队列与主机指标"`
	LastHeartbeatAt   string         `json:"last_heartbeat_at"   dc:"最近心跳时间"`
}

// ListReq 查看全部已纳管边缘入口网关请求（仅 super_admin）。
type ListReq struct {
	g.Meta `path:"/admin/gateways" method:"get" tags:"边缘网关" summary:"列出全部独立边缘入口网关"`
}

// ListRes 边缘网关列表响应。
type ListRes struct {
	HubVersion     string            `json:"hub_version"      dc:"当前 Hub 控制面版本号"`
	HubBuildCommit string            `json:"hub_build_commit" dc:"当前 Hub 控制面构建短提交号"`
	Gateways       []EdgeGatewayItem `json:"gateways"         dc:"边缘网关列表"`
}

// GatewayConnectedAgentItem 边缘网关当前直连的算力节点摘要。
type GatewayConnectedAgentItem struct {
	NodeId   int64  `json:"node_id"   dc:"算力节点主键 ID（未入库时为 0）"`
	NodeUid  string `json:"node_uid"  dc:"算力节点唯一标识"`
	Name     string `json:"name"      dc:"算力节点名称"`
	PoolSlug string `json:"pool_slug" dc:"归属节点池标识"`
	Region   string `json:"region"    dc:"所属地域"`
	Status   string `json:"status"    dc:"当前运行状态"`
	Arch     string `json:"arch"      dc:"CPU 架构"`
}

// DetailReq 查看单台边缘入口网关运行详情请求（仅 super_admin）。
type DetailReq struct {
	g.Meta `path:"/admin/gateways/{id}/detail" method:"get" tags:"边缘网关" summary:"查看边缘入口网关详情"`
	Id     int64 `in:"path" v:"required|min:1" dc:"边缘网关主键 ID"`
}

// DetailRes 单台边缘入口网关完整详情响应。
type DetailRes struct {
	HubVersion          string                      `json:"hub_version"            dc:"当前 Hub 控制面版本号"`
	HubBuildCommit      string                      `json:"hub_build_commit"       dc:"当前 Hub 控制面构建短提交号"`
	Gateway             EdgeGatewayItem             `json:"gateway"                dc:"边缘网关基础与运行状态信息"`
	TunnelAlive         bool                        `json:"tunnel_alive"           dc:"与 Hub 控制面长连接是否在线"`
	EffectiveAgentWsUrl string                      `json:"effective_agent_ws_url" dc:"当前生效的 Agent 数据隧道地址"`
	AgentWsSource       string                      `json:"agent_ws_source"        dc:"生效隧道地址来源（manual / reported / auto）"`
	EffectivePeerUrl    string                      `json:"effective_peer_url"     dc:"当前生效的跨网关转发地址"`
	ReportedPublicUrl   string                      `json:"reported_public_url"    dc:"网关容器自上报的公网入口地址"`
	HostIps             []string                    `json:"host_ips"               dc:"网关探测上报的宿主机多 IP 池"`
	PendingLogs         int64                       `json:"pending_logs"           dc:"边缘待上报访问日志队列条数"`
	DroppedLogs         int64                       `json:"dropped_logs"           dc:"边缘日志采样/过载丢弃条数"`
	ActiveLongConns     int64                       `json:"active_long_conns"      dc:"当前活跃长连接数（WebSocket / SSE）"`
	ConnectedAgents     []GatewayConnectedAgentItem `json:"connected_agents"       dc:"当前已连入该网关的算力节点列表"`
}

// CreateReq 注册新的独立边缘入口网关请求（仅 super_admin）。
type CreateReq struct {
	g.Meta     `path:"/admin/gateways" method:"post" tags:"边缘网关" summary:"创建边缘入口网关并签发接入令牌"`
	Name       string `json:"name"         v:"required|length:1,64" dc:"网关名称"`
	Region     string `json:"region"       v:"max-length:64"        dc:"可选：区域或分组标签"`
	PublicUrl  string `json:"public_url"   v:"max-length:255"       dc:"可选：公网入口展示地址（推荐直接配在网关容器编排 FNDECK_PUBLIC_URL 自动上报）"`
	AgentWsUrl string `json:"agent_ws_url" v:"max-length:255"       dc:"可选：手动覆盖 Agent 数据隧道地址；留空时自动采用网关编排上报或自动发现地址"`
	PeerUrl    string `json:"peer_url"     v:"max-length:255"       dc:"可选：手动覆盖跨网关兜底转发地址"`
	Weight     int    `json:"weight"       v:"min:0|max:1000"       dc:"调度权重（默认 100）"`
	MaxAgents  int    `json:"max_agents"   v:"min:0"                dc:"最大可接入 Agent 隧道数（0 表示不限）"`
}

// CreateRes 注册新边缘网关响应（仅本次返回明文接入令牌）。
type CreateRes struct {
	Gateway      EdgeGatewayItem `json:"gateway"       dc:"新建的边缘网关信息"`
	GatewayToken string          `json:"gateway_token" dc:"一次性明文接入令牌（FNDECK_GATEWAY_TOKEN）"`
	ConnectPath  string          `json:"connect_path"  dc:"Hub 边缘网关控制入口路径"`
}

// UpdateReq 更新边缘网关配置请求（仅 super_admin）。
type UpdateReq struct {
	g.Meta     `path:"/admin/gateways/{id}" method:"put" tags:"边缘网关" summary:"更新边缘网关配置"`
	Id         int64  `in:"path"           v:"required|min:1"       dc:"边缘网关主键 ID"`
	Name       string `json:"name"         v:"required|length:1,64" dc:"网关名称"`
	Region     string `json:"region"       v:"max-length:64"        dc:"区域或分组标签"`
	PublicUrl  string `json:"public_url"   v:"max-length:255"       dc:"可选：公网入口展示地址"`
	AgentWsUrl string `json:"agent_ws_url" v:"max-length:255"       dc:"可选：手动覆盖 Agent 数据隧道地址；留空时自动采用网关编排上报或自动发现地址"`
	PeerUrl    string `json:"peer_url"     v:"max-length:255"       dc:"可选：手动覆盖跨网关兜底转发地址"`
	Weight     int    `json:"weight"       v:"min:0|max:1000"       dc:"调度权重"`
	MaxAgents  int    `json:"max_agents"   v:"min:0"                dc:"最大可接入 Agent 隧道数"`
	Draining   *bool  `json:"draining"                              dc:"可选：是否排空维护"`
}

// UpdateRes 更新边缘网关配置响应。
type UpdateRes struct {
	Gateway EdgeGatewayItem `json:"gateway" dc:"更新后的边缘网关信息"`
}

// SetDrainingReq 一键切换边缘网关排空维护状态请求（仅 super_admin）。
type SetDrainingReq struct {
	g.Meta   `path:"/admin/gateways/{id}/drain" method:"post" tags:"边缘网关" summary:"切换边缘网关排空维护状态"`
	Id       int64 `in:"path" v:"required|min:1" dc:"边缘网关主键 ID"`
	Draining bool  `json:"draining" dc:"true 进入排空（/health 返回 503 且摘除 Agent 隧道），false 恢复服务"`
}

// SetDrainingRes 排空维护状态响应。
type SetDrainingRes struct {
	Gateway EdgeGatewayItem `json:"gateway" dc:"更新后的边缘网关信息"`
}

// ResetTokenReq 重置边缘网关接入令牌请求（仅 super_admin）。
type ResetTokenReq struct {
	g.Meta `path:"/admin/gateways/{id}/reset-token" method:"post" tags:"边缘网关" summary:"重置边缘网关接入令牌"`
	Id     int64 `in:"path" v:"required|min:1" dc:"边缘网关主键 ID"`
}

// ResetTokenRes 重置边缘网关接入令牌响应。
type ResetTokenRes struct {
	GatewayUid   string `json:"gateway_uid"   dc:"网关唯一标识"`
	GatewayToken string `json:"gateway_token" dc:"新签发的一次性明文接入令牌"`
	ConnectPath  string `json:"connect_path"  dc:"Hub 边缘网关控制入口路径"`
}

// DeleteReq 删除边缘网关请求（仅 super_admin）。
type DeleteReq struct {
	g.Meta `path:"/admin/gateways/{id}" method:"delete" tags:"边缘网关" summary:"删除边缘网关"`
	Id     int64 `in:"path" v:"required|min:1" dc:"边缘网关主键 ID"`
}

// DeleteRes 删除边缘网关响应。
type DeleteRes struct {
	Deleted bool `json:"deleted" dc:"是否已删除"`
}

// UpgradeReq 触发单台在线边缘网关自更新请求（仅 super_admin）。
type UpgradeReq struct {
	g.Meta       `path:"/admin/gateways/{id}/upgrade" method:"post" tags:"边缘网关" summary:"触发单台边缘网关在线更新"`
	Id           int64  `in:"path"           v:"required|min:1"  dc:"边缘网关主键 ID"`
	TargetImage  string `json:"target_image" v:"max-length:255"  dc:"可选：显式指定目标镜像（留空保留原镜像仓库前缀）"`
	ForceRestart bool   `json:"force_restart"                    dc:"即使镜像摘要一致也强制重建容器"`
}

// UpgradeRes 单台边缘网关自更新响应。
type UpgradeRes struct {
	Status      string `json:"status"       dc:"触发状态（updating / up_to_date / unsupported）"`
	Method      string `json:"method"       dc:"更新方式（docker / k3s / none）"`
	Message     string `json:"message"      dc:"状态说明"`
	TargetImage string `json:"target_image" dc:"实际拉取的目标镜像"`
}

// UpgradeAllReq 触发全部待更新在线边缘网关顺序滚动更新请求（仅 super_admin）。
type UpgradeAllReq struct {
	g.Meta       `path:"/admin/gateways/upgrade-all" method:"post" tags:"边缘网关" summary:"滚动更新全部待更新边缘网关"`
	ForceRestart bool `json:"force_restart" dc:"是否强制对全部在线具备自更新能力的网关执行拉取更新"`
}

// UpgradeAllRes 批量边缘网关滚动更新响应。
type UpgradeAllRes struct {
	Started     bool     `json:"started"      dc:"是否已启动后台顺序滚动更新"`
	Total       int      `json:"total"        dc:"本批计划更新网关总数"`
	GatewayUids []string `json:"gateway_uids" dc:"本批待更新网关 UID 列表"`
	Skipped     int      `json:"skipped"      dc:"跳过数量（离线/已是最新/未挂载docker.sock）"`
	Message     string   `json:"message"      dc:"执行说明"`
}
