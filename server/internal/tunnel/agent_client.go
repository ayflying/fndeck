package tunnel

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gorilla/websocket"
	"github.com/hashicorp/yamux"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/selfupdate"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
)

const agentHeartbeatFullSyncInterval = 5 * time.Minute

// ControlHandler 由具体驱动（docker / k3s-knative）实现，用于处理 Hub 下发的控制指令。
type ControlHandler interface {
	HandleApplyRelease(ctx context.Context, spec ReleaseSpec) (*ApplyReleaseResult, error)
	HandleDeleteApp(ctx context.Context, req DeleteAppRequest) error
	HandleGetLogs(ctx context.Context, req GetLogsRequest) (*GetLogsResult, error)
	HandleProxyStream(ctx context.Context, hdr ProxyHeader, stream net.Conn, buffered io.Reader) error
	CollectHeartbeat(ctx context.Context) HeartbeatPayload
}

// DataContainerHandler 为支持宿主机数据容器托管的可选扩展接口（一期由 Docker 驱动实现）。
type DataContainerHandler interface {
	HandleDataContainerUp(ctx context.Context, spec DataContainerSpec) (*DataContainerUpResult, error)
	HandleDataContainerRemove(ctx context.Context, req DataContainerRemoveRequest) error
}

// SelfUpdateHandler 为支持远程在线自更新的可选扩展接口（Docker 与 K3s Agent 均实现）。
type SelfUpdateHandler interface {
	CollectSelfUpdateCapability(ctx context.Context) selfupdate.Capability
	HandleSelfUpdate(ctx context.Context, req SelfUpdateRequest) (*SelfUpdateResult, error)
}

// DataProxyHandler 为支持就近 HTTP + PG/Redis 线协议数据代理的可选扩展接口（运行在托管数据节点上的 Agent 实现）。
type DataProxyHandler interface {
	HandleSyncDataProxy(ctx context.Context, snap DataProxySnapshot) error
	CollectDataProxyHeartbeat() DataProxyHeartbeatInfo
	RestoreDataUsageDeltas(deltas []DataUsageDelta)
}

// AgentClient 负责在节点侧主动维护与 Hub 的加密长连接、断线多 Hub 自动故障转移与指数退避重连、心跳上报，
// 并根据 Hub 下发的 SyncGateways 指令自动管理多条并行边缘网关数据隧道。
type AgentClient struct {
	HubWSURL       string
	NodeUID        string
	AgentToken     string
	Handler        ControlHandler
	OnHubConnected func(activeWSURL string)

	hubPool  *HubEndpointPool
	edgePool *edgeGatewayPool
}

func (c *AgentClient) ensureHubPool() *HubEndpointPool {
	if c.hubPool == nil {
		c.hubPool = NewHubEndpointPool(c.HubWSURL, "/agent/connect")
	}
	return c.hubPool
}

// RunForever 持续运行并在断线时优先快速故障转移至集群其他在线 Hub（300ms），
// 仅当一整轮全部候选 Hub 均不可达时按指数退避（1s → 最大 30s）自动重连，直至 ctx 取消。
func (c *AgentClient) RunForever(ctx context.Context) error {
	pool := c.ensureHubPool()
	c.edgePool = newEdgeGatewayPool(ctx, c)
	defer c.edgePool.CloseAll()

	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		targetURL, latency := pool.PickFastest(ctx)
		if targetURL == "" {
			targetURL = c.HubWSURL
		}
		start := time.Now()
		err := c.connectAndServe(ctx, targetURL, latency)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// 若本次连接稳定持续超过 30 秒，重置退避时间
		if time.Since(start) > 30*time.Second {
			backoff = time.Second
		}
		fastRetry, nextTarget, total := pool.MarkFailure(targetURL)
		waitDur := backoff
		if fastRetry {
			waitDur = 300 * time.Millisecond
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "[%s] Hub(%s) 隧道连接异常/断开：%v（%s）\n",
				time.Now().Format("2006-01-02 15:04:05"), targetURL, err, FormatFailoverWait(fastRetry, nextTarget, total, backoff))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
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

// connectAndServe 建立单次 WebSocket + yamux 会话并阻塞处理全部控制与流量流。
func (c *AgentClient) connectAndServe(ctx context.Context, targetURL string, latency time.Duration) error {
	header := http.Header{}
	header.Set("X-Agent-ID", c.NodeUID)
	header.Set("X-Agent-Token", c.AgentToken)
	ApplyTunnelCapabilityHeader(header)

	dialer := websocket.Dialer{
		HandshakeTimeout: 15 * time.Second,
	}
	ws, resp, err := dialer.DialContext(ctx, targetURL, header)
	if err != nil {
		if resp != nil {
			bodySnippet, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
			_ = resp.Body.Close()
			return gerror.Wrapf(err, "连接 Hub WebSocket 隧道失败（HTTP %d %s）", resp.StatusCode, string(bodySnippet))
		}
		return gerror.Wrap(err, "连接 Hub WebSocket 隧道失败")
	}
	supportsGzip := resp != nil && SupportsGzipCapability(resp.Header)

	session, err := yamux.Server(WrapWebSocketConn(ws), NewYamuxConfig())
	if err != nil {
		_ = ws.Close()
		return gerror.Wrap(err, "初始化 Agent yamux 会话失败")
	}
	defer session.Close()
	c.ensureHubPool().MarkConnected(targetURL, latency)
	if c.OnHubConnected != nil {
		c.OnHubConnected(targetURL)
	}
	if c.edgePool != nil {
		c.edgePool.ResetVersion()
	}
	fmt.Printf("[%s] 已成功建立 Hub 隧道连接：node=%s, hub=%s, gzip=%v\n",
		time.Now().Format("2006-01-02 15:04:05"), c.NodeUID, targetURL, supportsGzip)

	sessionCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// 启动差量心跳上报协程（默认每 20 秒一次，未变化的静态字段省略以节省流量）
	go c.heartbeatLoop(sessionCtx, session, supportsGzip)

	// 监听外部 ctx 取消以优雅断开
	go func() {
		<-ctx.Done()
		_ = session.Close()
	}()

	for {
		stream, acceptErr := session.AcceptStream()
		if acceptErr != nil {
			return acceptErr
		}
		go c.dispatchStream(sessionCtx, stream, supportsGzip)
	}
}

type agentHeartbeatDeltaState struct {
	lastInstancesHash string
	lastHostIPsHash   string
	lastFullSyncAt    time.Time
}

func (s *agentHeartbeatDeltaState) slim(hb *HeartbeatPayload, now time.Time) {
	if hb == nil {
		return
	}
	forceFull := s.lastFullSyncAt.IsZero() || now.Sub(s.lastFullSyncAt) >= agentHeartbeatFullSyncInterval
	instHash := hashJSONValue(hb.AppInstances)
	hostHash := hashJSONValue(hb.HostIPs)
	if forceFull {
		s.lastFullSyncAt = now
		s.lastInstancesHash = instHash
		s.lastHostIPsHash = hostHash
		return
	}
	if instHash == s.lastInstancesHash {
		hb.AppInstances = nil
	} else {
		s.lastInstancesHash = instHash
	}
	if hostHash == s.lastHostIPsHash {
		hb.HostIPs = nil
	} else {
		s.lastHostIPsHash = hostHash
	}
}

func hashJSONValue(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (c *AgentClient) heartbeatLoop(ctx context.Context, session *yamux.Session, supportsGzip bool) {
	state := &agentHeartbeatDeltaState{}
	c.sendHeartbeat(ctx, session, state, supportsGzip)
	ticker := time.NewTicker(ResolveHeartbeatInterval())
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-session.CloseChan():
			return
		case <-ticker.C:
			c.sendHeartbeat(ctx, session, state, supportsGzip)
		}
	}
}

func (c *AgentClient) sendHeartbeat(ctx context.Context, session *yamux.Session, state *agentHeartbeatDeltaState, supportsGzip bool) {
	st, err := session.OpenStream()
	if err != nil {
		return
	}
	defer st.Close()
	_ = st.SetDeadline(time.Now().Add(5 * time.Second))

	hb := HeartbeatPayload{Arch: runtime.GOARCH}
	if c.Handler != nil {
		hb = c.Handler.CollectHeartbeat(ctx)
		if hb.Arch == "" {
			hb.Arch = runtime.GOARCH
		}
	}
	hb.AgentVersion = consts.CurrentVersion()
	hb.BuildCommit = consts.CurrentBuildCommit()
	if sh, ok := c.Handler.(SelfUpdateHandler); ok {
		capInfo := sh.CollectSelfUpdateCapability(ctx)
		hb.RunningImage = capInfo.RunningImage
		hb.SelfUpdateCapable = capInfo.Capable
		hb.SelfUpdateMethod = capInfo.Method
		hb.SelfUpdateHint = capInfo.Hint
	}
	var takenDeltas []DataUsageDelta
	dpHandler, hasDataProxy := c.Handler.(DataProxyHandler)
	if hasDataProxy {
		info := dpHandler.CollectDataProxyHeartbeat()
		hb.DataProxyPort = info.HTTPPort
		hb.DataProxyURL = info.HTTPURL
		hb.PGProxyPort = info.PGPort
		hb.RedisProxyPort = info.RedisPort
		hb.DataProxyHost = info.AdvertiseHost
		hb.DataUsageDeltas = info.Deltas
		takenDeltas = info.Deltas
	}
	if state != nil {
		state.slim(&hb, time.Now())
	}
	if hb.Metrics == nil {
		hb.Metrics = map[string]any{}
	}
	stats := SnapshotControlTrafficStats()
	hb.Metrics["control_tx_bytes"] = stats.TxBytes
	hb.Metrics["control_rx_bytes"] = stats.RxBytes

	raw, _ := json.Marshal(hb)
	if err = WriteControlRequestEnvelope(st, ControlEnvelope{
		Command: CmdHeartbeat,
		Payload: raw,
	}, supportsGzip); err != nil {
		if hasDataProxy && len(takenDeltas) > 0 {
			dpHandler.RestoreDataUsageDeltas(takenDeltas)
		}
		return
	}
	replyEnv, readErr := ReadControlResponseEnvelope(st)
	if readErr != nil {
		if hasDataProxy && len(takenDeltas) > 0 {
			dpHandler.RestoreDataUsageDeltas(takenDeltas)
		}
		return
	}
	if len(replyEnv.Payload) > 0 {
		var reply HeartbeatReply
		if json.Unmarshal(replyEnv.Payload, &reply) == nil && len(reply.HubPeers) > 0 {
			if changed, total := c.ensureHubPool().UpdateDiscovered(reply.HubPeers); changed {
				fmt.Printf("[%s] Agent(%s) 已同步集群 Hub 候选列表（共 %d 个入口），断线将自动故障转移\n",
					time.Now().Format("2006-01-02 15:04:05"), c.NodeUID, total)
			}
		}
	}
}

func (c *AgentClient) dispatchStream(ctx context.Context, stream *yamux.Stream, supportsGzip bool) {
	defer stream.Close()
	br := bufio.NewReader(stream)
	streamType, err := br.ReadByte()
	if err != nil {
		return
	}
	switch streamType {
	case StreamTypeControl, StreamTypeControlGzip:
		c.handleControl(ctx, streamType, br, stream, supportsGzip)
	case StreamTypeProxy:
		hdr, hdrErr := readProxyHeader(br)
		if hdrErr != nil || c.Handler == nil {
			return
		}
		if rejectBannedProxyStream(stream, hdr.ClientIP) {
			return
		}
		_ = c.Handler.HandleProxyStream(ctx, hdr, stream, br)
	}
}

func (c *AgentClient) handleControl(ctx context.Context, streamType byte, br *bufio.Reader, w io.Writer, supportsGzip bool) {
	env, decErr := DecodeControlEnvelopeAfterType(streamType, br)
	if decErr != nil {
		return
	}
	resp := ControlEnvelope{
		ReqID:   env.ReqID,
		Command: env.Command,
	}
	if c.Handler == nil {
		resp.Error = "Agent 未配置驱动处理器"
		_ = WriteControlResponseEnvelope(w, resp, supportsGzip)
		return
	}

	var (
		resObj any
		err    error
	)
	switch env.Command {
	case CmdApplyRelease:
		var spec ReleaseSpec
		if err = json.Unmarshal(env.Payload, &spec); err == nil {
			resObj, err = c.Handler.HandleApplyRelease(ctx, spec)
		}
	case CmdDeleteApp:
		var req DeleteAppRequest
		if err = json.Unmarshal(env.Payload, &req); err == nil {
			err = c.Handler.HandleDeleteApp(ctx, req)
		}
	case CmdGetLogs:
		var req GetLogsRequest
		if err = json.Unmarshal(env.Payload, &req); err == nil {
			resObj, err = c.Handler.HandleGetLogs(ctx, req)
		}
	case CmdDataContainerUp:
		if dh, ok := c.Handler.(DataContainerHandler); !ok {
			err = gerror.New("当前算力节点驱动暂不支持托管数据容器（一期仅支持 docker 驱动节点）")
		} else {
			var spec DataContainerSpec
			if err = json.Unmarshal(env.Payload, &spec); err == nil {
				resObj, err = dh.HandleDataContainerUp(ctx, spec)
			}
		}
	case CmdDataContainerRemove:
		if dh, ok := c.Handler.(DataContainerHandler); !ok {
			err = gerror.New("当前算力节点驱动暂不支持移除托管数据容器")
		} else {
			var req DataContainerRemoveRequest
			if err = json.Unmarshal(env.Payload, &req); err == nil {
				err = dh.HandleDataContainerRemove(ctx, req)
			}
		}
	case CmdSyncGateways:
		var req SyncGatewaysPayload
		if err = json.Unmarshal(env.Payload, &req); err == nil && c.edgePool != nil {
			c.edgePool.Sync(req)
		}
	case CmdSyncBanList:
		var req secguard.BanSyncPayload
		if err = json.Unmarshal(env.Payload, &req); err == nil {
			secguard.ApplySyncedBanList(req)
		}
	case CmdSyncDataProxy:
		if dp, ok := c.Handler.(DataProxyHandler); !ok {
			err = gerror.New("当前 Agent 未启用就近数据代理")
		} else {
			var snap DataProxySnapshot
			if err = json.Unmarshal(env.Payload, &snap); err == nil {
				err = dp.HandleSyncDataProxy(ctx, snap)
			}
		}
	case CmdSelfUpdate:
		if sh, ok := c.Handler.(SelfUpdateHandler); !ok {
			err = gerror.New("当前 Agent 未启用远程自更新能力")
		} else {
			var req SelfUpdateRequest
			if err = json.Unmarshal(env.Payload, &req); err == nil {
				resObj, err = sh.HandleSelfUpdate(ctx, req)
			}
		}
	default:
		err = gerror.New("未知控制指令：" + env.Command)
	}

	if err != nil {
		resp.Error = err.Error()
	} else if resObj != nil {
		resp.Payload, _ = json.Marshal(resObj)
	}
	_ = WriteControlResponseEnvelope(w, resp, supportsGzip)
}
