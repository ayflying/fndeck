package tunnel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/net/ghttp"

	"github.com/ayflying/fndeck/server/internal/netpool"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

const (
	gwPeerOwnerTTL   = 75 * time.Second
	gwPeerRuntimeTTL = 75 * time.Second
)

type gwPeerRuntimeCache struct {
	Meta            GatewayRuntimeMeta `json:"meta"`
	ActiveConns     int64              `json:"active_conns"`
	ActiveLongConns int64              `json:"active_long_conns"`
	Draining        bool               `json:"draining"`
}

type peerGatewayControlRequest struct {
	GatewayUID string          `json:"gateway_uid"`
	Command    string          `json:"command"`
	Payload    json.RawMessage `json:"payload"`
	TimeoutSec int             `json:"timeout_sec,omitempty"`
}

func gwPeerOwnerKey(gatewayUID string) string {
	return "fnd:gwhub:owner:" + strings.TrimSpace(gatewayUID)
}

func gwPeerRuntimeKey(gatewayUID string) string {
	return "fnd:gwhub:runtime:" + strings.TrimSpace(gatewayUID)
}

// registerGatewayPeer 在多 Hub 集群模式下登记当前 Hub 对目标边缘网关的控制隧道归属及运行态指标快照。
func (gh *GatewayHub) registerGatewayPeer(ctx context.Context, gs *gatewaySession) {
	if gs == nil || gh.agentHub == nil {
		return
	}
	peerURL := gh.agentHub.PeerURL()
	rc := redisclient.Default()
	if peerURL == "" || rc == nil {
		return
	}
	gs.mu.RLock()
	rt := gwPeerRuntimeCache{
		Meta:            gs.runtimeMeta,
		ActiveConns:     gs.activeConns.Load(),
		ActiveLongConns: gs.activeLongConns.Load(),
		Draining:        gs.draining.Load(),
	}
	gs.mu.RUnlock()
	rawRT, _ := json.Marshal(rt)

	rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	pipe := rc.Pipeline()
	pipe.Set(rCtx, gwPeerOwnerKey(gs.gatewayUID), peerURL, gwPeerOwnerTTL)
	if len(rawRT) > 0 {
		pipe.Set(rCtx, gwPeerRuntimeKey(gs.gatewayUID), rawRT, gwPeerRuntimeTTL)
	}
	_, _ = pipe.Exec(rCtx)
}

// unregisterGatewayPeer 在边缘网关断线时原子释放本 Hub 归属；若已被其他 Hub 接管则返回 takenOver=true。
func (gh *GatewayHub) unregisterGatewayPeer(ctx context.Context, gatewayUID string) (takenOver bool) {
	if gh.agentHub == nil {
		return false
	}
	peerURL := gh.agentHub.PeerURL()
	rc := redisclient.Default()
	if peerURL == "" || rc == nil {
		return false
	}
	rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	deleted, err := releaseOwnerScript.Run(rCtx, rc, []string{gwPeerOwnerKey(gatewayUID)}, peerURL).Int()
	if err != nil {
		return false
	}
	if deleted == 1 {
		return false
	}
	cur, getErr := rc.Get(rCtx, gwPeerOwnerKey(gatewayUID)).Result()
	return getErr == nil && cur != "" && cur != peerURL
}

// FindGatewayOwnerPeer 查询持有目标边缘网关隧道的远端 Hub 内网地址；若在本地或离线则返回空字符串。
func (gh *GatewayHub) FindGatewayOwnerPeer(ctx context.Context, gatewayUID string) string {
	uid := strings.TrimSpace(gatewayUID)
	if uid == "" || gh.hasLocalGatewaySession(uid) {
		return ""
	}
	rc := redisclient.Default()
	if rc == nil {
		return ""
	}
	rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	owner, err := rc.Get(rCtx, gwPeerOwnerKey(uid)).Result()
	if err != nil {
		return ""
	}
	owner = strings.TrimRight(strings.TrimSpace(owner), "/")
	if owner == "" || (gh.agentHub != nil && owner == gh.agentHub.PeerURL()) {
		return ""
	}
	return owner
}

func (gh *GatewayHub) loadGatewayPeerRuntime(ctx context.Context, gatewayUID string) (gwPeerRuntimeCache, bool) {
	rc := redisclient.Default()
	if rc == nil {
		return gwPeerRuntimeCache{}, false
	}
	rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, err := rc.Get(rCtx, gwPeerRuntimeKey(gatewayUID)).Bytes()
	if err != nil || len(raw) == 0 {
		return gwPeerRuntimeCache{}, false
	}
	var out gwPeerRuntimeCache
	if json.Unmarshal(raw, &out) != nil {
		return gwPeerRuntimeCache{}, false
	}
	return out, true
}

func (gh *GatewayHub) hasLocalGatewaySession(gatewayUID string) bool {
	gh.mu.RLock()
	gs := gh.sessions[strings.TrimSpace(gatewayUID)]
	gh.mu.RUnlock()
	return gs != nil && gs.session != nil && !gs.session.IsClosed()
}

// forwardGatewayControlToPeer 将边缘网关下行控制指令通过一跳 HMAC 签名请求转发给持有该网关隧道的远端 Hub 副本。
func (gh *GatewayHub) forwardGatewayControlToPeer(
	ctx context.Context,
	peerURL, gatewayUID string,
	timeout time.Duration,
	command string,
	payload any,
	out any,
) error {
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return gerror.Wrap(err, "序列化跨副本网关控制载荷失败")
	}
	timeoutSec := int(timeout / time.Second)
	if timeoutSec <= 0 {
		timeoutSec = 15
	}
	reqBody, err := json.Marshal(peerGatewayControlRequest{
		GatewayUID: gatewayUID,
		Command:    command,
		Payload:    rawPayload,
		TimeoutSec: timeoutSec,
	})
	if err != nil {
		return gerror.Wrap(err, "编码跨副本网关控制请求失败")
	}

	const endpointPath = "/internal/peer/gateway-control"
	candidates := []string{peerURL}
	if gh.agentHub != nil {
		candidates = gh.agentHub.resolvePeerCandidates(ctx, peerURL)
	}
	if len(candidates) > 1 {
		if win, _, ok := netpool.RaceFastest(ctx, candidates, 1500*time.Millisecond); ok {
			candidates = netpool.MergeEndpoints([]string{win}, candidates)
		}
	}

	httpTimeout := 60 * time.Second
	if timeout+15*time.Second > httpTimeout {
		httpTimeout = timeout + 15*time.Second
	}
	client := &http.Client{Timeout: httpTimeout}

	var (
		resp    *http.Response
		usedURL string
		lastErr error
	)
	for _, targetPeer := range candidates {
		httpReq, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, targetPeer+endpointPath, bytes.NewReader(reqBody))
		if reqErr != nil {
			lastErr = gerror.Wrap(reqErr, "构造跨副本网关控制请求失败")
			continue
		}
		ts, sig := SignPeerRequest(http.MethodPost, endpointPath, gatewayUID)
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set(HeaderPeerHop, "1")
		httpReq.Header.Set(HeaderPeerTs, ts)
		httpReq.Header.Set(HeaderPeerSig, sig)

		resp, err = client.Do(httpReq)
		if err != nil {
			lastErr = gerror.Wrapf(err, "跨副本转发边缘网关控制指令至 %s 失败", targetPeer)
			continue
		}
		usedURL = targetPeer
		lastErr = nil
		break
	}
	if lastErr != nil || resp == nil {
		return lastErr
	}
	defer resp.Body.Close()
	peerURL = usedURL

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return gerror.Wrap(err, "读取跨副本网关控制响应失败")
	}
	var peerResp peerControlResponse
	if err = json.Unmarshal(bodyBytes, &peerResp); err != nil {
		return gerror.Newf("远端 Hub(%s) 返回非法网关控制响应（HTTP %d）", peerURL, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK || peerResp.Error != "" {
		msg := peerResp.Error
		if msg == "" {
			msg = fmt.Sprintf("远端 Hub 返回 HTTP %d", resp.StatusCode)
		}
		return gerror.New(msg)
	}
	if out != nil && len(peerResp.Payload) > 0 {
		if err = json.Unmarshal(peerResp.Payload, out); err != nil {
			return gerror.Wrap(err, "解析跨副本网关控制返回数据失败")
		}
	}
	return nil
}

// HandlePeerGatewayControl 处理来自同集群其他 Hub 副本的边缘网关内部控制指令转发（仅执行本地网关会话，禁止二次转发）。
func (gh *GatewayHub) HandlePeerGatewayControl(r *ghttp.Request) {
	var req peerGatewayControlRequest
	if err := json.NewDecoder(io.LimitReader(r.Request.Body, 4*1024*1024)).Decode(&req); err != nil {
		r.Response.WriteHeader(http.StatusBadRequest)
		r.Response.WriteJson(peerControlResponse{Error: "无效的跨副本网关控制请求体"})
		return
	}
	if !VerifyPeerRequest(r.Request, req.GatewayUID) {
		r.Response.WriteHeader(http.StatusForbidden)
		r.Response.WriteJson(peerControlResponse{Error: "跨副本网关控制签名校验失败"})
		return
	}

	timeout := 15 * time.Second
	if req.TimeoutSec > 0 && req.TimeoutSec <= 300 {
		timeout = time.Duration(req.TimeoutSec) * time.Second
	}
	// 若远端下发 GwCmdSetDraining，同时更新本地会话的 draining 原子标记并触发 Agent 重调度
	if req.Command == GwCmdSetDraining {
		var drainReq SetDrainingPayload
		if json.Unmarshal(req.Payload, &drainReq) == nil {
			gh.mu.RLock()
			gs := gh.sessions[strings.TrimSpace(req.GatewayUID)]
			gh.mu.RUnlock()
			if gs != nil {
				gs.draining.Store(drainReq.Draining)
				gh.registerGatewayPeer(r.Context(), gs)
				go gh.ReconcileAllAgents(context.Background())
			}
		}
	}

	var rawResult json.RawMessage
	if err := gh.callLocalGatewayControl(r.Context(), req.GatewayUID, timeout, req.Command, req.Payload, &rawResult); err != nil {
		r.Response.WriteHeader(http.StatusBadGateway)
		r.Response.WriteJson(peerControlResponse{Error: err.Error()})
		return
	}
	r.Response.WriteJson(peerControlResponse{Payload: rawResult})
}

func (gh *GatewayHub) callLocalGatewayControl(ctx context.Context, gatewayUID string, timeout time.Duration, command string, payload any, out any) error {
	gh.mu.RLock()
	gs := gh.sessions[strings.TrimSpace(gatewayUID)]
	gh.mu.RUnlock()
	if gs == nil || gs.session == nil || gs.session.IsClosed() {
		return gerror.NewCode(gcode.CodeNotFound, "目标边缘网关当前不在线："+gatewayUID)
	}
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return CallControlStreamWithOptions(ctx, gs.session, timeout, command, payload, out, gs.supportsGzip)
}
