package tunnel

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/ayflying/fndeck/server/internal/service/secguard"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
)

// Hub ↔ 纯边缘 Gateway 专属控制指令常量（复用 WebSocket + yamux 长连接，无需直连主库）。
const (
	// Gateway -> Hub 上行指令
	GwCmdHeartbeat        = "gw_heartbeat"
	GwCmdReportBans       = "gw_report_bans"
	GwCmdReportLogs       = "gw_report_logs"
	GwCmdReportUsage      = "gw_report_usage"
	GwCmdFetchStaticAsset = "gw_fetch_static_asset"
	GwCmdEnsureHosted     = "gw_ensure_hosted"
	GwCmdPullSnapshot     = "gw_pull_snapshot"

	// Hub -> Gateway 下行指令
	GwCmdSyncSnapshot = "gw_sync_snapshot"
	GwCmdSyncBanList  = "gw_sync_ban_list"
	GwCmdSetDraining  = "gw_set_draining"
)

// EdgeBlockReason 表示应用因欠费或配额触发拦截的快照信息。
type EdgeBlockReason struct {
	HTTPStatus int    `json:"http_status"`
	Code       string `json:"code"`
	Message    string `json:"message"`
}

// EdgeStaticEntry 表示静态站点清单中的单文件元信息（用于边缘纯内存路由匹配与按需回源缓存）。
type EdgeStaticEntry struct {
	Path        string `json:"path"`
	ContentType string `json:"content_type"`
	StorageKey  string `json:"storage_key"`
}

// EdgeStaticSite 描述单个应用当前生效的前端静态站点索引。
type EdgeStaticSite struct {
	SiteID      int64                      `json:"site_id"`
	VersionNo   int                        `json:"version_no"`
	SPAFallback bool                       `json:"spa_fallback"`
	Entries     map[string]EdgeStaticEntry `json:"entries"`
}

// EdgeAppBackend 描述单个应用在某台算力节点上的多实例后端快照，供边缘网关做负载均衡、一致性哈希与直连 L4 转发。
type EdgeAppBackend struct {
	NodeUID       string         `json:"node_uid"`
	Region        string         `json:"region,omitempty"` // 算力节点所属地域/分组（用于非粘性策略下的同区亲和转发）
	Weight        int            `json:"weight"`
	MaxReplicas   int            `json:"max_replicas"`
	ReadyReplicas int            `json:"ready_replicas"`
	ActiveConns   int            `json:"active_conns"`
	Draining      bool           `json:"draining,omitempty"`
	DirectL4Host  string         `json:"direct_l4_host,omitempty"` // 节点同内网/组网直连 IP（用于零封装直通 UDP/KCP 与 TCP）
	L4Ports       map[string]int `json:"l4_ports,omitempty"`       // "<proto>:<container_port>" -> 宿主机映射端口
}

// EdgeAppL4Port 描述应用在边缘网关上暴露的四层裸 TCP / UDP(KCP) 端口规则。
type EdgeAppL4Port struct {
	ID            int64  `json:"id"`
	Protocol      string `json:"protocol"`
	ContainerPort int    `json:"container_port"`
	PublicPort    int    `json:"public_port"`
	Enabled       bool   `json:"enabled"`
}

// EdgeAppRoute 描述边缘网关热路径路由单个应用所需的完整内存快照（零查库）。
type EdgeAppRoute struct {
	AppID           int64            `json:"app_id"`
	WorkspaceID     int64            `json:"workspace_id"`
	OwnerUserID     int64            `json:"owner_user_id"`
	WorkspaceSlug   string           `json:"workspace_slug"`
	AppSlug         string           `json:"app_slug"`
	PoolID          int64            `json:"pool_id"`
	AssignedNodeID  int64            `json:"assigned_node_id"`
	AssignedNodeUID string           `json:"assigned_node_uid"`
	RoutingStrategy string           `json:"routing_strategy,omitempty"` // least_conn / round_robin / consistent_hash
	StickyKey       string           `json:"sticky_key,omitempty"`       // 如 query:room_id / header:X-Room-ID / client_ip
	Backends        []EdgeAppBackend `json:"backends,omitempty"`         // 跨节点多实例后端列表（为空时回落 AssignedNodeUID）
	L4Ports         []EdgeAppL4Port  `json:"l4_ports,omitempty"`         // 四层 TCP / UDP(KCP) 暴露端口列表
	ActiveReleaseID int64            `json:"active_release_id"`
	AuthMode        string           `json:"auth_mode"`
	AccessTokenHash string           `json:"access_token_hash,omitempty"`
	RateLimitQPS    int              `json:"rate_limit_qps"`
	Status          string           `json:"status"`
	MigratingFrozen bool             `json:"migrating_frozen,omitempty"`
	CPUCores        float64          `json:"cpu_cores,omitempty"`
	MemoryMB        int              `json:"memory_mb,omitempty"`
	MinScale        int              `json:"min_scale,omitempty"`
	FnBlock         *EdgeBlockReason `json:"fn_block,omitempty"`
	StaticBlock     *EdgeBlockReason `json:"static_block,omitempty"`
	StaticSite      *EdgeStaticSite  `json:"static_site,omitempty"`
}

// EdgeNodeInfo 描述边缘网关校验 Agent 身份与路由转发所需的节点元信息（仅含令牌哈希，不传明文）。
type EdgeNodeInfo struct {
	NodeID           int64    `json:"node_id"`
	NodeUID          string   `json:"node_uid"`
	Region           string   `json:"region,omitempty"`
	PoolID           int64    `json:"pool_id"`
	DriverType       string `json:"driver_type"`
	DirectIngressURL string   `json:"direct_ingress_url,omitempty"`
	HostIPs          []string `json:"host_ips,omitempty"`
	AgentTokenHash   string   `json:"agent_token_hash"`
	Status           string `json:"status"`
}

// EdgeDomainCert 描述自定义域名的 TLS SNI 证书（走加密 WSS 隧道下发，仅驻留边缘网关内存）。
type EdgeDomainCert struct {
	Domain  string `json:"domain"`
	CertPEM string `json:"cert_pem"`
	KeyPEM  string `json:"key_pem"`
}

// EdgeSnapshot 为 Hub 下发给纯边缘网关的全量路由、安全策略、证书与节点快照。
type EdgeSnapshot struct {
	Version        int64                   `json:"version"`
	BaseDomain     string                  `json:"base_domain"`
	GatewayRegion  string                  `json:"gateway_region,omitempty"` // 接收快照的边缘网关所属地域/分组
	Draining       bool                    `json:"draining"`
	SecurityConfig secguard.SecurityConfig `json:"security_config"`
	Apps           []EdgeAppRoute          `json:"apps"`
	CustomDomains  map[string]int64        `json:"custom_domains,omitempty"`
	Certs          []EdgeDomainCert        `json:"certs,omitempty"`
	Nodes          map[string]EdgeNodeInfo `json:"nodes,omitempty"`
	PeerGateways   map[string]string       `json:"peer_gateways,omitempty"` // node_uid -> 其他持有隧道的在线网关 PeerURL（已排除接收方自身）
	PeerSecret     string                  `json:"peer_secret,omitempty"`   // 边缘网关间一跳兜底转发专用派生 HMAC 密钥（非主密钥）
	Bans           []secguard.BanSyncEntry `json:"bans,omitempty"`
}

// ComputeEdgeSnapshotHash 计算边缘路由快照的内容摘要（显式归零递增的 Version），
// 供 Hub 在周期兜底巡检与防抖推送时判重：内容未变化直接跳过 0 字节发送，彻底消灭周期空转流量。
func ComputeEdgeSnapshotHash(snap *EdgeSnapshot) string {
	if snap == nil {
		return ""
	}
	cp := *snap
	cp.Version = 0
	raw, err := json.Marshal(&cp)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// GatewayHeartbeatPayload 为边缘网关定期向 Hub 上报的实时运行指标、本机自动发现地址与已连 Agent 清单。
type GatewayHeartbeatPayload struct {
	Version              string         `json:"version,omitempty"`
	Arch                 string         `json:"arch,omitempty"`
	Draining             bool           `json:"draining,omitempty"`
	ConnectedAgents      int            `json:"connected_agents"`
	ActiveConns          int            `json:"active_conns"`
	ActiveLongConns      int            `json:"active_long_conns,omitempty"` // 实时 WS/SSE/L4 长连接数
	BlockedIPsCount      int            `json:"blocked_ips_count"`
	PendingLogs          int            `json:"pending_logs"`
	DroppedLogs          int64          `json:"dropped_logs"`
	NodeUIDs             []string       `json:"node_uids,omitempty"`
	NodeUIDsOmitted      bool           `json:"node_uids_omitted,omitempty"` // 为 true 时表示已连节点清单未变化，Hub 复用上次缓存以省流
	AdvertisedPublicURL  string         `json:"advertised_public_url,omitempty"`   // 网关编排通过 FNDECK_PUBLIC_URL 主动上报的公网入口
	AdvertisedAgentWSURL string         `json:"advertised_agent_ws_url,omitempty"` // 网关编排主动上报或自动推导的 Agent 数据隧道地址
	AdvertisedQuicAddr   string         `json:"advertised_quic_addr,omitempty"`    // 网关上报的 QUIC Datagram UDP 隧道监听地址（供 NAT 节点穿透 UDP/KCP）
	AdvertisedPeerURL    string         `json:"advertised_peer_url,omitempty"`     // 网关编排主动上报的跨网关兜底转发地址
	L4PortRange          string         `json:"l4_port_range,omitempty"`           // 网关开启的四层端口池范围（如 30000-39999）
	ListenPort           int            `json:"listen_port,omitempty"`             // 网关实际监听端口（用于结合 HostIPs 自动发现）
	HostIPs              []string       `json:"host_ips,omitempty"`                // 网关本机自动探测到的可达 IPv4 列表
	Metrics              map[string]any `json:"metrics,omitempty"`
}

// GatewayReportBansPayload 为边缘网关去重排队上报给 Hub 的新清洗恶意 IP 批次。
type GatewayReportBansPayload struct {
	Bans []secguard.BanSyncEntry `json:"bans"`
}

// GatewayReportLogsPayload 为边缘网关排队攒批上报给 Hub 排队消费池的访问日志批次。
type GatewayReportLogsPayload struct {
	Logs []telemetry.EdgeLogItem `json:"logs"`
}

// EdgeUsageDelta 表示边缘网关按应用预聚合的计费增量，低频批量入账，压缩千倍写入压力。
type EdgeUsageDelta struct {
	AppID           int64   `json:"app_id"`
	WorkspaceID     int64   `json:"workspace_id"`
	OwnerUserID     int64   `json:"owner_user_id"`
	PoolID          int64   `json:"pool_id"`
	FnInvocations   int64   `json:"fn_invocations,omitempty"`
	FnVCPUSec       float64 `json:"fn_vcpu_sec,omitempty"`
	FnGBs           float64 `json:"fn_gbs,omitempty"`
	FnEgressBytes   int64   `json:"fn_egress_bytes,omitempty"`
	StaticRequests  int64   `json:"static_requests,omitempty"`
	StaticEgress    int64   `json:"static_egress_bytes,omitempty"`
}

// GatewayReportUsagePayload 为边缘网关预聚合的分钟统计与计费增量批次。
type GatewayReportUsagePayload struct {
	Minutes []telemetry.EdgeMinuteBucket `json:"minutes,omitempty"`
	Usage   []EdgeUsageDelta             `json:"usage,omitempty"`
}

// FetchStaticAssetRequest 为边缘网关静态缓存未命中时向 Hub 的一次性回源拉取请求。
type FetchStaticAssetRequest struct {
	AppID      int64  `json:"app_id"`
	StorageKey string `json:"storage_key"`
}

// FetchStaticAssetResult 返回静态文件原始字节（JSON base64 编码）。
type FetchStaticAssetResult struct {
	Data []byte `json:"data"`
}

// EnsureHostedRequest 为边缘网关发现 Docker 节点重连后尚未托管目标应用时请求 Hub 自愈下发。
type EnsureHostedRequest struct {
	AppID   int64  `json:"app_id"`
	NodeUID string `json:"node_uid"`
}

// SetDrainingPayload 为 Hub 向边缘网关实时下发排空维护开关的载荷。
type SetDrainingPayload struct {
	Draining bool `json:"draining"`
}

// GatewaySnapshotProvider 由 Hub 业务层实现，负责组装边缘路由快照、处理心跳与用量入账及静态/自愈回调。
type GatewaySnapshotProvider interface {
	VerifyGatewayCredentials(ctx any, gatewayUID, token string) (*AssignedGateway, bool, error)
	BuildEdgeSnapshot(gatewayUID string) (*EdgeSnapshot, error)
	OnGatewayHeartbeat(gatewayUID string, hb GatewayHeartbeatPayload)
	OnGatewayDisconnect(gatewayUID string)
	OnEdgeUsageReport(gatewayUID string, payload GatewayReportUsagePayload)
	FetchStaticAsset(appID int64, storageKey string) ([]byte, error)
	EnsureDockerNodeHosted(appID int64, nodeUID string) error
}

// NodeRegionResolver 为可选扩展接口：供 GatewayHub 查询算力节点所属地域，实现同区网关亲和调度。
type NodeRegionResolver interface {
	ResolveNodeRegion(nodeUID string) string
}

// ParseRawJSON 辅助函数，统一解包控制流载荷。
func ParseRawJSON(raw json.RawMessage, dst any) error {
	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, dst)
}
