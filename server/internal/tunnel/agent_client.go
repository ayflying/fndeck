package tunnel

import (
	"bufio"
	"context"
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

	"github.com/ayflying/fndeck/server/internal/service/secguard"
)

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

// UDPProxyHandler 为支持原生 UDP/KCP 容器端口定位的可选扩展接口（由 Docker 驱动实现）。
// 返回目标应用对应容器 UDP 端口当前绑定的宿主机本地监听地址（如 "127.0.0.1:41234"），
// 供 QUIC Datagram 隧道实现零 TCP 封装、无队头阻塞的 NAT 穿透转发。
type UDPProxyHandler interface {
	ResolveLocalUDPTarget(ctx context.Context, appID int64, containerPort int) (string, error)
}

// AgentClient 负责在节点侧主动维护与 Hub 的加密长连接、断线指数退避重连、心跳上报，
// 并根据 Hub 下发的 SyncGateways 指令自动管理多条并行边缘网关数据隧道。
type AgentClient struct {
	HubWSURL   string
	NodeUID    string
	AgentToken string
	Handler    ControlHandler

	edgePool *edgeGatewayPool
}

// RunForever 持续运行并在断线时按指数退避（1s → 最大 30s）自动重连，直至 ctx 取消。
func (c *AgentClient) RunForever(ctx context.Context) error {
	c.edgePool = newEdgeGatewayPool(ctx, c)
	defer c.edgePool.CloseAll()

	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		start := time.Now()
		err := c.connectAndServe(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// 若本次连接稳定持续超过 30 秒，重置退避时间
		if time.Since(start) > 30*time.Second {
			backoff = time.Second
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "[%s] Hub 隧道连接异常/断开：%v（%s 后自动重连）\n",
				time.Now().Format("2006-01-02 15:04:05"), err, backoff)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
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

// connectAndServe 建立单次 WebSocket + yamux 会话并阻塞处理全部控制与流量流。
func (c *AgentClient) connectAndServe(ctx context.Context) error {
	header := http.Header{}
	header.Set("X-Agent-ID", c.NodeUID)
	header.Set("X-Agent-Token", c.AgentToken)

	dialer := websocket.Dialer{
		HandshakeTimeout: 15 * time.Second,
	}
	ws, resp, err := dialer.DialContext(ctx, c.HubWSURL, header)
	if err != nil {
		if resp != nil {
			bodySnippet, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
			_ = resp.Body.Close()
			return gerror.Wrapf(err, "连接 Hub WebSocket 隧道失败（HTTP %d %s）", resp.StatusCode, string(bodySnippet))
		}
		return gerror.Wrap(err, "连接 Hub WebSocket 隧道失败")
	}

	session, err := yamux.Server(WrapWebSocketConn(ws), NewYamuxConfig())
	if err != nil {
		_ = ws.Close()
		return gerror.Wrap(err, "初始化 Agent yamux 会话失败")
	}
	defer session.Close()
	if c.edgePool != nil {
		c.edgePool.ResetVersion()
	}
	fmt.Printf("[%s] 已成功建立 Hub 隧道连接：node=%s, hub=%s\n",
		time.Now().Format("2006-01-02 15:04:05"), c.NodeUID, c.HubWSURL)

	sessionCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// 启动心跳上报协程（每 10 秒一次）
	go c.heartbeatLoop(sessionCtx, session)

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
		go c.dispatchStream(sessionCtx, stream)
	}
}

func (c *AgentClient) heartbeatLoop(ctx context.Context, session *yamux.Session) {
	c.sendHeartbeat(ctx, session)
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-session.CloseChan():
			return
		case <-ticker.C:
			c.sendHeartbeat(ctx, session)
		}
	}
}

func (c *AgentClient) sendHeartbeat(ctx context.Context, session *yamux.Session) {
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
	raw, _ := json.Marshal(hb)
	_, _ = st.Write([]byte{StreamTypeControl})
	_ = json.NewEncoder(st).Encode(ControlEnvelope{
		Command: CmdHeartbeat,
		Payload: raw,
	})
	var ack ControlEnvelope
	_ = json.NewDecoder(st).Decode(&ack)
}

func (c *AgentClient) dispatchStream(ctx context.Context, stream *yamux.Stream) {
	defer stream.Close()
	br := bufio.NewReader(stream)
	streamType, err := br.ReadByte()
	if err != nil {
		return
	}
	switch streamType {
	case StreamTypeControl:
		c.handleControl(ctx, br, stream)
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

func (c *AgentClient) handleControl(ctx context.Context, br *bufio.Reader, w io.Writer) {
	var env ControlEnvelope
	if err := json.NewDecoder(br).Decode(&env); err != nil {
		return
	}
	resp := ControlEnvelope{
		ReqID:   env.ReqID,
		Command: env.Command,
	}
	if c.Handler == nil {
		resp.Error = "Agent 未配置驱动处理器"
		_ = json.NewEncoder(w).Encode(resp)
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
	default:
		err = gerror.New("未知控制指令：" + env.Command)
	}

	if err != nil {
		resp.Error = err.Error()
	} else if resObj != nil {
		resp.Payload, _ = json.Marshal(resObj)
	}
	_ = json.NewEncoder(w).Encode(resp)
}
