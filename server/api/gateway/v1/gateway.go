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
	Version         string         `json:"version"           dc:"边缘网关程序版本号"`
	Arch            string         `json:"arch"              dc:"CPU 架构"`
	Metrics         map[string]any `json:"metrics,omitempty" dc:"心跳上报的流量、排队队列与主机指标"`
	LastHeartbeatAt string         `json:"last_heartbeat_at" dc:"最近心跳时间"`
}

// ListReq 查看全部已纳管边缘入口网关请求（仅 super_admin）。
type ListReq struct {
	g.Meta `path:"/admin/gateways" method:"get" tags:"边缘网关" summary:"列出全部独立边缘入口网关"`
}

// ListRes 边缘网关列表响应。
type ListRes struct {
	Gateways []EdgeGatewayItem `json:"gateways" dc:"边缘网关列表"`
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
