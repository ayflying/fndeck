// Package tunnel 实现 Hub 与 Agent 之间的 WebSocket + yamux 单连接多路复用协议。
// 单条加密长连接同时复用控制信令流（Control）与业务 HTTP/WebSocket 流量穿透流（Proxy），
// 使无公网 IP 的内网纯 Docker/NAS 节点也能安全接受控制与公网泛域名流量。
package tunnel

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/ayflying/fndeck/server/internal/selfupdate"
)

// 多路复用流首字节类型标识
const (
	StreamTypeControl     byte = 0x01
	StreamTypeProxy       byte = 0x02
	StreamTypeControlGzip byte = 0x03 // 控制流自适应 gzip 压缩帧（仅当双端握手协商支持 gzip 时启用）
)

// 隧道能力协商 HTTP 头（保持向后兼容，旧端不携带时自动回退明文 JSON）
const (
	HeaderTunnelCapabilities = "X-Tunnel-Capabilities"
	TunnelCapGzip            = "gzip"
)

// 控制指令类型常量
const (
	CmdHeartbeat           = "heartbeat"
	CmdApplyRelease        = "apply_release"
	CmdDeleteApp           = "delete_app"
	CmdGetLogs             = "get_logs"
	CmdInspectApp          = "inspect_app"
	CmdDataContainerUp     = "data_container_up"
	CmdDataContainerRemove = "data_container_remove"
	CmdSyncGateways        = "sync_gateways"
	CmdSyncBanList         = "sync_ban_list"
	CmdSyncDataProxy       = "sync_data_proxy"
	CmdSelfUpdate          = "self_update"
)

// ControlEnvelope 表示控制流上的单次请求或响应消息。
type ControlEnvelope struct {
	ReqID   string          `json:"req_id"`
	Command string          `json:"command"`
	Payload json.RawMessage `json:"payload,omitempty"`
	Error   string          `json:"error,omitempty"`
}

// ReplicaRuntimeInfo 描述算力节点上单个应用容器副本的实时状态与本地端口映射。
type ReplicaRuntimeInfo struct {
	InstanceID  string `json:"instance_id"`
	Container   string `json:"container,omitempty"`
	Running     bool   `json:"running"`
	Draining    bool   `json:"draining,omitempty"`
	ActiveConns int64  `json:"active_conns"`
	LocalPort   int    `json:"local_port,omitempty"`
}

// HeartbeatPayload 为 Agent 定期上报的节点健康与运行概览。
type HeartbeatPayload struct {
	Arch              string                         `json:"arch"`
	AgentVersion      string                         `json:"agent_version,omitempty"`
	BuildCommit       string                         `json:"build_commit,omitempty"`
	RunningImage      string                         `json:"running_image,omitempty"`
	SelfUpdateCapable bool                           `json:"self_update_capable,omitempty"`
	SelfUpdateMethod  string                         `json:"self_update_method,omitempty"`
	SelfUpdateHint    string                         `json:"self_update_hint,omitempty"`
	ActiveApps        int                            `json:"active_apps"`
	AppReplicas       map[int64]int                  `json:"app_replicas,omitempty"`
	AppActiveConns    map[int64]int                  `json:"app_active_conns,omitempty"`
	AppInstances      map[int64][]ReplicaRuntimeInfo `json:"app_instances,omitempty"`
	AppDataEndpoints  map[int64]string               `json:"app_data_endpoints,omitempty"` // 各托管应用当前容器实际注入的数据代理端点摘要（appID -> summary）
	Metrics           map[string]any                 `json:"metrics,omitempty"`
	HostIPs           []string                       `json:"host_ips,omitempty"`
	DataProxyPort     int                            `json:"data_proxy_port,omitempty"`   // Agent 本地 HTTP 数据代理监听端口（0 表示未启用）
	DataProxyURL      string                         `json:"data_proxy_url,omitempty"`    // 可选：显式宣告的就近 HTTP 数据代理基地址（不含 /data/v1）
	PGProxyPort       int                            `json:"pg_proxy_port,omitempty"`     // Agent 本地 PG 原生线协议代理监听端口（默认 15432，0 表示未启用）
	RedisProxyPort    int                            `json:"redis_proxy_port,omitempty"`  // Agent 本地 Redis 原生 RESP 协议代理监听端口（默认 16379，0 表示未启用）
	DataProxyHost     string                         `json:"data_proxy_host,omitempty"`   // 可选：显式宣告的 PG/Redis 线协议代理对外主机 IP/域名
	DataUsageDeltas   []DataUsageDelta               `json:"data_usage_deltas,omitempty"` // 本周期 Agent 本地代理精确累积的各应用 RU/WU 增量
}

// DataUsageDelta 表示单个应用在 Agent 本地数据代理周期内累积的读写计量单位。
type DataUsageDelta struct {
	AppID int64 `json:"app_id"`
	RU    int64 `json:"ru,omitempty"`
	WU    int64 `json:"wu,omitempty"`
}

// HeartbeatReply 为 Hub 回复给 Agent 与边缘网关的心跳确认载荷。
// 携带集群内当前在线且非排空的 Hub 地址列表，供客户端在断线时自动故障转移接力；
// 旧版客户端会安全忽略该 Payload，保持完全向后兼容。
type HeartbeatReply struct {
	HubPeers []string `json:"hub_peers,omitempty"`
}

// DataProxyHeartbeatInfo 汇总 Agent 本地 HTTP/PG/Redis 三协议数据代理监听信息与本周期用量增量。
type DataProxyHeartbeatInfo struct {
	HTTPPort      int
	HTTPURL       string
	PGPort        int
	RedisPort     int
	AdvertiseHost string
	Deltas        []DataUsageDelta
}

// DataProxyAppEntry 为 Hub 下发给数据节点 Agent 的单应用就近数据代理路由与凭据快照。
// 遵循最小权限原则：仅下发路由到该 Agent 的应用列表，仅携带数据令牌 SHA-256 哈希与低权限专属 PG/Redis 连接。
type DataProxyAppEntry struct {
	AppID          int64  `json:"app_id"`
	WorkspaceID    int64  `json:"workspace_id"`
	DataTokenHash  string `json:"data_token_hash"`
	EnablePostgres bool   `json:"enable_postgres"`
	PgProxyUser    string `json:"pg_proxy_user,omitempty"`
	PgSchemaName   string `json:"pg_schema_name,omitempty"`
	PgWriteDSN     string `json:"pg_write_dsn,omitempty"`
	PgReadDSN      string `json:"pg_read_dsn,omitempty"`
	RedisMode      string `json:"redis_mode,omitempty"`
	RedisDSN       string `json:"redis_dsn,omitempty"`
	RedisMaster    string `json:"redis_master,omitempty"`
	DataFrozen     bool   `json:"data_frozen,omitempty"`
	BlockedStatus  int    `json:"blocked_status,omitempty"`
	BlockedMessage string `json:"blocked_message,omitempty"`
}

// DataProxySnapshot 为 Hub 通过 CmdSyncDataProxy 下发给指定数据节点 Agent 的完整数据面快照。
type DataProxySnapshot struct {
	Version   int64               `json:"version"`
	HubAPIURL string              `json:"hub_api_url,omitempty"` // 供 /data/v1/files、/collections、/endpoints 等透传回退 Hub
	Apps      []DataProxyAppEntry `json:"apps"`
}

// SelfUpdateRequest 与 SelfUpdateResult 复用 selfupdate 共享协议定义。
type SelfUpdateRequest = selfupdate.Request
type SelfUpdateResult = selfupdate.Result

// ReleaseSpec 为 Hub 下发给 Agent 的目标版本完整运行规格。
type ReleaseSpec struct {
	AppID          int64  `json:"app_id"`
	WorkspaceSlug  string `json:"workspace_slug"`
	AppSlug        string `json:"app_slug"`
	ReleaseID      int64  `json:"release_id"`
	VersionNo      int    `json:"version_no"`
	Mode           string `json:"mode"`
	Runtime        string `json:"runtime"`
	ArtifactURL    string            `json:"artifact_url"`
	ArtifactSHA256 string            `json:"artifact_sha256"`
	DepsHash       string            `json:"deps_hash"`
	EntryPoint     string            `json:"entry_point"`
	ImageRef       string            `json:"image_ref"`
	PullAlways     bool              `json:"pull_always,omitempty"` // 自定义镜像版本更新时强制拉取最新镜像（跳过本地同名 tag 缓存）
	ContainerPort  int               `json:"container_port"`
	PortRoutes     []PortRoute       `json:"port_routes,omitempty"` // 可选：自定义镜像多端口路径路由（仅 Docker 节点生效）
	Command        []string          `json:"command,omitempty"`
	EnvVars        map[string]string `json:"env_vars"`
	MinScale       int               `json:"min_scale"`
	MaxScale       int               `json:"max_scale"`
	Concurrency    int               `json:"concurrency"`
	IdleTimeoutSec int               `json:"idle_timeout_sec"`
	CPUCores               float64           `json:"cpu_cores"`
	MemoryMB               int               `json:"memory_mb"`
	TimeoutSec             int               `json:"timeout_sec"`
	DrainGraceSec          int               `json:"drain_grace_sec,omitempty"`          // 缩容/发版优雅排空宽限秒数（默认 30，范围 5~300）
	AllowedEgressEndpoints []string          `json:"allowed_egress_endpoints,omitempty"` // 平台超管受控数据节点直连放行白名单（IP:Port，非用户自定义）
	DataEndpointsSummary   string            `json:"data_endpoints_summary,omitempty"`   // 轻量数据代理端点摘要（pg=host:port|rd=host:port|http=url），供代理恢复/端口顺延时自动自愈对账
}

// ApplyReleaseResult 为 Agent 执行部署后的回执。
type ApplyReleaseResult struct {
	Status       string `json:"status"`
	Replicas     int    `json:"replicas"`
	DepsCacheHit bool   `json:"deps_cache_hit"`
	BuildLogs    string `json:"build_logs"`
}

// DeleteAppRequest 为 Hub 下发给 Agent 的应用清理请求。
type DeleteAppRequest struct {
	AppID         int64  `json:"app_id"`
	WorkspaceSlug string `json:"workspace_slug"`
	AppSlug       string `json:"app_slug"`
}

// GetLogsRequest 为 Hub 向 Agent 拉取容器日志请求。
type GetLogsRequest struct {
	AppID         int64  `json:"app_id"`
	WorkspaceSlug string `json:"workspace_slug"`
	AppSlug       string `json:"app_slug"`
	Lines         int    `json:"lines"`
	Instance      string `json:"instance,omitempty"` // 可选：指定容器实例标识（如 r0）
}

// GetLogsResult 为 Agent 返回的日志行。
type GetLogsResult struct {
	Lines []string `json:"lines"`
}

// DataPortBinding 定义托管数据容器的宿主机到容器 TCP 端口映射。
type DataPortBinding struct {
	HostPort      int `json:"host_port"`
	ContainerPort int `json:"container_port"`
}

// DataContainerSpec 为 Hub 下发给算力节点 Agent 的托管数据容器规格（仅限 PG / Redis 官方镜像与命名卷）。
type DataContainerSpec struct {
	ContainerName string            `json:"container_name"`
	Image         string            `json:"image"`
	VolumeName    string            `json:"volume_name"`
	MountPath     string            `json:"mount_path"`
	Ports         []DataPortBinding `json:"ports"`
	Env           []string          `json:"env,omitempty"`
	Entrypoint    []string          `json:"entrypoint,omitempty"`
	Cmd           []string          `json:"cmd,omitempty"`
	MemoryMB      int               `json:"memory_mb,omitempty"`
	CreateOnly    bool              `json:"create_only,omitempty"` // 为 true 时若宿主机已存在同名容器则拒绝覆盖，防止新建节点误毁既有实例
}

// DataContainerUpResult 为托管数据容器拉起或原地重建后的回执。
type DataContainerUpResult struct {
	ContainerID   string `json:"container_id"`
	ContainerName string `json:"container_name"`
	VolumeName    string `json:"volume_name"`
	Status        string `json:"status"`
}

// DataContainerRemoveRequest 为 Hub 下发给 Agent 清理托管数据容器的请求（默认保留命名卷防误删数据）。
type DataContainerRemoveRequest struct {
	ContainerName string `json:"container_name"`
	VolumeName    string `json:"volume_name,omitempty"`
	RemoveVolume  bool   `json:"remove_volume,omitempty"`
}

// ProxyHeader 在 ProxyStream 首行以 JSON 换行写入，指明目标应用身份、实例路由、目标容器端口与客户端真实源 IP（供 Agent 二次联防拦截）。
type ProxyHeader struct {
	AppID         int64  `json:"app_id"`
	WorkspaceSlug string `json:"workspace_slug"`
	AppSlug       string `json:"app_slug"`
	ClientIP      string `json:"client_ip,omitempty"`
	InstanceID    string `json:"instance_id,omitempty"`  // 可选：指定宿主机上的目标副本标识（如 r0）
	StickyKey     string `json:"sticky_key,omitempty"`   // 可选：透传一致性哈希粘性键（如 room_id），供 Agent 在同机多副本间做确定性路由
	TargetPort    int    `json:"target_port,omitempty"`  // 可选：目标容器内监听端口（为 0 时回落主端口 ContainerPort，向后兼容旧版 Agent）
}

// AssignedGateway 表示 Hub 自动调度分配给某个算力节点 Agent 的边缘入口网关信息。
type AssignedGateway struct {
	GatewayUID  string   `json:"gateway_uid"`
	Name        string   `json:"name,omitempty"`
	Region      string   `json:"region,omitempty"`
	AgentWSURL  string   `json:"agent_ws_url"`
	AgentWSURLs []string `json:"agent_ws_urls,omitempty"` // 多路径候选隧道地址池（局域网/组网/公网），供 Agent 并发竞速择优与断线切池
	PeerURL     string   `json:"peer_url,omitempty"`
	Weight      int      `json:"weight,omitempty"`
	MaxAgents   int      `json:"max_agents,omitempty"`
}

// SyncGatewaysPayload 为 Hub 下发给 Agent 的目标边缘网关清单（Agent 据此自动增删数据隧道）。
type SyncGatewaysPayload struct {
	Version  int64             `json:"version"`
	Gateways []AssignedGateway `json:"gateways"`
}

// wsNetConn 将 gorilla/websocket 连接适配为标准 net.Conn，供 yamux 直接复用。
type wsNetConn struct {
	ws      *websocket.Conn
	readMu  sync.Mutex
	writeMu sync.Mutex
	reader  io.Reader
}

// WrapWebSocketConn 将 WebSocket 连接包装为 net.Conn。
func WrapWebSocketConn(ws *websocket.Conn) net.Conn {
	return &wsNetConn{ws: ws}
}

func (c *wsNetConn) Read(p []byte) (int, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()
	for {
		if c.reader == nil {
			_, r, err := c.ws.NextReader()
			if err != nil {
				return 0, err
			}
			c.reader = r
		}
		n, err := c.reader.Read(p)
		if err == io.EOF {
			c.reader = nil
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}

func (c *wsNetConn) Write(p []byte) (int, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := c.ws.WriteMessage(websocket.BinaryMessage, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *wsNetConn) Close() error         { return c.ws.Close() }
func (c *wsNetConn) LocalAddr() net.Addr  { return c.ws.LocalAddr() }
func (c *wsNetConn) RemoteAddr() net.Addr { return c.ws.RemoteAddr() }
func (c *wsNetConn) SetDeadline(t time.Time) error {
	_ = c.ws.SetReadDeadline(t)
	return c.ws.SetWriteDeadline(t)
}
func (c *wsNetConn) SetReadDeadline(t time.Time) error  { return c.ws.SetReadDeadline(t) }
func (c *wsNetConn) SetWriteDeadline(t time.Time) error { return c.ws.SetWriteDeadline(t) }

// writeProxyHeader 向代理流写入流类型标识字节与首行 JSON 头。
func writeProxyHeader(w io.Writer, hdr ProxyHeader) error {
	b, err := json.Marshal(hdr)
	if err != nil {
		return err
	}
	frame := make([]byte, 0, 1+len(b)+1)
	frame = append(frame, StreamTypeProxy)
	frame = append(frame, b...)
	frame = append(frame, '\n')
	_, err = w.Write(frame)
	return err
}

// readProxyHeader 从代理流首行解析目标应用头（调用方已读完首字节类型标识）。
func readProxyHeader(br *bufio.Reader) (ProxyHeader, error) {
	var hdr ProxyHeader
	line, err := br.ReadBytes('\n')
	if err != nil {
		return hdr, err
	}
	if err = json.Unmarshal(line, &hdr); err != nil {
		return hdr, err
	}
	return hdr, nil
}
