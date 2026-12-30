package edgegateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gorilla/websocket"
	"github.com/hashicorp/yamux"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/hostmetrics"
	"github.com/ayflying/fndeck/server/internal/selfupdate"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const gatewayHeartbeatFullSyncInterval = 5 * time.Minute

// HubClient 维护纯边缘网关到中心 Hub（/gateway/connect）的加密控制长连接，
// 接收全量/增量路由快照、联防封禁广播、排空指令，并承载排队上报与静态资源按需回源。
type HubClient struct {
	HubWSURL     string
	GatewayUID   string
	GatewayToken string
	Advertised   AdvertisedEndpoints
	Store        *Store
	AgentHub        *tunnel.Hub
	ActiveConns     func() int
	ActiveLongConns func() int
	QueueStats      func() (pending int, dropped int64)
	Updater         *selfupdate.Manager

	sampler  *hostmetrics.Sampler
	hubPool  *tunnel.HubEndpointPool
	capMu    sync.Mutex
	capCache selfupdate.Capability
	capAt    time.Time

	mu           sync.RWMutex
	session      *yamux.Session
	supportsGzip bool
}

// NewHubClient 创建边缘网关到 Hub 的控制面长连接客户端。
func NewHubClient(hubWSURL, gatewayUID, gatewayToken string, store *Store, agentHub *tunnel.Hub) *HubClient {
	trimmed := strings.TrimSpace(hubWSURL)
	return &HubClient{
		HubWSURL:     trimmed,
		GatewayUID:   strings.TrimSpace(gatewayUID),
		GatewayToken: strings.TrimSpace(gatewayToken),
		Store:        store,
		AgentHub:     agentHub,
		sampler:      hostmetrics.New(),
		hubPool:      tunnel.NewHubEndpointPool(trimmed, "/gateway/connect"),
	}
}

func (c *HubClient) ensureHubPool() *tunnel.HubEndpointPool {
	if c.hubPool == nil {
		c.hubPool = tunnel.NewHubEndpointPool(c.HubWSURL, "/gateway/connect")
	}
	return c.hubPool
}

// RunForever 持续维持与 Hub 的控制通道，断线时优先 300ms 快速故障转移至集群其他在线 Hub，
// 仅当一整轮全部候选 Hub 均不可达时按指数退避（1s → 最大 30s）自动重连，
// 重连期间边缘网关仍依靠本地内存快照与已连 Agent 隧道持续对外提供线上业务服务。
func (c *HubClient) RunForever(ctx context.Context) {
	pool := c.ensureHubPool()
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		targetURL, latency := pool.PickFastest(ctx)
		if targetURL == "" {
			targetURL = c.HubWSURL
		}
		start := time.Now()
		err := c.connectAndServe(ctx, targetURL, latency)
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > 30*time.Second {
			backoff = time.Second
		}
		fastRetry, nextTarget, total := pool.MarkFailure(targetURL)
		waitDur := backoff
		if fastRetry {
			waitDur = 300 * time.Millisecond
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "[%s] 边缘网关(%s) 与 Hub(%s) 控制通道断开：%v（%s，本地业务继续服务）\n",
				time.Now().Format("2006-01-02 15:04:05"), c.GatewayUID, targetURL, err, tunnel.FormatFailoverWait(fastRetry, nextTarget, total, backoff))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(waitDur):
			if !fastRetry && backoff < 30*time.Second {
				backoff *= 2
				if backoff > 30*time.Second {
					backoff = 30 * time.Second
				}
			}
		}
	}
}

func (c *HubClient) connectAndServe(ctx context.Context, targetURL string, latency time.Duration) error {
	header := http.Header{}
	header.Set("X-Gateway-ID", c.GatewayUID)
	header.Set("X-Gateway-Token", c.GatewayToken)
	c.Advertised.ApplyHandshakeHeaders(header, CollectAdvertisedHostIPs())
	tunnel.ApplyTunnelCapabilityHeader(header)

	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second}
	ws, resp, err := dialer.DialContext(ctx, targetURL, header)
	if err != nil {
		if resp != nil {
			snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
			_ = resp.Body.Close()
			return gerror.Wrapf(err, "连接 Hub 控制入口失败（HTTP %d %s）", resp.StatusCode, strings.TrimSpace(string(snippet)))
		}
		return gerror.Wrap(err, "连接 Hub 控制入口失败")
	}
	supportsGzip := resp != nil && tunnel.SupportsGzipCapability(resp.Header)

	session, err := yamux.Server(tunnel.WrapWebSocketConn(ws), tunnel.NewYamuxConfig())
	if err != nil {
		_ = ws.Close()
		return gerror.Wrap(err, "初始化边缘网关 yamux 会话失败")
	}
	defer func() {
		c.mu.Lock()
		if c.session == session {
			c.session = nil
			c.supportsGzip = false
		}
		c.mu.Unlock()
		_ = session.Close()
	}()

	c.mu.Lock()
	c.session = session
	c.supportsGzip = supportsGzip
	c.mu.Unlock()
	c.ensureHubPool().MarkConnected(targetURL, latency)

	fmt.Printf("[%s] 纯边缘网关已接入 Hub 中枢：gateway=%s, hub=%s, gzip=%v\n",
		time.Now().Format("2006-01-02 15:04:05"), c.GatewayUID, targetURL, supportsGzip)

	sessionCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// 连接建立后主动拉一次快照兜底并启动差量心跳循环（默认每 20 秒一次）
	go c.pullSnapshotSafe(sessionCtx)
	go c.heartbeatLoop(sessionCtx, session)
	go func() {
		<-ctx.Done()
		_ = session.Close()
	}()

	for {
		st, acceptErr := session.AcceptStream()
		if acceptErr != nil {
			return acceptErr
		}
		go c.handleHubStream(st, supportsGzip)
	}
}

type gwHeartbeatDeltaState struct {
	lastNodesHash  string
	lastStaticHash string
	lastFullSyncAt time.Time
}

func (s *gwHeartbeatDeltaState) slim(hb *tunnel.GatewayHeartbeatPayload, now time.Time) {
	if hb == nil {
		return
	}
	if len(hb.NodeUIDs) > 1 {
		sort.Strings(hb.NodeUIDs)
	}
	nodesHash := hashGatewayValue(hb.NodeUIDs)
	staticHash := hashGatewayValue([]any{
		hb.AdvertisedPublicURL,
		hb.AdvertisedAgentWSURL,
		hb.AdvertisedPeerURL,
		hb.ListenPort,
		hb.HostIPs,
	})
	forceFull := s.lastFullSyncAt.IsZero() || now.Sub(s.lastFullSyncAt) >= gatewayHeartbeatFullSyncInterval
	if forceFull {
		s.lastFullSyncAt = now
		s.lastNodesHash = nodesHash
		s.lastStaticHash = staticHash
		return
	}
	if nodesHash == s.lastNodesHash {
		hb.NodeUIDs = nil
		hb.NodeUIDsOmitted = true
	} else {
		s.lastNodesHash = nodesHash
	}
	if staticHash == s.lastStaticHash {
		hb.AdvertisedPublicURL = ""
		hb.AdvertisedAgentWSURL = ""
		hb.AdvertisedPeerURL = ""
		hb.ListenPort = 0
		hb.HostIPs = nil
	} else {
		s.lastStaticHash = staticHash
	}
}

func hashGatewayValue(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (c *HubClient) pullSnapshotSafe(ctx context.Context) {
	var snap tunnel.EdgeSnapshot
	if err := c.callHub(ctx, tunnel.GwCmdPullSnapshot, struct{}{}, &snap); err == nil && snap.Version > 0 {
		c.Store.ApplySnapshot(&snap)
	}
}

func (c *HubClient) heartbeatLoop(ctx context.Context, session *yamux.Session) {
	state := &gwHeartbeatDeltaState{}
	c.sendHeartbeat(ctx, state)
	ticker := time.NewTicker(tunnel.ResolveHeartbeatInterval())
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-session.CloseChan():
			return
		case <-ticker.C:
			c.sendHeartbeat(ctx, state)
		}
	}
}

func (c *HubClient) sendHeartbeat(ctx context.Context, state *gwHeartbeatDeltaState) {
	var nodeUIDs []string
	if c.AgentHub != nil {
		nodeUIDs = c.AgentHub.OnlineLocalNodeUIDs()
	}
	activeConns := 0
	if c.ActiveConns != nil {
		activeConns = c.ActiveConns()
	}
	activeLongConns := 0
	if c.ActiveLongConns != nil {
		activeLongConns = c.ActiveLongConns()
	}
	pendingLogs := 0
	var droppedLogs int64
	if c.QueueStats != nil {
		pendingLogs, droppedLogs = c.QueueStats()
	}
	metrics := c.sampler.Sample()
	if metrics == nil {
		metrics = map[string]any{}
	}
	ctrlStats := tunnel.SnapshotControlTrafficStats()
	metrics["control_tx_bytes"] = ctrlStats.TxBytes
	metrics["control_rx_bytes"] = ctrlStats.RxBytes

	hb := tunnel.GatewayHeartbeatPayload{
		Version:         consts.CurrentVersion(),
		BuildCommit:     consts.CurrentBuildCommit(),
		Arch:            runtime.GOARCH,
		Draining:        c.Store.IsDraining(),
		ConnectedAgents: len(nodeUIDs),
		ActiveConns:     activeConns,
		ActiveLongConns: activeLongConns,
		BlockedIPsCount: secguard.LocalBanCount(),
		PendingLogs:     pendingLogs,
		DroppedLogs:     droppedLogs,
		NodeUIDs:        nodeUIDs,
		Metrics:         metrics,
	}
	if c.Updater != nil {
		capInfo := c.cachedSelfUpdateCapability(ctx)
		hb.RunningImage = capInfo.RunningImage
		hb.SelfUpdateCapable = capInfo.Capable
		hb.SelfUpdateMethod = capInfo.Method
		hb.SelfUpdateHint = capInfo.Hint
	}
	c.Advertised.FillHeartbeat(&hb, CollectAdvertisedHostIPs())
	if state != nil {
		state.slim(&hb, time.Now())
	}
	hbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var reply tunnel.HeartbeatReply
	if err := c.callHub(hbCtx, tunnel.GwCmdHeartbeat, hb, &reply); err == nil && len(reply.HubPeers) > 0 {
		if changed, total := c.ensureHubPool().UpdateDiscovered(reply.HubPeers); changed {
			fmt.Printf("[%s] 边缘网关(%s) 已同步集群 Hub 候选列表（共 %d 个入口），断线将自动故障转移\n",
				time.Now().Format("2006-01-02 15:04:05"), c.GatewayUID, total)
		}
	}
}

func (c *HubClient) handleHubStream(st *yamux.Stream, supportsGzip bool) {
	defer st.Close()
	env, err := tunnel.ReadControlEnvelope(st)
	if err != nil {
		return
	}
	resp := tunnel.ControlEnvelope{
		ReqID:   env.ReqID,
		Command: env.Command,
	}
	switch env.Command {
	case tunnel.GwCmdSyncSnapshot:
		var snap tunnel.EdgeSnapshot
		if err = tunnel.ParseRawJSON(env.Payload, &snap); err != nil {
			resp.Error = "解析路由快照失败：" + err.Error()
		} else {
			c.Store.ApplySnapshot(&snap)
		}
	case tunnel.GwCmdSyncBanList:
		var banPayload secguard.BanSyncPayload
		if err = tunnel.ParseRawJSON(env.Payload, &banPayload); err != nil {
			resp.Error = "解析联防封禁名单失败：" + err.Error()
		} else {
			secguard.ApplySyncedBanList(banPayload)
		}
	case tunnel.GwCmdSetDraining:
		var req tunnel.SetDrainingPayload
		if err = tunnel.ParseRawJSON(env.Payload, &req); err != nil {
			resp.Error = "解析排空指令失败：" + err.Error()
		} else {
			c.Store.SetDraining(req.Draining)
		}
	case tunnel.GwCmdSelfUpdate:
		if c.Updater == nil {
			resp.Error = "当前边缘网关未启用远程自更新管理器"
		} else {
			var req tunnel.SelfUpdateRequest
			if err = tunnel.ParseRawJSON(env.Payload, &req); err != nil {
				resp.Error = "解析自更新指令失败：" + err.Error()
			} else if res, uErr := c.Updater.Trigger(context.Background(), req); uErr != nil {
				resp.Error = uErr.Error()
			} else if res != nil {
				resp.Payload, _ = json.Marshal(res)
			}
		}
	default:
		resp.Error = "边缘网关不支持的下行指令：" + env.Command
	}
	_ = tunnel.WriteControlResponseEnvelope(st, resp, supportsGzip)
}

func (c *HubClient) cachedSelfUpdateCapability(ctx context.Context) selfupdate.Capability {
	c.capMu.Lock()
	if !c.capAt.IsZero() && time.Since(c.capAt) < 60*time.Second {
		cached := c.capCache
		c.capMu.Unlock()
		return cached
	}
	c.capMu.Unlock()

	detectCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	capInfo := c.Updater.DetectCapability(detectCtx)
	cancel()

	c.capMu.Lock()
	c.capCache = capInfo
	c.capAt = time.Now()
	c.capMu.Unlock()
	return capInfo
}

func (c *HubClient) callHub(ctx context.Context, command string, payload any, out any) error {
	c.mu.RLock()
	sess := c.session
	allowGzip := c.supportsGzip
	c.mu.RUnlock()
	if sess == nil || sess.IsClosed() {
		return gerror.New("尚未连接至 Hub 中枢")
	}
	return tunnel.CallControlStreamWithOptions(ctx, sess, 8*time.Second, command, payload, out, allowGzip)
}

// SendBans 实现 ReporterSink：向 Hub 批量上报去重清洗封禁的恶意 IP。
func (c *HubClient) SendBans(ctx context.Context, bans []secguard.BanSyncEntry) error {
	return c.callHub(ctx, tunnel.GwCmdReportBans, tunnel.GatewayReportBansPayload{Bans: bans}, nil)
}

// SendLogs 实现 ReporterSink：向 Hub 排队消费池分片上报访问日志。
func (c *HubClient) SendLogs(ctx context.Context, logs []telemetry.EdgeLogItem) error {
	return c.callHub(ctx, tunnel.GwCmdReportLogs, tunnel.GatewayReportLogsPayload{Logs: logs}, nil)
}

// SendUsage 实现 ReporterSink：向 Hub 上报预聚合分钟统计与计费增量。
func (c *HubClient) SendUsage(ctx context.Context, payload tunnel.GatewayReportUsagePayload) error {
	return c.callHub(ctx, tunnel.GwCmdReportUsage, payload, nil)
}

// FetchStaticAsset 当本地 LRU 静态缓存未命中时，向 Hub 一次性拉取静态文件字节。
func (c *HubClient) FetchStaticAsset(ctx context.Context, appID int64, storageKey string) ([]byte, error) {
	var res tunnel.FetchStaticAssetResult
	if err := c.callHub(ctx, tunnel.GwCmdFetchStaticAsset, tunnel.FetchStaticAssetRequest{
		AppID:      appID,
		StorageKey: storageKey,
	}, &res); err != nil {
		return nil, err
	}
	return res.Data, nil
}

// EnsureHosted 请求 Hub 对刚重连的 Docker 节点执行一次应用版本自愈下发。
func (c *HubClient) EnsureHosted(ctx context.Context, appID int64, nodeUID string) error {
	return c.callHub(ctx, tunnel.GwCmdEnsureHosted, tunnel.EnsureHostedRequest{
		AppID:   appID,
		NodeUID: nodeUID,
	}, nil)
}
