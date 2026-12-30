package tunnel

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gorilla/websocket"
	"github.com/hashicorp/yamux"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
)

// AgentAuthFunc 用于校验接入 Agent 的节点标识与持久令牌。
type AgentAuthFunc func(ctx context.Context, nodeUID, agentToken string) error

// HeartbeatCallback 在收到 Agent 心跳上报时触发，同步更新数据库节点在线状态与指标。
type HeartbeatCallback func(ctx context.Context, nodeUID string, hb HeartbeatPayload)

// DisconnectCallback 在 Agent 断线时触发，将节点状态标记为离线。
type DisconnectCallback func(ctx context.Context, nodeUID string)

// ConnectCallback 在 Agent 完成握手并登记上线后异步触发，供控制面执行常驻应用对账与僵尸容器清理。
type ConnectCallback func(ctx context.Context, nodeUID string)

// AgentVersionCallback 在 Agent 上报版本与自更新能力心跳时触发，供自动更新引擎实现“重连即检版本”。
type AgentVersionCallback func(ctx context.Context, nodeUID, version, commit string, selfUpdateCapable bool)

// AgentRuntimeMeta 保存内存中枢最近一次从在线 Agent 心跳观测到的版本、自更新能力、宿主机 IP 池与就近数据代理元信息。
type AgentRuntimeMeta struct {
	AgentVersion      string
	BuildCommit       string
	RunningImage      string
	SelfUpdateCapable bool
	SelfUpdateMethod  string
	SelfUpdateHint    string
	DataProxyPort     int
	DataProxyURL      string
	PGProxyPort       int
	RedisProxyPort    int
	DataProxyHost     string
	ClientIP          string
	HostIPs           []string
}

type agentSession struct {
	nodeUID      string
	clientIP     string
	hostIPs      []string
	supportsGzip bool
	session      *yamux.Session   // 主控制会话（Hub 侧单条；边缘网关纯数据隧道可为空，全部落在 dataSessions 池中）
	dataSessions []*yamux.Session // 并行数据隧道会话池（多条独立底层 TCP/WSS 连接，消除单连接 TCP 队头阻塞与锁竞争）
	mu           sync.Mutex
	closed           chan struct{}
	hostedApps       map[int64]bool   // 当前会话已确认托管（心跳上报或本次已下发）的应用集合
	appDataEndpoints map[int64]string // 当前会话各托管应用容器实际注入的数据代理端点摘要（appID -> summary）
	appActiveConns   map[int64]int    // 最近一次心跳上报的各应用活跃连接数
	totalActiveConns int64            // 最近一次心跳上报的本节点总活跃连接数
	meta             AgentRuntimeMeta
}

// isAlive 返回该节点是否至少持有 1 条活跃的底层控制或数据隧道。
func (as *agentSession) isAlive() bool {
	if as == nil {
		return false
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	if as.session != nil && !as.session.IsClosed() {
		return true
	}
	for _, s := range as.dataSessions {
		if s != nil && !s.IsClosed() {
			return true
		}
	}
	return false
}

// pickDataSession 从并行数据会话池中选取当前活跃流数量最少（NumStreams 最小）的健康会话，
// 实现免全局重锁的多 TCP 通道负载均衡，大幅稀释高并发长连接下的队头阻塞。
func (as *agentSession) pickDataSession() *yamux.Session {
	if as == nil {
		return nil
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	var best *yamux.Session
	bestStreams := int(^uint(0) >> 1)
	for _, s := range as.dataSessions {
		if s == nil || s.IsClosed() {
			continue
		}
		n := s.NumStreams()
		if n < bestStreams {
			best = s
			bestStreams = n
		}
	}
	if best != nil {
		return best
	}
	if as.session != nil && !as.session.IsClosed() {
		return as.session
	}
	return nil
}

// Hub 维护全部在线 Agent 的复用会话注册表，提供控制指令下发与流量穿透拨号能力。
type Hub struct {
	mu           sync.RWMutex
	sessions     map[string]*agentSession
	replicas     map[int64]int        // 最近一次心跳上报的应用副本数缓存
	offlineSince map[string]time.Time // 节点最近一次断线时间（用于故障转移宽限期判定，防止网络闪断误切）
	authFn       AgentAuthFunc
	heartbeatCb  HeartbeatCallback
	disconnectCb DisconnectCallback
	connectCb    ConnectCallback
	versionCb    AgentVersionCallback
	upgrader     websocket.Upgrader
}

var (
	defaultHubOnce sync.Once
	defaultHubInst *Hub
)

// DefaultHub 返回进程级全局隧道 Hub 实例，确保控制面与网关共享同一在线会话表。
func DefaultHub() *Hub {
	defaultHubOnce.Do(func() {
		defaultHubInst = NewHub()
	})
	return defaultHubInst
}

// NewHub 创建独立的隧道 Hub 实例（便于单元测试隔离）。
func NewHub() *Hub {
	return &Hub{
		sessions:     make(map[string]*agentSession),
		replicas:     make(map[int64]int),
		offlineSince: make(map[string]time.Time),
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool { return true },
		},
	}
}

// SetCallbacks 注册节点鉴权、心跳与断线回调。
func (h *Hub) SetCallbacks(authFn AgentAuthFunc, hbCb HeartbeatCallback, discCb DisconnectCallback) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.authFn = authFn
	h.heartbeatCb = hbCb
	h.disconnectCb = discCb
}

// SetConnectCallback 注册节点重连上线后的异步对账回调。
func (h *Hub) SetConnectCallback(cb ConnectCallback) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.connectCb = cb
}

// SetVersionCallback 注册 Agent 版本心跳观测回调，用于重连后及时触发版本对账与防抖滚动升级。
func (h *Hub) SetVersionCallback(cb AgentVersionCallback) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.versionCb = cb
}

// MarkAppHosted 记录指定节点当前已托管某应用（版本下发成功或心跳确认后调用）。
func (h *Hub) MarkAppHosted(nodeUID string, appID int64) {
	if appID <= 0 {
		return
	}
	h.mu.RLock()
	as := h.sessions[nodeUID]
	h.mu.RUnlock()
	if as == nil {
		return
	}
	as.mu.Lock()
	as.hostedApps[appID] = true
	as.mu.Unlock()
}

// MarkAppHostedWithDataEndpoints 记录指定节点已托管某应用及其本次容器实际注入的数据代理端点摘要。
func (h *Hub) MarkAppHostedWithDataEndpoints(nodeUID string, appID int64, summary string) {
	if appID <= 0 {
		return
	}
	h.mu.RLock()
	as := h.sessions[nodeUID]
	h.mu.RUnlock()
	if as == nil {
		return
	}
	as.mu.Lock()
	as.hostedApps[appID] = true
	if as.appDataEndpoints == nil {
		as.appDataEndpoints = make(map[int64]string)
	}
	as.appDataEndpoints[appID] = strings.TrimSpace(summary)
	as.mu.Unlock()
}

// AppDataEndpointsOnNode 查询指定在线节点上托管应用当前注入的数据代理端点摘要。
// 第二个返回值表示该应用是否确实托管在目标节点上，避免误判未托管应用。
func (h *Hub) AppDataEndpointsOnNode(nodeUID string, appID int64) (string, bool) {
	if appID <= 0 {
		return "", false
	}
	h.mu.RLock()
	as := h.sessions[nodeUID]
	h.mu.RUnlock()
	if as == nil || !as.isAlive() {
		return "", false
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	if !as.hostedApps[appID] {
		return "", false
	}
	return as.appDataEndpoints[appID], true
}

// UnmarkAppHosted 从节点托管集合中移除指定应用（应用删除或迁走后调用）。
func (h *Hub) UnmarkAppHosted(nodeUID string, appID int64) {
	if appID <= 0 {
		return
	}
	h.mu.RLock()
	as := h.sessions[nodeUID]
	h.mu.RUnlock()
	if as == nil {
		return
	}
	as.mu.Lock()
	delete(as.hostedApps, appID)
	delete(as.appDataEndpoints, appID)
	as.mu.Unlock()
}

// ClientIP 返回在线 Agent 握手时记录的客户端来源 IP（多 Hub 集群下自动回落读取 Redis 共享缓存）。
func (h *Hub) ClientIP(nodeUID string) string {
	h.mu.RLock()
	as := h.sessions[nodeUID]
	h.mu.RUnlock()
	if as != nil && as.isAlive() {
		return as.clientIP
	}
	if meta, ok := h.loadPeerAgentMeta(context.Background(), nodeUID); ok {
		return strings.TrimSpace(meta.ClientIP)
	}
	return ""
}

// AgentMeta 返回在线 Agent 最近上报的版本与自更新能力元信息（多 Hub 集群下自动回落读取 Redis 共享缓存）。
func (h *Hub) AgentMeta(nodeUID string) (AgentRuntimeMeta, bool) {
	h.mu.RLock()
	as := h.sessions[nodeUID]
	h.mu.RUnlock()
	if as != nil && as.isAlive() {
		as.mu.Lock()
		meta := as.meta
		as.mu.Unlock()
		return meta, true
	}
	return h.loadPeerAgentMeta(context.Background(), nodeUID)
}

// NodeActiveConns 返回指定算力节点当前的总活跃连接数（含长连接），多 Hub 下自动回落读取 Redis 共享缓存。
func (h *Hub) NodeActiveConns(nodeUID string) int64 {
	h.mu.RLock()
	as := h.sessions[nodeUID]
	h.mu.RUnlock()
	if as != nil && as.isAlive() {
		as.mu.Lock()
		total := as.totalActiveConns
		as.mu.Unlock()
		return total
	}
	if snap, ok := h.loadPeerNodeConns(context.Background(), nodeUID); ok {
		return snap.Total
	}
	return 0
}

// AppActiveConnsOnNode 返回指定应用在指定算力节点上的当前活跃连接数，多 Hub 下自动回落读取 Redis 共享缓存。
func (h *Hub) AppActiveConnsOnNode(nodeUID string, appID int64) int {
	h.mu.RLock()
	as := h.sessions[nodeUID]
	h.mu.RUnlock()
	if as != nil && as.isAlive() {
		as.mu.Lock()
		n := as.appActiveConns[appID]
		as.mu.Unlock()
		return n
	}
	if snap, ok := h.loadPeerNodeConns(context.Background(), nodeUID); ok {
		return snap.ByApp[appID]
	}
	return 0
}

type peerNodeConnsCache struct {
	Total int64         `json:"total"`
	ByApp map[int64]int `json:"by_app"`
}

func peerAgentMetaKey(nodeUID string) string {
	return "fnd:tunnel:meta:" + strings.TrimSpace(nodeUID)
}

func peerNodeConnsKey(nodeUID string) string {
	return "fnd:tunnel:conns:" + strings.TrimSpace(nodeUID)
}

func (h *Hub) syncPeerAgentRuntime(ctx context.Context, nodeUID string, meta AgentRuntimeMeta, totalConns int64, byApp map[int64]int) {
	rc := redisclient.Default()
	if rc == nil || !h.ClusterMode() {
		return
	}
	rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	pipe := rc.Pipeline()
	if meta.AgentVersion != "" || meta.BuildCommit != "" || meta.ClientIP != "" || len(meta.HostIPs) > 0 {
		if raw, err := json.Marshal(meta); err == nil {
			pipe.Set(rCtx, peerAgentMetaKey(nodeUID), raw, peerOwnerTTL)
		}
	}
	if rawC, err := json.Marshal(peerNodeConnsCache{Total: totalConns, ByApp: byApp}); err == nil {
		pipe.Set(rCtx, peerNodeConnsKey(nodeUID), rawC, peerOwnerTTL)
	}
	_, _ = pipe.Exec(rCtx)
}

func (h *Hub) loadPeerAgentMeta(ctx context.Context, nodeUID string) (AgentRuntimeMeta, bool) {
	rc := redisclient.Default()
	if rc == nil {
		return AgentRuntimeMeta{}, false
	}
	rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, err := rc.Get(rCtx, peerAgentMetaKey(nodeUID)).Bytes()
	if err != nil || len(raw) == 0 {
		return AgentRuntimeMeta{}, false
	}
	var out AgentRuntimeMeta
	if json.Unmarshal(raw, &out) != nil {
		return AgentRuntimeMeta{}, false
	}
	return out, true
}

func (h *Hub) loadPeerNodeConns(ctx context.Context, nodeUID string) (peerNodeConnsCache, bool) {
	rc := redisclient.Default()
	if rc == nil {
		return peerNodeConnsCache{}, false
	}
	rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, err := rc.Get(rCtx, peerNodeConnsKey(nodeUID)).Bytes()
	if err != nil || len(raw) == 0 {
		return peerNodeConnsCache{}, false
	}
	var out peerNodeConnsCache
	if json.Unmarshal(raw, &out) != nil {
		return peerNodeConnsCache{}, false
	}
	return out, true
}

// HostIPs 返回在线 Agent 上报的宿主机候选可达 IP 列表（自动将隧道来源 clientIP 置顶去重，多 Hub 下回落读取 Redis 共享缓存）。
func (h *Hub) HostIPs(nodeUID string) []string {
	var clientIP string
	var reported []string
	h.mu.RLock()
	as := h.sessions[nodeUID]
	h.mu.RUnlock()
	if as != nil && as.isAlive() {
		clientIP = as.clientIP
		as.mu.Lock()
		reported = append([]string(nil), as.hostIPs...)
		as.mu.Unlock()
	} else if meta, ok := h.loadPeerAgentMeta(context.Background(), nodeUID); ok {
		clientIP = meta.ClientIP
		reported = meta.HostIPs
	} else {
		return nil
	}

	out := make([]string, 0, len(reported)+1)
	seen := make(map[string]struct{}, len(reported)+1)
	add := func(ip string) {
		ip = strings.TrimSpace(ip)
		if ip == "" {
			return
		}
		if _, ok := seen[ip]; ok {
			return
		}
		seen[ip] = struct{}{}
		out = append(out, ip)
	}
	add(clientIP)
	for _, ip := range reported {
		add(ip)
	}
	return out
}

// IsAppHostedOnNode 判断指定节点当前会话是否已确认托管该应用。
// 若节点刚断电重启连上来，其 hostedApps 为空，网关据此触发首包自动重下发自愈。
func (h *Hub) IsAppHostedOnNode(nodeUID string, appID int64) bool {
	if appID <= 0 {
		return false
	}
	h.mu.RLock()
	as := h.sessions[nodeUID]
	h.mu.RUnlock()
	if as == nil {
		return false
	}
	as.mu.Lock()
	ok := as.hostedApps[appID]
	as.mu.Unlock()
	return ok
}

// OfflineSince 返回节点最近一次断线时间（若当前在线或未记录则返回零值）。
func (h *Hub) OfflineSince(nodeUID string) (time.Time, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if as, ok := h.sessions[nodeUID]; ok && as.isAlive() {
		return time.Time{}, false
	}
	ts, ok := h.offlineSince[nodeUID]
	return ts, ok
}

// HandleAgentConnect 处理 Agent 主动发起的 WebSocket 长连接握手。
func (h *Hub) HandleAgentConnect(r *ghttp.Request) {
	// 防爆破前置门禁：黑名单与联防封禁 IP 直接 403 秒拒，不穿透查库
	if _, dec := secguard.CheckTunnelAuthPrecheck(r.Context(), r.Request); dec != nil {
		r.Response.WriteHeader(dec.HTTPStatus)
		r.Response.WriteJson(ghttp.DefaultHandlerResponse{
			Code:    gcode.CodeNotAuthorized.Code(),
			Message: dec.Message,
		})
		return
	}
	var (
		nodeUID    = strings.TrimSpace(r.Header.Get("X-Agent-ID"))
		agentToken = strings.TrimSpace(r.Header.Get("X-Agent-Token"))
	)
	if nodeUID == "" || agentToken == "" {
		secguard.RecordAuthFailure(r.Context(), r.Request, "agent_missing_auth")
		r.Response.WriteHeader(http.StatusUnauthorized)
		r.Response.WriteJson(ghttp.DefaultHandlerResponse{
			Code:    gcode.CodeNotAuthorized.Code(),
			Message: "缺少 X-Agent-ID 或 X-Agent-Token 节点认证头",
		})
		return
	}

	h.mu.RLock()
	authFn := h.authFn
	h.mu.RUnlock()
	if authFn != nil {
		if err := authFn(r.Context(), nodeUID, agentToken); err != nil {
			secguard.RecordAuthFailure(r.Context(), r.Request, "agent_bad_token")
			r.Response.WriteHeader(http.StatusUnauthorized)
			r.Response.WriteJson(ghttp.DefaultHandlerResponse{
				Code:    gcode.CodeNotAuthorized.Code(),
				Message: err.Error(),
			})
			return
		}
	}

	respHdr, supportsGzip := TunnelCapabilityUpgradeHeader(r.Header)
	ws, err := h.upgrader.Upgrade(r.Response.Writer, r.Request, respHdr)
	if err != nil {
		g.Log().Errorf(r.Context(), "升级 Agent(%s) WebSocket 失败: %v", nodeUID, err)
		return
	}

	session, err := yamux.Client(WrapWebSocketConn(ws), NewYamuxConfig())
	if err != nil {
		_ = ws.Close()
		g.Log().Errorf(r.Context(), "建立 Agent(%s) yamux 会话失败: %v", nodeUID, err)
		return
	}

	as := &agentSession{
		nodeUID:          nodeUID,
		clientIP:         strings.TrimSpace(r.GetClientIp()),
		supportsGzip:     supportsGzip,
		session:          session,
		closed:           make(chan struct{}),
		hostedApps:       make(map[int64]bool),
		appDataEndpoints: make(map[int64]string),
	}

	// 若同节点已有旧连接，关闭旧连接再替换，避免僵尸会话堆积
	h.mu.Lock()
	if old, ok := h.sessions[nodeUID]; ok {
		_ = old.session.Close()
	}
	h.sessions[nodeUID] = as
	delete(h.offlineSince, nodeUID)
	hbCb := h.heartbeatCb
	discCb := h.disconnectCb
	connCb := h.connectCb
	h.mu.Unlock()

	// 上线后立即登记分布式归属并触发一次空心跳回调更新为 online 状态
	h.registerPeerOwner(context.Background(), nodeUID)
	if hbCb != nil {
		hbCb(context.Background(), nodeUID, HeartbeatPayload{})
	}
	if connCb != nil {
		go connCb(context.Background(), nodeUID)
	}

	// 阻塞监听 Agent 主动打开的心跳上报流，直到会话断开
	go h.acceptAgentStreams(as, hbCb)

	<-session.CloseChan()
	close(as.closed)

	h.mu.Lock()
	if cur, ok := h.sessions[nodeUID]; ok && cur == as {
		delete(h.sessions, nodeUID)
		h.offlineSince[nodeUID] = time.Now()
	}
	h.mu.Unlock()

	takenOver := h.unregisterPeerOwner(context.Background(), nodeUID)
	if !takenOver && discCb != nil {
		discCb(context.Background(), nodeUID)
	}
}

// acceptAgentStreams 接收 Agent 侧主动发来的心跳/状态上报控制流。
func (h *Hub) acceptAgentStreams(as *agentSession, hbCb HeartbeatCallback) {
	for {
		stream, err := as.session.AcceptStream()
		if err != nil {
			return
		}
		go func(st *yamux.Stream) {
			defer st.Close()
			env, err := ReadControlEnvelope(st)
			if err != nil {
				return
			}
			if env.Command == CmdHeartbeat {
				var hb HeartbeatPayload
				_ = json.Unmarshal(env.Payload, &hb)
				h.registerPeerOwner(context.Background(), as.nodeUID)
				if len(hb.HostIPs) > 0 {
					as.mu.Lock()
					as.hostIPs = append([]string(nil), hb.HostIPs...)
					as.mu.Unlock()
				}
				if hb.AgentVersion != "" || hb.BuildCommit != "" || hb.RunningImage != "" || hb.SelfUpdateMethod != "" || hb.SelfUpdateHint != "" || hb.DataProxyPort > 0 || hb.DataProxyURL != "" || hb.PGProxyPort > 0 || hb.RedisProxyPort > 0 || hb.DataProxyHost != "" {
					as.mu.Lock()
					if hb.AgentVersion != "" {
						as.meta.AgentVersion = strings.TrimSpace(hb.AgentVersion)
					}
					if hb.BuildCommit != "" {
						as.meta.BuildCommit = strings.TrimSpace(hb.BuildCommit)
					}
					if hb.RunningImage != "" {
						as.meta.RunningImage = strings.TrimSpace(hb.RunningImage)
					}
					as.meta.SelfUpdateCapable = hb.SelfUpdateCapable
					as.meta.SelfUpdateMethod = strings.TrimSpace(hb.SelfUpdateMethod)
					as.meta.SelfUpdateHint = strings.TrimSpace(hb.SelfUpdateHint)
					if hb.DataProxyPort > 0 {
						as.meta.DataProxyPort = hb.DataProxyPort
					}
					if strings.TrimSpace(hb.DataProxyURL) != "" {
						as.meta.DataProxyURL = strings.TrimRight(strings.TrimSpace(hb.DataProxyURL), "/")
					}
					if hb.PGProxyPort > 0 {
						as.meta.PGProxyPort = hb.PGProxyPort
					}
					if hb.RedisProxyPort > 0 {
						as.meta.RedisProxyPort = hb.RedisProxyPort
					}
					if strings.TrimSpace(hb.DataProxyHost) != "" {
						as.meta.DataProxyHost = strings.TrimSpace(hb.DataProxyHost)
					}
					as.mu.Unlock()
				}
				if len(hb.AppReplicas) > 0 {
					as.mu.Lock()
					for appID := range hb.AppReplicas {
						as.hostedApps[appID] = true
					}
					if len(hb.AppDataEndpoints) > 0 {
						if as.appDataEndpoints == nil {
							as.appDataEndpoints = make(map[int64]string, len(hb.AppDataEndpoints))
						}
						for appID, sum := range hb.AppDataEndpoints {
							as.appDataEndpoints[appID] = strings.TrimSpace(sum)
						}
					}
					as.mu.Unlock()
					h.mu.Lock()
					for appID, count := range hb.AppReplicas {
						h.replicas[appID] = count
					}
					h.mu.Unlock()
					h.syncPeerReplicas(context.Background(), hb.AppReplicas)
				} else if len(hb.AppDataEndpoints) > 0 {
					as.mu.Lock()
					if as.appDataEndpoints == nil {
						as.appDataEndpoints = make(map[int64]string, len(hb.AppDataEndpoints))
					}
					for appID, sum := range hb.AppDataEndpoints {
						as.hostedApps[appID] = true
						as.appDataEndpoints[appID] = strings.TrimSpace(sum)
					}
					as.mu.Unlock()
				}
				// 实时刷新本节点各应用活跃连接数与总连接数，供排空长连接等待与单副本保护查询
				var totalConns int64
				byApp := make(map[int64]int, len(hb.AppActiveConns))
				for appID, c := range hb.AppActiveConns {
					if c > 0 {
						byApp[appID] = c
						totalConns += int64(c)
					}
				}
				as.mu.Lock()
				as.appActiveConns = byApp
				as.totalActiveConns = totalConns
				curMeta := as.meta
				curMeta.ClientIP = as.clientIP
				curMeta.HostIPs = append([]string(nil), as.hostIPs...)
				as.mu.Unlock()
				h.syncPeerAgentRuntime(context.Background(), as.nodeUID, curMeta, totalConns, byApp)

				// 先回复心跳确认（集群模式下附带在线 Hub 列表供 Agent 自动故障转移）并释放 yamux 流，再执行主库状态落盘，
				// 避免磁盘短暂抖动导致 Agent 心跳 5s 超时或流堆积。
				_ = WriteControlResponseEnvelope(st, ControlEnvelope{
					ReqID:   env.ReqID,
					Command: CmdHeartbeat,
					Payload: h.BuildHeartbeatReplyPayload(context.Background()),
				}, as.supportsGzip)
				_ = st.Close()
				if hbCb != nil {
					hbCb(context.Background(), as.nodeUID, hb)
				}
				h.mu.RLock()
				verCb := h.versionCb
				h.mu.RUnlock()
				if verCb != nil && (curMeta.AgentVersion != "" || curMeta.BuildCommit != "") {
					go verCb(context.Background(), as.nodeUID, curMeta.AgentVersion, curMeta.BuildCommit, curMeta.SelfUpdateCapable)
				}
			}
		}(stream)
	}
}

// HasLocalSession 判断目标节点是否直连在本 Hub 实例的本地隧道表中。
func (h *Hub) HasLocalSession(nodeUID string) bool {
	h.mu.RLock()
	as, ok := h.sessions[nodeUID]
	h.mu.RUnlock()
	return ok && as.isAlive()
}

// LocalSessionLaneCount 返回目标节点当前在本实例上建立的并行数据通道数（便于监控与单元测试核验）。
func (h *Hub) LocalSessionLaneCount(nodeUID string) int {
	h.mu.RLock()
	as, ok := h.sessions[nodeUID]
	h.mu.RUnlock()
	if !ok || as == nil {
		return 0
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	n := 0
	for _, s := range as.dataSessions {
		if s != nil && !s.IsClosed() {
			n++
		}
	}
	if n == 0 && as.session != nil && !as.session.IsClosed() {
		return 1
	}
	return n
}

// OnlineLocalNodeUIDs 返回当前直连在本实例上的全部在线 Agent 节点 UID 列表。
func (h *Hub) OnlineLocalNodeUIDs() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]string, 0, len(h.sessions))
	for uid, as := range h.sessions {
		if as.isAlive() {
			out = append(out, uid)
		}
	}
	return out
}

// AttachExternalSession 供纯边缘网关挂接已完成鉴权的 Agent 并行数据隧道通道（支持同节点同时挂载多条 lane），
// 阻塞直至该通道断开后自动从池中精准摘除，仅当全部通道均断开时才标记节点离线。
func (h *Hub) AttachExternalSession(nodeUID, clientIP string, session *yamux.Session) {
	if session == nil {
		return
	}
	h.mu.Lock()
	as, exists := h.sessions[nodeUID]
	if !exists || as == nil {
		as = &agentSession{
			nodeUID:          nodeUID,
			clientIP:         strings.TrimSpace(clientIP),
			closed:           make(chan struct{}),
			hostedApps:       make(map[int64]bool),
			appDataEndpoints: make(map[int64]string),
		}
		h.sessions[nodeUID] = as
	}
	as.mu.Lock()
	if strings.TrimSpace(clientIP) != "" {
		as.clientIP = strings.TrimSpace(clientIP)
	}
	// 顺带清理池中残留的已关闭旧通道，防长时间重连切片膨胀
	live := make([]*yamux.Session, 0, len(as.dataSessions)+1)
	for _, s := range as.dataSessions {
		if s != nil && !s.IsClosed() {
			live = append(live, s)
		}
	}
	live = append(live, session)
	as.dataSessions = live
	as.mu.Unlock()
	delete(h.offlineSince, nodeUID)
	h.mu.Unlock()

	<-session.CloseChan()

	h.mu.Lock()
	if cur, ok := h.sessions[nodeUID]; ok && cur == as {
		as.mu.Lock()
		rem := make([]*yamux.Session, 0, len(as.dataSessions))
		for _, s := range as.dataSessions {
			if s != nil && s != session && !s.IsClosed() {
				rem = append(rem, s)
			}
		}
		as.dataSessions = rem
		stillAlive := (as.session != nil && !as.session.IsClosed()) || len(rem) > 0
		as.mu.Unlock()
		if !stillAlive {
			delete(h.sessions, nodeUID)
			h.offlineSince[nodeUID] = time.Now()
		}
	}
	h.mu.Unlock()
}

// IsOnline 判断指定节点当前是否在线（支持多副本跨 Hub 识别）。
func (h *Hub) IsOnline(nodeUID string) bool {
	if h.HasLocalSession(nodeUID) {
		return true
	}
	return h.FindNodeOwnerPeer(context.Background(), nodeUID) != ""
}

// GetAppReplicas 返回最近心跳上报的应用副本数（本地未命中时回落读取共享 Redis）。
func (h *Hub) GetAppReplicas(appID int64) int {
	val, _ := h.LookupAppReplicas(appID)
	return val
}

// LookupAppReplicas 返回应用副本数及是否已有实时运行态观测（区分“明确休眠为 0”与“刚重启尚未收到首次心跳”）。
func (h *Hub) LookupAppReplicas(appID int64) (int, bool) {
	if appID <= 0 {
		return 0, false
	}
	h.mu.RLock()
	val, ok := h.replicas[appID]
	h.mu.RUnlock()
	if ok {
		return val, true
	}
	if rc := redisclient.Default(); rc != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		raw, err := rc.Get(ctx, peerReplicasKey(appID)).Result()
		cancel()
		if err == nil {
			if n, convErr := strconv.Atoi(raw); convErr == nil {
				return n, true
			}
		}
	}
	return 0, false
}

// SetAppReplicasHint 在网关冷启动唤醒成功后立即写入运行副本提示，避免需等待下一次 10s 心跳才在列表中显示 running；
// 后续 Agent 真实心跳上报（含空闲缩容回 0）会自然覆盖该提示值。
func (h *Hub) SetAppReplicasHint(appID int64, replicas int) {
	if appID <= 0 || replicas < 0 {
		return
	}
	h.mu.Lock()
	h.replicas[appID] = replicas
	h.mu.Unlock()
	h.syncPeerReplicas(context.Background(), map[int64]int{appID: replicas})
}

// CallControl 向目标在线 Agent 发送一次控制指令并同步等待 JSON 回执（本地无连接时自动跨副本转发）。
func (h *Hub) CallControl(ctx context.Context, nodeUID, command string, payload any, out any) error {
	return h.CallControlWithTimeout(ctx, nodeUID, 30*time.Second, command, payload, out)
}

// CallControlWithTimeout 以指定超时向目标在线 Agent 发送控制指令（镜像拉取、自更新等长耗时操作使用）。
func (h *Hub) CallControlWithTimeout(ctx context.Context, nodeUID string, timeout time.Duration, command string, payload any, out any) error {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if h.HasLocalSession(nodeUID) {
		return h.callLocalControlWithTimeout(ctx, nodeUID, timeout, command, payload, out)
	}
	if peerURL := h.FindNodeOwnerPeer(ctx, nodeUID); peerURL != "" {
		return h.forwardControlToPeerWithTimeout(ctx, peerURL, nodeUID, timeout, command, payload, out)
	}
	return gerror.NewCode(gcode.CodeNotFound, "目标节点当前不在线："+nodeUID)
}

// CallSelfUpdate 向目标在线算力节点下发自更新指令（允许最长 210 秒用于拉取最新镜像与拉起 Helper）。
func (h *Hub) CallSelfUpdate(ctx context.Context, nodeUID string, req SelfUpdateRequest) (*SelfUpdateResult, error) {
	var res SelfUpdateResult
	if err := h.CallControlWithTimeout(ctx, nodeUID, 210*time.Second, CmdSelfUpdate, req, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (h *Hub) callLocalControl(ctx context.Context, nodeUID, command string, payload any, out any) error {
	return h.callLocalControlWithTimeout(ctx, nodeUID, 30*time.Second, command, payload, out)
}

func (h *Hub) callLocalControlWithTimeout(ctx context.Context, nodeUID string, timeout time.Duration, command string, payload any, out any) error {
	h.mu.RLock()
	as, ok := h.sessions[nodeUID]
	h.mu.RUnlock()
	if !ok || as.session == nil || as.session.IsClosed() {
		return gerror.NewCode(gcode.CodeNotFound, "目标节点当前不在线："+nodeUID)
	}
	if err := CallControlStreamWithOptions(ctx, as.session, timeout, command, payload, out, as.supportsGzip); err != nil {
		return gerror.Wrap(err, "Agent 控制指令执行失败")
	}
	return nil
}

// DialProxy 在目标节点并行数据隧道池中挑流数最少的健康通道打开流量代理流，并返回标准 net.Conn。
func (h *Hub) DialProxy(ctx context.Context, nodeUID string, hdr ProxyHeader) (net.Conn, error) {
	h.mu.RLock()
	as, ok := h.sessions[nodeUID]
	h.mu.RUnlock()
	if !ok {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标节点当前不在线："+nodeUID)
	}
	sess := as.pickDataSession()
	if sess == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标节点当前不在线："+nodeUID)
	}

	stream, err := sess.OpenStream()
	if err != nil {
		return nil, gerror.Wrap(err, "打开 Agent 流量隧道失败")
	}
	if err = writeProxyHeader(stream, hdr); err != nil {
		_ = stream.Close()
		return nil, gerror.Wrap(err, "写入流量路由头失败")
	}
	return stream, nil
}
