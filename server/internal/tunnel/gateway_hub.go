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

// gatewaySession 维护单台在线纯边缘网关的控制会话与运行态指标。
// 高频并发读取的 draining 与 activeConns 使用原子变量，避免调度与心跳读写产生数据竞争。
type gatewaySession struct {
	gatewayUID  string
	clientIP    string
	session     *yamux.Session
	draining    atomic.Bool
	activeConns atomic.Int64
	closed      chan struct{}

	mu       sync.RWMutex
	meta     AssignedGateway
	nodeUIDs map[string]struct{} // 该边缘网关最近心跳上报的已连 Agent 集合
}

func (gs *gatewaySession) getMeta() AssignedGateway {
	gs.mu.RLock()
	m := gs.meta
	gs.mu.RUnlock()
	return m
}

func (gs *gatewaySession) setMeta(m AssignedGateway) {
	gs.mu.Lock()
	gs.meta = m
	gs.mu.Unlock()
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

// GatewayHub 维护 Hub 中枢与全部纯边缘 Gateway 的控制长连接，
// 调度策略拆分在 gateway_scheduler.go，全网联防广播拆分在 gateway_ban_bus.go。
type GatewayHub struct {
	mu           sync.RWMutex
	sessions     map[string]*gatewaySession
	agentHub     *Hub
	provider     GatewaySnapshotProvider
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

	ws, err := gh.upgrader.Upgrade(r.Response.Writer, r.Request, nil)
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

	gs := &gatewaySession{
		gatewayUID: gwUID,
		meta:       meta,
		clientIP:   strings.TrimSpace(r.GetClientIp()),
		session:    session,
		nodeUIDs:   make(map[string]struct{}),
		closed:     make(chan struct{}),
	}
	gs.draining.Store(draining)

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
	// 网关离线后立刻通知在线 Agent 摘除失效隧道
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
		nextNodes := make(map[string]struct{}, len(hb.NodeUIDs))
		for _, uid := range hb.NodeUIDs {
			if uid = strings.TrimSpace(uid); uid != "" {
				nextNodes[uid] = struct{}{}
			}
		}
		gs.mu.Lock()
		gs.nodeUIDs = nextNodes
		gs.mu.Unlock()
		// 先回执释放流再异步持久化，避免主库抖动拖慢网关心跳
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
			snap.PeerGateways = gh.PeerGatewayMap(gs.gatewayUID)
			snap.PeerSecret = DeriveEdgePeerSecret()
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

	_ = json.NewEncoder(st).Encode(resp)
}

func (gh *GatewayHub) callGateway(ctx context.Context, gs *gatewaySession, command string, payload any) error {
	if gs == nil {
		return nil
	}
	return CallControlStream(ctx, gs.session, 10*time.Second, command, payload, nil)
}
