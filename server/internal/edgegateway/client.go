package edgegateway

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/hashicorp/yamux"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/hostmetrics"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// HubClient 维护纯边缘网关到中心 Hub（/gateway/connect）的加密控制长连接，
// 接收全量/增量路由快照、联防封禁广播、排空指令，并承载排队上报与静态资源按需回源。
type HubClient struct {
	HubWSURL     string
	GatewayUID   string
	GatewayToken string
	Store        *Store
	AgentHub     *tunnel.Hub
	ActiveConns  func() int
	QueueStats   func() (pending int, dropped int64)

	sampler *hostmetrics.Sampler

	mu      sync.RWMutex
	session *yamux.Session
}

// NewHubClient 创建边缘网关到 Hub 的控制面长连接客户端。
func NewHubClient(hubWSURL, gatewayUID, gatewayToken string, store *Store, agentHub *tunnel.Hub) *HubClient {
	return &HubClient{
		HubWSURL:     strings.TrimSpace(hubWSURL),
		GatewayUID:   strings.TrimSpace(gatewayUID),
		GatewayToken: strings.TrimSpace(gatewayToken),
		Store:        store,
		AgentHub:     agentHub,
		sampler:      hostmetrics.New(),
	}
}

// RunForever 持续维持与 Hub 的控制通道，断线后按指数退避（1s → 最大 30s）自动重连，
// 重连期间边缘网关仍依靠本地内存快照与已连 Agent 隧道持续对外提供线上业务服务。
func (c *HubClient) RunForever(ctx context.Context) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		start := time.Now()
		err := c.connectAndServe(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > 30*time.Second {
			backoff = time.Second
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "[%s] 边缘网关(%s) 与 Hub 控制通道断开：%v（%s 后自动重连，本地业务继续服务）\n",
				time.Now().Format("2006-01-02 15:04:05"), c.GatewayUID, err, backoff)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
			if backoff < 30*time.Second {
				backoff *= 2
				if backoff > 30*time.Second {
					backoff = 30 * time.Second
				}
			}
		}
	}
}

func (c *HubClient) connectAndServe(ctx context.Context) error {
	header := http.Header{}
	header.Set("X-Gateway-ID", c.GatewayUID)
	header.Set("X-Gateway-Token", c.GatewayToken)

	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second}
	ws, resp, err := dialer.DialContext(ctx, c.HubWSURL, header)
	if err != nil {
		if resp != nil {
			snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
			_ = resp.Body.Close()
			return gerror.Wrapf(err, "连接 Hub 控制入口失败（HTTP %d %s）", resp.StatusCode, strings.TrimSpace(string(snippet)))
		}
		return gerror.Wrap(err, "连接 Hub 控制入口失败")
	}

	cfg := yamux.DefaultConfig()
	cfg.KeepAliveInterval = 15 * time.Second
	cfg.ConnectionWriteTimeout = 15 * time.Second
	session, err := yamux.Server(tunnel.WrapWebSocketConn(ws), cfg)
	if err != nil {
		_ = ws.Close()
		return gerror.Wrap(err, "初始化边缘网关 yamux 会话失败")
	}
	defer func() {
		c.mu.Lock()
		if c.session == session {
			c.session = nil
		}
		c.mu.Unlock()
		_ = session.Close()
	}()

	c.mu.Lock()
	c.session = session
	c.mu.Unlock()

	fmt.Printf("[%s] 纯边缘网关已接入 Hub 中枢：gateway=%s, hub=%s\n",
		time.Now().Format("2006-01-02 15:04:05"), c.GatewayUID, c.HubWSURL)

	sessionCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// 连接建立后主动拉一次快照兜底并启动 10 秒心跳循环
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
		go c.handleHubStream(st)
	}
}

func (c *HubClient) pullSnapshotSafe(ctx context.Context) {
	var snap tunnel.EdgeSnapshot
	if err := c.callHub(ctx, tunnel.GwCmdPullSnapshot, struct{}{}, &snap); err == nil && snap.Version > 0 {
		c.Store.ApplySnapshot(&snap)
	}
}

func (c *HubClient) heartbeatLoop(ctx context.Context, session *yamux.Session) {
	c.sendHeartbeat(ctx)
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-session.CloseChan():
			return
		case <-ticker.C:
			c.sendHeartbeat(ctx)
		}
	}
}

func (c *HubClient) sendHeartbeat(ctx context.Context) {
	var nodeUIDs []string
	if c.AgentHub != nil {
		nodeUIDs = c.AgentHub.OnlineLocalNodeUIDs()
	}
	activeConns := 0
	if c.ActiveConns != nil {
		activeConns = c.ActiveConns()
	}
	pendingLogs := 0
	var droppedLogs int64
	if c.QueueStats != nil {
		pendingLogs, droppedLogs = c.QueueStats()
	}
	hb := tunnel.GatewayHeartbeatPayload{
		Version:         consts.CurrentVersion(),
		Arch:            runtime.GOARCH,
		Draining:        c.Store.IsDraining(),
		ConnectedAgents: len(nodeUIDs),
		ActiveConns:     activeConns,
		BlockedIPsCount: secguard.LocalBanCount(),
		PendingLogs:     pendingLogs,
		DroppedLogs:     droppedLogs,
		NodeUIDs:        nodeUIDs,
		Metrics:         c.sampler.Sample(),
	}
	hbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_ = c.callHub(hbCtx, tunnel.GwCmdHeartbeat, hb, nil)
}

func (c *HubClient) handleHubStream(st *yamux.Stream) {
	defer st.Close()
	br := bufio.NewReader(st)
	streamType, err := br.ReadByte()
	if err != nil || streamType != tunnel.StreamTypeControl {
		return
	}
	var env tunnel.ControlEnvelope
	if err = json.NewDecoder(br).Decode(&env); err != nil {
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
	default:
		resp.Error = "边缘网关不支持的下行指令：" + env.Command
	}
	_ = json.NewEncoder(st).Encode(resp)
}

func (c *HubClient) callHub(ctx context.Context, command string, payload any, out any) error {
	c.mu.RLock()
	sess := c.session
	c.mu.RUnlock()
	if sess == nil || sess.IsClosed() {
		return gerror.New("尚未连接至 Hub 中枢")
	}
	st, err := sess.OpenStream()
	if err != nil {
		return err
	}
	defer st.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = st.SetDeadline(deadline)
	} else {
		_ = st.SetDeadline(time.Now().Add(8 * time.Second))
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err = st.Write([]byte{tunnel.StreamTypeControl}); err != nil {
		return err
	}
	if err = json.NewEncoder(st).Encode(tunnel.ControlEnvelope{
		ReqID:   uuid.NewString(),
		Command: command,
		Payload: raw,
	}); err != nil {
		return err
	}
	var ack tunnel.ControlEnvelope
	if err = json.NewDecoder(st).Decode(&ack); err != nil {
		return err
	}
	if ack.Error != "" {
		return gerror.New(ack.Error)
	}
	if out != nil && len(ack.Payload) > 0 {
		return json.Unmarshal(ack.Payload, out)
	}
	return nil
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
