package tunnel

import (
	"bufio"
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
	"github.com/google/uuid"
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

type gatewaySession struct {
	gatewayUID  string
	meta        AssignedGateway
	draining    bool
	clientIP    string
	session     *yamux.Session
	mu          sync.Mutex
	nodeUIDs    map[string]struct{}
	activeConns int
	closed      chan struct{}
}

// GatewayHub 维护 Hub 中枢与全部纯边缘 Gateway 的控制长连接，
// 负责自动向所有 Agent 调度分配边缘网关、推送路由快照、接收排队上报的日志/用量，
// 以及在 CC 攻击清洗后秒级向全网（全部 Gateway + 全部 Agent）广播封禁与解封名单。
type GatewayHub struct {
	mu           sync.RWMutex
	sessions     map[string]*gatewaySession
	agentHub     *Hub
	provider     GatewaySnapshotProvider
	upgrader     websocket.Upgrader
	schedVersion atomic.Int64

	// 联防封禁广播防抖队列：将高频清洗事件合批，避免 CC 洪峰引发广播风暴。
	banMu      sync.Mutex
	pendingBan map[string]secguard.BanSyncEntry
	pendingUnb map[string]struct{}
	banTimer   *time.Timer

	// 路由快照变更防抖定时器：高频修改配置/发布时合并为一次推送。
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
func NewGatewayHub(agentHub *Hub) *GatewayHub {
	if agentHub == nil {
		agentHub = DefaultHub()
	}
	return &GatewayHub{
		sessions:   make(map[string]*gatewaySession),
		agentHub:   agentHub,
		pendingBan: make(map[string]secguard.BanSyncEntry),
		pendingUnb: make(map[string]struct{}),
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool { return true },
		},
	}
}

// SetProvider 注入网关鉴权、快照构建、用量落库与回源业务处理器。
func (gh *GatewayHub) SetProvider(p GatewaySnapshotProvider) {
	gh.mu.Lock()
	gh.provider = p
	gh.mu.Unlock()
}

// OnlineGatewayUIDs 返回当前在线的边缘网关 UID 列表。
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

// PeerGatewayMap 返回当前每个 node_uid 对应的任意一台活跃边缘网关 PeerURL，供未直连网关一跳兜底。
func (gh *GatewayHub) PeerGatewayMap() map[string]string {
	gh.mu.RLock()
	defer gh.mu.RUnlock()
	out := make(map[string]string)
	for _, gs := range gh.sessions {
		if gs.session.IsClosed() || gs.draining {
			continue
		}
		peerURL := strings.TrimRight(strings.TrimSpace(gs.meta.PeerURL), "/")
		if peerURL == "" {
			continue
		}
		gs.mu.Lock()
		for nodeUID := range gs.nodeUIDs {
			if _, exists := out[nodeUID]; !exists {
				out[nodeUID] = peerURL
			}
		}
		gs.mu.Unlock()
	}
	return out
}

// HandleGatewayConnect 处理纯边缘 Gateway 主动发起的 WebSocket + yamux 控制长连接握手。
func (gh *GatewayHub) HandleGatewayConnect(r *ghttp.Request) {
	gwUID := strings.TrimSpace(r.Header.Get("X-Gateway-ID"))
	gwToken := strings.TrimSpace(r.Header.Get("X-Gateway-Token"))
	if gwUID == "" || gwToken == "" {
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

	ws, err := gh.upgrader.Upgrade(r.Response.Writer, r.Request, nil)
	if err != nil {
		g.Log().Errorf(r.Context(), "升级边缘网关(%s) WebSocket 失败: %v", gwUID, err)
		return
	}

	cfg := yamux.DefaultConfig()
	cfg.KeepAliveInterval = 15 * time.Second
	cfg.ConnectionWriteTimeout = 15 * time.Second
	session, err := yamux.Client(WrapWebSocketConn(ws), cfg)
	if err != nil {
		_ = ws.Close()
		g.Log().Errorf(r.Context(), "建立边缘网关(%s) yamux 会话失败: %v", gwUID, err)
		return
	}

	gs := &gatewaySession{
		gatewayUID: gwUID,
		meta:       meta,
		draining:   draining,
		clientIP:   strings.TrimSpace(r.GetClientIp()),
		session:    session,
		nodeUIDs:   make(map[string]struct{}),
		closed:     make(chan struct{}),
	}

	gh.mu.Lock()
	if old, ok := gh.sessions[gwUID]; ok {
		_ = old.session.Close()
	}
	gh.sessions[gwUID] = gs
	gh.mu.Unlock()

	// 上线后立即推送完整路由与联防封禁快照，并重新调度所有在线 Agent 自动接入新网关
	go func() {
		gh.pushSnapshotToGateway(gs)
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

	if provider != nil {
		provider.OnGatewayDisconnect(gwUID)
	}
	// 网关离线后立刻重新调度 Agent 摘除失效隧道
	go gh.ReconcileAllAgents(context.Background())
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
	br := bufio.NewReader(st)
	streamType, err := br.ReadByte()
	if err != nil || streamType != StreamTypeControl {
		return
	}
	var env ControlEnvelope
	if err = json.NewDecoder(br).Decode(&env); err != nil {
		return
	}

	resp := ControlEnvelope{
		ReqID:   env.ReqID,
		Command: env.Command,
	}

	gh.mu.RLock()
	provider := gh.provider
	gh.mu.RUnlock()

	switch env.Command {
	case GwCmdHeartbeat:
		var hb GatewayHeartbeatPayload
		_ = ParseRawJSON(env.Payload, &hb)
		gs.mu.Lock()
		gs.activeConns = hb.ActiveConns
		nextNodes := make(map[string]struct{}, len(hb.NodeUIDs))
		for _, uid := range hb.NodeUIDs {
			uid = strings.TrimSpace(uid)
			if uid != "" {
				nextNodes[uid] = struct{}{}
			}
		}
		gs.nodeUIDs = nextNodes
		gs.mu.Unlock()
		_ = json.NewEncoder(st).Encode(resp)
		_ = st.Close()
		if provider != nil {
			provider.OnGatewayHeartbeat(gs.gatewayUID, hb)
		}
		return

	case GwCmdPullSnapshot:
		if provider == nil {
			resp.Error = "Hub 尚未就绪快照提供器"
		} else if snap, sErr := provider.BuildEdgeSnapshot(gs.gatewayUID); sErr != nil {
			resp.Error = sErr.Error()
		} else {
			snap.PeerGateways = gh.PeerGatewayMap()
			resp.Payload, _ = json.Marshal(snap)
		}

	case GwCmdReportBans:
		var req GatewayReportBansPayload
		if err = ParseRawJSON(env.Payload, &req); err != nil {
			resp.Error = "解析联防封禁上报失败"
		} else if len(req.Bans) > 0 {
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

	_ = json.NewEncoder(st).Encode(resp)
}

func (gh *GatewayHub) callGateway(ctx context.Context, gs *gatewaySession, command string, payload any) error {
	if gs == nil || gs.session.IsClosed() {
		return gerror.New("目标边缘网关离线")
	}
	st, err := gs.session.OpenStream()
	if err != nil {
		return gerror.Wrap(err, "打开边缘网关下行控制流失败")
	}
	defer st.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = st.SetDeadline(deadline)
	} else {
		_ = st.SetDeadline(time.Now().Add(10 * time.Second))
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err = st.Write([]byte{StreamTypeControl}); err != nil {
		return err
	}
	if err = json.NewEncoder(st).Encode(ControlEnvelope{
		ReqID:   uuid.NewString(),
		Command: command,
		Payload: raw,
	}); err != nil {
		return err
	}
	var ack ControlEnvelope
	if err = json.NewDecoder(st).Decode(&ack); err != nil {
		return err
	}
	if ack.Error != "" {
		return gerror.New(ack.Error)
	}
	return nil
}

func (gh *GatewayHub) pushSnapshotToGateway(gs *gatewaySession) {
	gh.mu.RLock()
	provider := gh.provider
	gh.mu.RUnlock()
	if provider == nil || gs == nil {
		return
	}
	snap, err := provider.BuildEdgeSnapshot(gs.gatewayUID)
	if err != nil || snap == nil {
		return
	}
	snap.PeerGateways = gh.PeerGatewayMap()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	_ = gh.callGateway(ctx, gs, GwCmdSyncSnapshot, snap)
}

// ScheduleSnapshotBroadcast 防抖触发一次全网路由快照推送（应用发版、改域名、改限流或安全策略变更时调用）。
func (gh *GatewayHub) ScheduleSnapshotBroadcast() {
	gh.snapMu.Lock()
	defer gh.snapMu.Unlock()
	if gh.snapTimer != nil {
		gh.snapTimer.Reset(snapshotPushDebounce)
		return
	}
	gh.snapTimer = time.AfterFunc(snapshotPushDebounce, func() {
		gh.snapMu.Lock()
		gh.snapTimer = nil
		gh.snapMu.Unlock()
		gh.PushSnapshotToAll()
	})
}

// PushSnapshotToAll 立即向全部在线边缘网关并发推送最新路由与配置快照。
func (gh *GatewayHub) PushSnapshotToAll() {
	gh.mu.RLock()
	targets := make([]*gatewaySession, 0, len(gh.sessions))
	for _, gs := range gh.sessions {
		if !gs.session.IsClosed() {
			targets = append(targets, gs)
		}
	}
	gh.mu.RUnlock()
	for _, gs := range targets {
		go gh.pushSnapshotToGateway(gs)
	}
}

// SetGatewayDraining 更新网关排空状态并即时通知目标网关（/health 秒变 503）及重新调度 Agent。
func (gh *GatewayHub) SetGatewayDraining(gatewayUID string, draining bool) {
	gh.mu.Lock()
	gs := gh.sessions[gatewayUID]
	if gs != nil {
		gs.draining = draining
	}
	gh.mu.Unlock()
	if gs != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = gh.callGateway(ctx, gs, GwCmdSetDraining, SetDrainingPayload{Draining: draining})
		}()
	}
	go gh.ReconcileAllAgents(context.Background())
}

// UpdateGatewayMeta 在管理员编辑网关地址/权重/分组后同步更新内存会话元信息并重新调度 Agent。
func (gh *GatewayHub) UpdateGatewayMeta(meta AssignedGateway, draining bool) {
	gh.mu.Lock()
	if gs, ok := gh.sessions[meta.GatewayUID]; ok {
		gs.meta = meta
		gs.draining = draining
	}
	gh.mu.Unlock()
	go gh.ReconcileAllAgents(context.Background())
	gh.ScheduleSnapshotBroadcast()
}

// DisconnectGateway 主动断开并踢出指定网关（停用或删除时调用）。
func (gh *GatewayHub) DisconnectGateway(gatewayUID string) {
	gh.mu.Lock()
	gs := gh.sessions[gatewayUID]
	delete(gh.sessions, gatewayUID)
	gh.mu.Unlock()
	if gs != nil {
		_ = gs.session.Close()
	}
	go gh.ReconcileAllAgents(context.Background())
}

// EnqueueBanBroadcast 将新清洗封禁的 IP 压入防抖合批广播队列，秒级同步到全网所有 Gateway 与所有 Agent。
func (gh *GatewayHub) EnqueueBanBroadcast(entry secguard.BanSyncEntry) {
	ip := strings.TrimSpace(entry.IP)
	if ip == "" {
		return
	}
	gh.banMu.Lock()
	gh.pendingBan[ip] = entry
	delete(gh.pendingUnb, ip)
	gh.armBanBroadcastTimerLocked()
	gh.banMu.Unlock()
}

// EnqueueUnbanBroadcast 将管理员解封 IP（或 "*" 全部解封）压入防抖合批广播队列。
func (gh *GatewayHub) EnqueueUnbanBroadcast(targetIP string) {
	ip := strings.TrimSpace(targetIP)
	if ip == "" {
		return
	}
	gh.banMu.Lock()
	if ip == "*" {
		gh.pendingBan = make(map[string]secguard.BanSyncEntry)
	} else {
		delete(gh.pendingBan, ip)
	}
	gh.pendingUnb[ip] = struct{}{}
	gh.armBanBroadcastTimerLocked()
	gh.banMu.Unlock()
}

func (gh *GatewayHub) armBanBroadcastTimerLocked() {
	if gh.banTimer != nil {
		return
	}
	gh.banTimer = time.AfterFunc(banBroadcastDebounce, func() {
		gh.FlushBanBroadcastNow()
	})
}

// FlushBanBroadcastNow 立即冲刷待广播的封禁/解封批次至全部在线 Gateway 和全部在线 Agent。
func (gh *GatewayHub) FlushBanBroadcastNow() {
	gh.banMu.Lock()
	if gh.banTimer != nil {
		gh.banTimer.Stop()
		gh.banTimer = nil
	}
	if len(gh.pendingBan) == 0 && len(gh.pendingUnb) == 0 {
		gh.banMu.Unlock()
		return
	}
	payload := secguard.BanSyncPayload{
		Bans:   make([]secguard.BanSyncEntry, 0, len(gh.pendingBan)),
		Unbans: make([]string, 0, len(gh.pendingUnb)),
	}
	for _, b := range gh.pendingBan {
		payload.Bans = append(payload.Bans, b)
	}
	for ip := range gh.pendingUnb {
		payload.Unbans = append(payload.Unbans, ip)
	}
	gh.pendingBan = make(map[string]secguard.BanSyncEntry)
	gh.pendingUnb = make(map[string]struct{})
	gh.banMu.Unlock()

	gh.broadcastBanPayload(payload)
}

func (gh *GatewayHub) broadcastBanPayload(payload secguard.BanSyncPayload) {
	if len(payload.Bans) == 0 && len(payload.Unbans) == 0 && !payload.FullSync {
		return
	}
	// 1. 广播给所有在线边缘网关
	gh.mu.RLock()
	gateways := make([]*gatewaySession, 0, len(gh.sessions))
	for _, gs := range gh.sessions {
		if !gs.session.IsClosed() {
			gateways = append(gateways, gs)
		}
	}
	gh.mu.RUnlock()
	for _, gs := range gateways {
		go func(target *gatewaySession) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = gh.callGateway(ctx, target, GwCmdSyncBanList, payload)
		}(gs)
	}

	// 2. 同步广播给所有在线算力节点 Agent，彻底防止被清洗 IP 绕过或围攻算力节点
	if gh.agentHub != nil {
		for _, nodeUID := range gh.agentHub.OnlineLocalNodeUIDs() {
			go func(uid string) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = gh.agentHub.callLocalControl(ctx, uid, CmdSyncBanList, payload, nil)
			}(nodeUID)
		}
	}
}

// ComputeAssignedGateways 按权重与活跃连接数计算当前应分配给 Agent 的健康在线边缘网关清单。
func (gh *GatewayHub) ComputeAssignedGateways() []AssignedGateway {
	gh.mu.RLock()
	candidates := make([]*gatewaySession, 0, len(gh.sessions))
	for _, gs := range gh.sessions {
		if gs.session.IsClosed() || gs.draining {
			continue
		}
		if strings.TrimSpace(gs.meta.AgentWSURL) == "" {
			continue
		}
		candidates = append(candidates, gs)
	}
	gh.mu.RUnlock()

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].meta.Weight != candidates[j].meta.Weight {
			return candidates[i].meta.Weight > candidates[j].meta.Weight
		}
		if candidates[i].activeConns != candidates[j].activeConns {
			return candidates[i].activeConns < candidates[j].activeConns
		}
		return candidates[i].gatewayUID < candidates[j].gatewayUID
	})

	limit := defaultMaxGatewaysPerAgent
	if len(candidates) < limit {
		limit = len(candidates)
	}
	out := make([]AssignedGateway, 0, limit)
	for i := 0; i < limit; i++ {
		out = append(out, candidates[i].meta)
	}
	return out
}

// SyncAgentOnConnect 在算力节点 Agent 连上 Hub 时立刻下发最新边缘网关分配清单与当前全量联防封禁表。
func (gh *GatewayHub) SyncAgentOnConnect(ctx context.Context, nodeUID string) {
	if gh.agentHub == nil || strings.TrimSpace(nodeUID) == "" {
		return
	}
	gateways := gh.ComputeAssignedGateways()
	ver := gh.schedVersion.Add(1)
	_ = gh.agentHub.callLocalControl(ctx, nodeUID, CmdSyncGateways, SyncGatewaysPayload{
		Version:  ver,
		Gateways: gateways,
	}, nil)

	activeBans := secguard.SnapshotActiveBans(ctx)
	if len(activeBans) > 0 {
		_ = gh.agentHub.callLocalControl(ctx, nodeUID, CmdSyncBanList, secguard.BanSyncPayload{
			FullSync: true,
			Bans:     activeBans,
		}, nil)
	}
}

// ReconcileAllAgents 向全部在线 Agent 推送最新的边缘网关分配列表，实现网关扩容/排空/宕机后的自动切流。
func (gh *GatewayHub) ReconcileAllAgents(ctx context.Context) {
	if gh.agentHub == nil {
		return
	}
	gateways := gh.ComputeAssignedGateways()
	ver := gh.schedVersion.Add(1)
	payload := SyncGatewaysPayload{
		Version:  ver,
		Gateways: gateways,
	}
	for _, nodeUID := range gh.agentHub.OnlineLocalNodeUIDs() {
		go func(uid string) {
			cCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			_ = gh.agentHub.callLocalControl(cCtx, uid, CmdSyncGateways, payload, nil)
		}(nodeUID)
	}
}
