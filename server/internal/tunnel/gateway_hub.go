package tunnel

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gorilla/websocket"
	"github.com/hashicorp/yamux"

	"github.com/ayflying/fndeck/server/internal/service/secguard"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
)

const (
	defaultMaxGatewaysPerAgent = 4
	banBroadcastDebounce       = 800 * time.Millisecond
	snapshotPushDebounce       = 600 * time.Millisecond
)

// GatewayRuntimeMeta 保存内存中枢最近一次从在线边缘网关观测到的版本与自更新能力元信息。
type GatewayRuntimeMeta struct {
	Version           string
	BuildCommit       string
	RunningImage      string
	SelfUpdateCapable bool
	SelfUpdateMethod  string
	SelfUpdateHint    string
}

// gatewaySession 维护单台在线纯边缘网关的控制会话与运行态指标。
// 高频并发读取的 draining 与 activeConns 使用原子变量，避免调度与心跳读写产生数据竞争。
type gatewaySession struct {
	gatewayUID   string
	clientIP     string
	session      *yamux.Session
	supportsGzip bool
	draining        atomic.Bool
	activeConns     atomic.Int64
	activeLongConns atomic.Int64
	closed          chan struct{}

	mu           sync.RWMutex
	manualMeta   AssignedGateway           // 控制台 DB 人工配置（AgentWSURL / PeerURL 可留空）
	advertised   GatewayAdvertisedEndpoint // 网关握手头与心跳上报的编排地址及本机探测 IP
	meta         AssignedGateway           // 合并后的最终生效元信息（用于 Agent 调度与 Peer 兜底转发）
	metaSource   string                    // 生效地址来源：manual / reported / auto
	runtimeMeta  GatewayRuntimeMeta        // 网关上报的版本与自更新能力快照
	nodeUIDs     map[string]struct{}       // 该边缘网关最近心跳上报的已连 Agent 集合
	lastSnapHash string                    // 最近一次已成功下发给该网关的快照内容 SHA-256（防周期重复全量推送）
}

func (gs *gatewaySession) getMeta() AssignedGateway {
	gs.mu.RLock()
	m := gs.meta
	gs.mu.RUnlock()
	return m
}

// recomputeMetaLocked 在持有 gs.mu 写锁时重算最终生效地址，返回路由或调度关键参数是否发生变化。
func (gs *gatewaySession) recomputeMetaLocked() bool {
	next, source := ResolveEffectiveGatewayMeta(gs.manualMeta, gs.advertised, gs.clientIP)
	changed := gs.meta.AgentWSURL != next.AgentWSURL ||
		gs.meta.PeerURL != next.PeerURL ||
		gs.meta.Region != next.Region ||
		gs.meta.Weight != next.Weight ||
		gs.meta.MaxAgents != next.MaxAgents
	gs.meta = next
	gs.metaSource = source
	return changed
}

func (gs *gatewaySession) setManualMeta(m AssignedGateway) bool {
	gs.mu.Lock()
	gs.manualMeta = m
	changed := gs.recomputeMetaLocked()
	gs.mu.Unlock()
	return changed
}

func (gs *gatewaySession) updateAdvertised(adv GatewayAdvertisedEndpoint) (AssignedGateway, string, bool) {
	gs.mu.Lock()
	// 仅在心跳显式携带了编排地址、端口或本机网卡探测信息时覆盖，兼容未升级旧版边缘网关。
	if adv.PublicURL != "" || adv.AgentWSURL != "" || adv.PeerURL != "" || adv.ListenPort > 0 || len(adv.HostIPs) > 0 {
		gs.advertised = adv
	}
	changed := gs.recomputeMetaLocked()
	eff := gs.meta
	src := gs.metaSource
	gs.mu.Unlock()
	return eff, src, changed
}

func (gs *gatewaySession) endpointSnapshot() (effectiveWS, source, effectivePeer, reportedPublic string, hostIPs []string) {
	gs.mu.RLock()
	effectiveWS = gs.meta.AgentWSURL
	source = gs.metaSource
	effectivePeer = gs.meta.PeerURL
	reportedPublic = gs.advertised.PublicURL
	if len(gs.advertised.HostIPs) > 0 {
		hostIPs = append([]string(nil), gs.advertised.HostIPs...)
	}
	gs.mu.RUnlock()
	return
}

func (gs *gatewaySession) connectedCount() int {
	gs.mu.RLock()
	n := len(gs.nodeUIDs)
	gs.mu.RUnlock()
	return n
}

func (gs *gatewaySession) hasNode(nodeUID string) bool {
	gs.mu.RLock()
	_, ok := gs.nodeUIDs[nodeUID]
	gs.mu.RUnlock()
	return ok
}

// GatewayVersionCallback 在边缘网关携带版本与自更新能力心跳上报时触发，供自动更新引擎实现“重连即检版本”。
type GatewayVersionCallback func(ctx context.Context, gatewayUID, version, commit string, selfUpdateCapable bool)

// GatewayHub 维护 Hub 中枢与全部纯边缘 Gateway 的控制长连接，
// 调度策略拆分在 gateway_scheduler.go，全网联防广播拆分在 gateway_ban_bus.go，多副本转发拆分在 gateway_peer.go。
type GatewayHub struct {
	mu           sync.RWMutex
	sessions     map[string]*gatewaySession
	agentHub     *Hub
	provider     GatewaySnapshotProvider
	nodeRegionFn func(nodeUID string) string // 可选地域查询覆盖钩子（便于测试与扩展）
	versionCb    GatewayVersionCallback      // 可选版本上报回调（供自动更新重连触发检查）
	upgrader     websocket.Upgrader
	schedVersion atomic.Int64

	// 联防封禁广播防抖队列：合批高频清洗事件，防止 CC 洪峰引发广播风暴。
	banMu      sync.Mutex
	pendingBan map[string]secguard.BanSyncEntry
	pendingUnb map[string]struct{}
	banTimer   *time.Timer

	// 路由快照变更防抖定时器：高频改配置/发版时合并为一次全网快照推送。
	snapMu    sync.Mutex
	snapTimer *time.Timer
}

var (
	defaultGwHubOnce sync.Once
	defaultGwHubInst *GatewayHub
)

// DefaultGatewayHub 返回进程级全局边缘网关中枢调度实例。
func DefaultGatewayHub() *GatewayHub {
	defaultGwHubOnce.Do(func() {
		defaultGwHubInst = NewGatewayHub(DefaultHub())
	})
	return defaultGwHubInst
}

// NewGatewayHub 创建独立的边缘网关调度中枢实例（便于单元测试隔离）。
// schedVersion 以当前纳秒时间戳作为单调基线，确保 Hub 重启后版本号永不倒退，避免在线 Agent 丢弃新下发的网关分配清单。
func NewGatewayHub(agentHub *Hub) *GatewayHub {
	if agentHub == nil {
		agentHub = DefaultHub()
	}
	gh := &GatewayHub{
		sessions:   make(map[string]*gatewaySession),
		agentHub:   agentHub,
		pendingBan: make(map[string]secguard.BanSyncEntry),
		pendingUnb: make(map[string]struct{}),
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool { return true },
		},
	}
	gh.schedVersion.Store(time.Now().UnixNano())
	return gh
}

// SetProvider 注入网关鉴权、快照构建、用量落库与回源业务处理器。
func (gh *GatewayHub) SetProvider(p GatewaySnapshotProvider) {
	gh.mu.Lock()
	gh.provider = p
	gh.mu.Unlock()
}

// SetNodeRegionResolver 注入可选的算力节点地域查询函数（优先于 provider 的 NodeRegionResolver 实现）。
func (gh *GatewayHub) SetNodeRegionResolver(fn func(nodeUID string) string) {
	gh.mu.Lock()
	gh.nodeRegionFn = fn
	gh.mu.Unlock()
}

// SetVersionCallback 注册边缘网关版本心跳观测回调，用于重连后及时触发版本对账与防抖滚动升级。
func (gh *GatewayHub) SetVersionCallback(cb GatewayVersionCallback) {
	gh.mu.Lock()
	gh.versionCb = cb
	gh.mu.Unlock()
}

func (gh *GatewayHub) resolveNodeRegion(nodeUID string) string {
	gh.mu.RLock()
	fn := gh.nodeRegionFn
	p := gh.provider
	gh.mu.RUnlock()
	if fn != nil {
		return strings.ToLower(strings.TrimSpace(fn(nodeUID)))
	}
	if nr, ok := p.(NodeRegionResolver); ok {
		return strings.ToLower(strings.TrimSpace(nr.ResolveNodeRegion(nodeUID)))
	}
	return ""
}

// OnlineGatewayUIDs 返回当前在线的边缘网关 UID 列表（升序稳定输出）。
func (gh *GatewayHub) OnlineGatewayUIDs() []string {
	gh.mu.RLock()
	defer gh.mu.RUnlock()
	out := make([]string, 0, len(gh.sessions))
	for uid, gs := range gh.sessions {
		if !gs.session.IsClosed() {
			out = append(out, uid)
		}
	}
	sort.Strings(out)
	return out
}

// EffectiveEndpoint 返回指定在线边缘网关当前在内存中枢生效的地址与来源，供控制台即时回显。
func (gh *GatewayHub) EffectiveEndpoint(gatewayUID string) (effectiveWS, source, effectivePeer, reportedPublic string, hostIPs []string, ok bool) {
	gh.mu.RLock()
	gs := gh.sessions[strings.TrimSpace(gatewayUID)]
	gh.mu.RUnlock()
	if gs == nil || gs.session.IsClosed() {
		return "", "", "", "", nil, false
	}
	effectiveWS, source, effectivePeer, reportedPublic, hostIPs = gs.endpointSnapshot()
	return effectiveWS, source, effectivePeer, reportedPublic, hostIPs, true
}

// ConnectedNodeUIDs 返回当前实时会话中直连到指定边缘网关的算力节点 UID 列表（升序稳定输出）。
func (gh *GatewayHub) ConnectedNodeUIDs(gatewayUID string) []string {
	gh.mu.RLock()
	gs := gh.sessions[strings.TrimSpace(gatewayUID)]
	gh.mu.RUnlock()
	if gs == nil || gs.session == nil || gs.session.IsClosed() {
		return nil
	}
	gs.mu.RLock()
	out := make([]string, 0, len(gs.nodeUIDs))
	for uid := range gs.nodeUIDs {
		out = append(out, uid)
	}
	gs.mu.RUnlock()
	sort.Strings(out)
	return out
}

// IsOnline 判断指定边缘网关当前是否保持活跃控制长连接（多 Hub 集群下自动兼容远端副本）。
func (gh *GatewayHub) IsOnline(gatewayUID string) bool {
	uid := strings.TrimSpace(gatewayUID)
	if gh.hasLocalGatewaySession(uid) {
		return true
	}
	return gh.FindGatewayOwnerPeer(context.Background(), uid) != ""
}

// GatewayMeta 返回指定在线边缘网关最近一次心跳上报的版本与自更新能力（多 Hub 集群下回落读取 Redis 共享缓存）。
func (gh *GatewayHub) GatewayMeta(gatewayUID string) (GatewayRuntimeMeta, bool) {
	uid := strings.TrimSpace(gatewayUID)
	gh.mu.RLock()
	gs := gh.sessions[uid]
	gh.mu.RUnlock()
	if gs != nil && gs.session != nil && !gs.session.IsClosed() {
		gs.mu.RLock()
		rm := gs.runtimeMeta
		gs.mu.RUnlock()
		return rm, true
	}
	if rt, ok := gh.loadGatewayPeerRuntime(context.Background(), uid); ok {
		return rt.Meta, true
	}
	return GatewayRuntimeMeta{}, false
}

// GatewayActiveLongConns 返回目标在线边缘网关当前的活跃长连接数（如 WebSocket 游戏房间），多 Hub 下自动查共享缓存。
func (gh *GatewayHub) GatewayActiveLongConns(gatewayUID string) int64 {
	uid := strings.TrimSpace(gatewayUID)
	gh.mu.RLock()
	gs := gh.sessions[uid]
	gh.mu.RUnlock()
	if gs != nil && gs.session != nil && !gs.session.IsClosed() {
		return gs.activeLongConns.Load()
	}
	if rt, ok := gh.loadGatewayPeerRuntime(context.Background(), uid); ok {
		return rt.ActiveLongConns
	}
	return 0
}

// CallGatewayControl 向指定在线边缘网关发送下行控制指令并等待 JSON 回执（本地无会话时自动跨 Hub 副本转发）。
func (gh *GatewayHub) CallGatewayControl(ctx context.Context, gatewayUID string, timeout time.Duration, command string, payload any, out any) error {
	uid := strings.TrimSpace(gatewayUID)
	if gh.hasLocalGatewaySession(uid) {
		return gh.callLocalGatewayControl(ctx, uid, timeout, command, payload, out)
	}
	if peerURL := gh.FindGatewayOwnerPeer(ctx, uid); peerURL != "" {
		return gh.forwardGatewayControlToPeer(ctx, peerURL, uid, timeout, command, payload, out)
	}
	return gerror.NewCode(gcode.CodeNotFound, "目标边缘网关当前不在线："+uid)
}

// CallGatewaySelfUpdate 向目标在线边缘网关下发自更新指令（允许最长 210 秒用于镜像拉取与 Helper 启动）。
func (gh *GatewayHub) CallGatewaySelfUpdate(ctx context.Context, gatewayUID string, req SelfUpdateRequest) (*SelfUpdateResult, error) {
	var res SelfUpdateResult
	if err := gh.CallGatewayControl(ctx, gatewayUID, 210*time.Second, GwCmdSelfUpdate, req, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// PeerGatewayMap 返回每个 node_uid 对应的任意一台健康活跃边缘网关 PeerURL，供未直连网关一跳兜底。
// 显式排除 excludeGatewayUID（接收快照的网关自身），彻底杜绝刚断连窗口期的自环转发。
func (gh *GatewayHub) PeerGatewayMap(excludeGatewayUID string) map[string]string {
	excludeGatewayUID = strings.TrimSpace(excludeGatewayUID)
	gh.mu.RLock()
	sessions := make([]*gatewaySession, 0, len(gh.sessions))
	for _, gs := range gh.sessions {
		if gs.gatewayUID == excludeGatewayUID {
			continue
		}
		if !gs.session.IsClosed() && !gs.draining.Load() {
			sessions = append(sessions, gs)
		}
	}
	gh.mu.RUnlock()

	out := make(map[string]string)
	for _, gs := range sessions {
		peerURL := strings.TrimRight(strings.TrimSpace(gs.getMeta().PeerURL), "/")
		if peerURL == "" {
			continue
		}
		gs.mu.RLock()
		for nodeUID := range gs.nodeUIDs {
			if _, exists := out[nodeUID]; !exists {
				out[nodeUID] = peerURL
			}
		}
		gs.mu.RUnlock()
	}
	return out
}

// HandleGatewayConnect 处理纯边缘 Gateway 主动发起的 WebSocket + yamux 控制长连接握手。
func (gh *GatewayHub) HandleGatewayConnect(r *ghttp.Request) {
	// 防爆破前置门禁：黑名单与联防封禁 IP 直接 403 拒绝，禁止穿透查询数据库
	if _, dec := secguard.CheckTunnelAuthPrecheck(r.Context(), r.Request); dec != nil {
		r.Response.WriteHeader(dec.HTTPStatus)
		r.Response.WriteJson(ghttp.DefaultHandlerResponse{
			Code:    gcode.CodeNotAuthorized.Code(),
			Message: dec.Message,
		})
		return
	}
	gwUID := strings.TrimSpace(r.Header.Get("X-Gateway-ID"))
	gwToken := strings.TrimSpace(r.Header.Get("X-Gateway-Token"))
	if gwUID == "" || gwToken == "" {
		secguard.RecordAuthFailure(r.Context(), r.Request, "gateway_missing_auth")
		r.Response.WriteHeader(http.StatusUnauthorized)
		r.Response.WriteJson(ghttp.DefaultHandlerResponse{
			Code:    gcode.CodeNotAuthorized.Code(),
			Message: "缺少 X-Gateway-ID 或 X-Gateway-Token 边缘网关认证头",
		})
		return
	}

	gh.mu.RLock()
	provider := gh.provider
	gh.mu.RUnlock()

	meta := AssignedGateway{GatewayUID: gwUID}
	draining := false
	if provider != nil {
		verifiedMeta, isDraining, err := provider.VerifyGatewayCredentials(r.Context(), gwUID, gwToken)
		if err != nil {
			secguard.RecordAuthFailure(r.Context(), r.Request, "gateway_bad_token")
			r.Response.WriteHeader(http.StatusUnauthorized)
			r.Response.WriteJson(ghttp.DefaultHandlerResponse{
				Code:    gcode.CodeNotAuthorized.Code(),
				Message: err.Error(),
			})
			return
		}
		if verifiedMeta != nil {
			meta = *verifiedMeta
		}
		draining = isDraining
	}

	respHdr, supportsGzip := TunnelCapabilityUpgradeHeader(r.Header)
	ws, err := gh.upgrader.Upgrade(r.Response.Writer, r.Request, respHdr)
	if err != nil {
		g.Log().Errorf(r.Context(), "升级边缘网关(%s) WebSocket 失败: %v", gwUID, err)
		return
	}
	session, err := yamux.Client(WrapWebSocketConn(ws), NewYamuxConfig())
	if err != nil {
		_ = ws.Close()
		g.Log().Errorf(r.Context(), "建立边缘网关(%s) yamux 会话失败: %v", gwUID, err)
		return
	}

	clientIP := secguard.ExtractRealClientIP(r.Request)
	if clientIP == "" {
		clientIP = strings.TrimSpace(r.GetClientIp())
	}
	gs := &gatewaySession{
		gatewayUID:   gwUID,
		manualMeta:   meta,
		advertised:   ParseGatewayAdvertisedHeaders(r.Header),
		clientIP:     clientIP,
		session:      session,
		supportsGzip: supportsGzip,
		nodeUIDs:     make(map[string]struct{}),
		closed:       make(chan struct{}),
	}
	gs.recomputeMetaLocked()
	gs.draining.Store(draining)

	gh.mu.Lock()
	if old, ok := gh.sessions[gwUID]; ok {
		_ = old.session.Close()
	}
	gh.sessions[gwUID] = gs
	gh.mu.Unlock()
	gh.registerGatewayPeer(context.Background(), gs)

	// 上线后立即强制推送完整路由与联防封禁快照，并重新调度所有在线 Agent 自动接入新网关
	go func() {
		gh.pushSnapshotToGateway(gs, true)
		gh.ReconcileAllAgents(context.Background())
	}()

	go gh.acceptGatewayStreams(gs)

	<-session.CloseChan()
	close(gs.closed)

	gh.mu.Lock()
	if cur, ok := gh.sessions[gwUID]; ok && cur == gs {
		delete(gh.sessions, gwUID)
	}
	gh.mu.Unlock()

	takenOver := gh.unregisterGatewayPeer(context.Background(), gwUID)
	if !takenOver && provider != nil {
		provider.OnGatewayDisconnect(gwUID)
	}
	// 网关离线后立刻通知在线 Agent 摘除失效隧道
	if !takenOver {
		go gh.ReconcileAllAgents(context.Background())
	}
}

func (gh *GatewayHub) acceptGatewayStreams(gs *gatewaySession) {
	for {
		stream, err := gs.session.AcceptStream()
		if err != nil {
			return
		}
		go gh.handleGatewayStream(gs, stream)
	}
}

func (gh *GatewayHub) handleGatewayStream(gs *gatewaySession, st *yamux.Stream) {
	defer st.Close()
	env, err := ReadControlEnvelope(st)
	if err != nil {
		return
	}

	resp := ControlEnvelope{ReqID: env.ReqID, Command: env.Command}
	gh.mu.RLock()
	provider := gh.provider
	gh.mu.RUnlock()

	switch env.Command {
	case GwCmdHeartbeat:
		var hb GatewayHeartbeatPayload
		_ = ParseRawJSON(env.Payload, &hb)
		gs.activeConns.Store(int64(hb.ActiveConns))
		gs.activeLongConns.Store(int64(hb.ActiveLongConns))
		if hb.NodeUIDsOmitted {
			// 网关差量心跳省略未变化的 NodeUIDs 时，从内存会话回填给指标持久化，避免误清空已连节点表
			gs.mu.RLock()
			if len(gs.nodeUIDs) > 0 {
				cached := make([]string, 0, len(gs.nodeUIDs))
				for uid := range gs.nodeUIDs {
					cached = append(cached, uid)
				}
				sort.Strings(cached)
				hb.NodeUIDs = cached
			}
			gs.mu.RUnlock()
		} else {
			nextNodes := make(map[string]struct{}, len(hb.NodeUIDs))
			for _, uid := range hb.NodeUIDs {
				if uid = strings.TrimSpace(uid); uid != "" {
					nextNodes[uid] = struct{}{}
				}
			}
			gs.mu.Lock()
			gs.nodeUIDs = nextNodes
			gs.mu.Unlock()
		}
		effMeta, effSource, endpointChanged := gs.updateAdvertised(GatewayAdvertisedEndpoint{
			PublicURL:  strings.TrimRight(strings.TrimSpace(hb.AdvertisedPublicURL), "/"),
			AgentWSURL: strings.TrimSpace(hb.AdvertisedAgentWSURL),
			PeerURL:    strings.TrimRight(strings.TrimSpace(hb.AdvertisedPeerURL), "/"),
			ListenPort: hb.ListenPort,
			HostIPs:    hb.HostIPs,
		})
		if hb.Metrics == nil {
			hb.Metrics = map[string]any{}
		}
		if effMeta.AgentWSURL != "" {
			hb.Metrics["effective_agent_ws_url"] = effMeta.AgentWSURL
		}
		if effSource != "" {
			hb.Metrics["agent_ws_source"] = effSource
		}
		if effMeta.PeerURL != "" {
			hb.Metrics["effective_peer_url"] = effMeta.PeerURL
		}
		if pub := strings.TrimRight(strings.TrimSpace(hb.AdvertisedPublicURL), "/"); pub != "" {
			hb.Metrics["reported_public_url"] = pub
		}
		hb.Metrics["active_long_conns"] = hb.ActiveLongConns
		if len(hb.HostIPs) > 0 {
			hb.Metrics["host_ips"] = hb.HostIPs
		}
		if hb.Version != "" || hb.BuildCommit != "" || hb.RunningImage != "" || hb.SelfUpdateMethod != "" || hb.SelfUpdateHint != "" {
			gs.mu.Lock()
			if hb.Version != "" {
				gs.runtimeMeta.Version = strings.TrimSpace(hb.Version)
			}
			if hb.BuildCommit != "" {
				gs.runtimeMeta.BuildCommit = strings.TrimSpace(hb.BuildCommit)
			}
			if hb.RunningImage != "" {
				gs.runtimeMeta.RunningImage = strings.TrimSpace(hb.RunningImage)
			}
			gs.runtimeMeta.SelfUpdateCapable = hb.SelfUpdateCapable
			gs.runtimeMeta.SelfUpdateMethod = strings.TrimSpace(hb.SelfUpdateMethod)
			gs.runtimeMeta.SelfUpdateHint = strings.TrimSpace(hb.SelfUpdateHint)
			gs.mu.Unlock()
		}
		if v := strings.TrimSpace(hb.BuildCommit); v != "" {
			hb.Metrics["_build_commit"] = v
		}
		if v := strings.TrimSpace(hb.RunningImage); v != "" {
			hb.Metrics["_running_image"] = v
		}
		if hb.SelfUpdateMethod != "" || hb.SelfUpdateCapable || hb.SelfUpdateHint != "" {
			hb.Metrics["_self_update_capable"] = hb.SelfUpdateCapable
			hb.Metrics["_self_update_method"] = strings.TrimSpace(hb.SelfUpdateMethod)
			hb.Metrics["_self_update_hint"] = strings.TrimSpace(hb.SelfUpdateHint)
		}
		// 先回执释放流（集群模式下附带在线 Hub 列表供边缘网关自动故障转移）再异步持久化，避免主库抖动拖慢网关心跳
		if gh.agentHub != nil {
			resp.Payload = gh.agentHub.BuildHeartbeatReplyPayload(context.Background())
		}
		_ = WriteControlResponseEnvelope(st, resp, gs.supportsGzip)
		_ = st.Close()
		gh.registerGatewayPeer(context.Background(), gs)
		if provider != nil {
			provider.OnGatewayHeartbeat(gs.gatewayUID, hb)
		}
		gh.mu.RLock()
		verCb := gh.versionCb
		gh.mu.RUnlock()
		if verCb != nil {
			gs.mu.RLock()
			rm := gs.runtimeMeta
			gs.mu.RUnlock()
			if rm.Version != "" || rm.BuildCommit != "" {
				go verCb(context.Background(), gs.gatewayUID, rm.Version, rm.BuildCommit, rm.SelfUpdateCapable)
			}
		}
		if endpointChanged {
			go gh.ReconcileAllAgents(context.Background())
			gh.ScheduleSnapshotBroadcast()
		}
		return

	case GwCmdPullSnapshot:
		if provider == nil {
			resp.Error = "Hub 尚未就绪快照提供器"
		} else if snap, sErr := provider.BuildEdgeSnapshot(gs.gatewayUID); sErr != nil {
			resp.Error = sErr.Error()
		} else {
			snap.PeerGateways = gh.PeerGatewayMap(gs.gatewayUID)
			snap.PeerSecret = DeriveEdgePeerSecret()
			if hash := ComputeEdgeSnapshotHash(snap); hash != "" {
				gs.mu.Lock()
				gs.lastSnapHash = hash
				gs.mu.Unlock()
			}
			resp.Payload, _ = json.Marshal(snap)
		}

	case GwCmdReportBans:
		var req GatewayReportBansPayload
		if err = ParseRawJSON(env.Payload, &req); err != nil {
			resp.Error = "解析联防封禁上报失败"
		} else {
			for _, b := range req.Bans {
				if b.SourceGateway == "" {
					b.SourceGateway = gs.gatewayUID
				}
				if normalized, ok := secguard.IngestEdgeBan(context.Background(), b); ok {
					gh.EnqueueBanBroadcast(normalized)
				}
			}
		}

	case GwCmdReportLogs:
		var req GatewayReportLogsPayload
		if err = ParseRawJSON(env.Payload, &req); err != nil {
			resp.Error = "解析边缘日志批次失败"
		} else if len(req.Logs) > 0 {
			accepted, dropped := telemetry.Default().IngestEdgeLogs(req.Logs)
			resp.Payload, _ = json.Marshal(map[string]int{"accepted": accepted, "dropped": dropped})
		}

	case GwCmdReportUsage:
		var req GatewayReportUsagePayload
		if err = ParseRawJSON(env.Payload, &req); err != nil {
			resp.Error = "解析边缘用量预聚合批次失败"
		} else {
			if len(req.Minutes) > 0 {
				telemetry.Default().IngestEdgeMinuteStats(req.Minutes)
			}
			if provider != nil && len(req.Usage) > 0 {
				provider.OnEdgeUsageReport(gs.gatewayUID, req)
			}
		}

	case GwCmdFetchStaticAsset:
		var req FetchStaticAssetRequest
		if err = ParseRawJSON(env.Payload, &req); err != nil {
			resp.Error = "解析静态资源回源参数失败"
		} else if provider == nil {
			resp.Error = "静态资源回源服务未就绪"
		} else if data, fErr := provider.FetchStaticAsset(req.AppID, req.StorageKey); fErr != nil {
			resp.Error = fErr.Error()
		} else {
			resp.Payload, _ = json.Marshal(FetchStaticAssetResult{Data: data})
		}

	case GwCmdEnsureHosted:
		var req EnsureHostedRequest
		if err = ParseRawJSON(env.Payload, &req); err != nil {
			resp.Error = "解析自愈请求参数失败"
		} else if provider != nil {
			if hErr := provider.EnsureDockerNodeHosted(req.AppID, req.NodeUID); hErr != nil {
				resp.Error = hErr.Error()
			}
		}

	default:
		resp.Error = "未知边缘网关控制指令：" + env.Command
	}

	_ = WriteControlResponseEnvelope(st, resp, gs.supportsGzip)
}

func (gh *GatewayHub) callGateway(ctx context.Context, gs *gatewaySession, command string, payload any) error {
	if gs == nil {
		return nil
	}
	return CallControlStreamWithOptions(ctx, gs.session, 10*time.Second, command, payload, nil, gs.supportsGzip)
}
