package tunnel

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/redis/go-redis/v9"

	"github.com/ayflying/fndeck/server/internal/netpool"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

const (
	// 适配 20s 默认心跳间隔，预留 >3 倍容错宽限，防止网络抖动导致多副本归属键误过期。
	peerOwnerTTL    = 75 * time.Second
	peerReplicasTTL = 90 * time.Second
	// 与 autoupdate/hub_consensus.go 保持一致的集群实时存活键前缀，避免循环依赖。
	hubLiveRegistryPrefix = "fnd:hub:live:"
	livePeersCacheTTL     = 5 * time.Second

	// HeaderPeerHop 用于限制跨 Hub 转发最多 1 跳，彻底杜绝路由环路。
	HeaderPeerHop = "X-Fndeck-Peer-Hop"
	HeaderPeerTs  = "X-Fndeck-Peer-Ts"
	HeaderPeerSig = "X-Fndeck-Peer-Sig"
)

type liveHubRecord struct {
	ID       string   `json:"id"`
	PeerURL  string   `json:"peer_url"`
	PeerURLs []string `json:"peer_urls,omitempty"`
	Draining bool     `json:"draining"`
	Online   bool     `json:"online"`
}

var (
	livePeersCacheMu     sync.RWMutex
	livePeersCache       []string
	livePeerMapCache     map[string][]string // primary peerID -> 该 Hub 全部候选地址池
	livePeersCacheAt     time.Time
)

func (h *Hub) refreshLivePeersCache(ctx context.Context) ([]string, map[string][]string) {
	if !h.ClusterMode() {
		return nil, nil
	}
	now := time.Now()
	livePeersCacheMu.RLock()
	if !livePeersCacheAt.IsZero() && now.Sub(livePeersCacheAt) < livePeersCacheTTL {
		out := append([]string(nil), livePeersCache...)
		byID := make(map[string][]string, len(livePeerMapCache))
		for k, v := range livePeerMapCache {
			byID[k] = append([]string(nil), v...)
		}
		livePeersCacheMu.RUnlock()
		return out, byID
	}
	livePeersCacheMu.RUnlock()

	rc := redisclient.Default()
	if rc == nil {
		return nil, nil
	}
	rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	keys, err := redisclient.ScanAllKeys(rCtx, rc, hubLiveRegistryPrefix+"*")
	seen := make(map[string]struct{}, len(keys)*2+2)
	out := make([]string, 0, len(keys)*2+2)
	byID := make(map[string][]string, len(keys)+1)
	if err == nil {
		for _, k := range keys {
			raw, gErr := rc.Get(rCtx, k).Bytes()
			if gErr != nil || len(raw) == 0 {
				continue
			}
			var rec liveHubRecord
			if json.Unmarshal(raw, &rec) != nil || rec.Draining {
				continue
			}
			rawList := append([]string{rec.PeerURL, rec.ID}, rec.PeerURLs...)
			hubURLs := netpool.NormalizeURLs(rawList, netpool.SchemeHTTP, "", true)
			if len(hubURLs) == 0 {
				continue
			}
			keyID := strings.TrimRight(strings.TrimSpace(rec.ID), "/")
			if keyID != "" {
				byID[keyID] = hubURLs
			}
			if peerKey := strings.TrimRight(strings.TrimSpace(rec.PeerURL), "/"); peerKey != "" {
				byID[peerKey] = hubURLs
			}
			for _, u := range hubURLs {
				if _, ok := seen[u]; ok {
					continue
				}
				seen[u] = struct{}{}
				out = append(out, u)
			}
		}
	}
	// 若本机刚启动尚未被扫描到，补入自身地址池
	if len(out) == 0 {
		out = append(out, h.PeerURLs()...)
	}
	sort.Strings(out)

	livePeersCacheMu.Lock()
	livePeersCache = append([]string(nil), out...)
	livePeerMapCache = byID
	livePeersCacheAt = now
	livePeersCacheMu.Unlock()
	return out, byID
}

// ListLiveHubPeerURLs 返回集群中当前在线且未进入排空态的全部 Hub 候选地址池（带 5 秒内存缓存），
// 供心跳回执自动下发给 Agent 与边缘网关实现并发竞速择优与无感故障转移接力。
func (h *Hub) ListLiveHubPeerURLs(ctx context.Context) []string {
	urls, _ := h.refreshLivePeersCache(ctx)
	return urls
}

// resolvePeerCandidates 根据目标 Hub 的登记主地址扩展出其全部候选 IP 池（供跨副本转发择优直连）。
func (h *Hub) resolvePeerCandidates(ctx context.Context, ownerPeer string) []string {
	ownerPeer = strings.TrimRight(strings.TrimSpace(ownerPeer), "/")
	if ownerPeer == "" {
		return nil
	}
	_, byID := h.refreshLivePeersCache(ctx)
	if list := byID[ownerPeer]; len(list) > 0 {
		return netpool.MergeEndpoints([]string{ownerPeer}, list)
	}
	return []string{ownerPeer}
}

// BuildHeartbeatReplyPayload 构造下发给 Agent / 边缘网关的心跳确认载荷（仅在集群模式下携带 Hub 列表）。
func (h *Hub) BuildHeartbeatReplyPayload(ctx context.Context) json.RawMessage {
	if h == nil {
		return nil
	}
	peers := h.ListLiveHubPeerURLs(ctx)
	if len(peers) == 0 {
		return nil
	}
	raw, err := json.Marshal(HeartbeatReply{HubPeers: peers})
	if err != nil {
		return nil
	}
	return raw
}

// releaseOwnerScript 仅在当前键仍指向本实例 PeerURL 时才删除，防止滚动发布期间误删新副本的归属记录。
var releaseOwnerScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
end
return 0
`)

type peerControlRequest struct {
	NodeUID    string          `json:"node_uid"`
	Command    string          `json:"command"`
	Payload    json.RawMessage `json:"payload"`
	TimeoutSec int             `json:"timeout_sec,omitempty"`
}

type peerControlResponse struct {
	Payload json.RawMessage `json:"payload,omitempty"`
	Error   string          `json:"error,omitempty"`
}

// PeerURL 返回本 Hub 实例对同集群其他副本可达的主内网地址（优先显式 FNDECK_HUB_PEER_URL，否则自动探测宿主机网卡）。
func (h *Hub) PeerURL() string {
	return PrimaryHubPeerURL()
}

// PeerURLs 返回本 Hub 实例对外可达的全部候选通讯地址池（合并显式配置与本机物理/组网网卡）。
func (h *Hub) PeerURLs() []string {
	return CollectSelfHubPeerURLs()
}

// ClusterMode 判断当前 Hub 是否运行在多副本集群协作模式（已启用 Redis 且具备对外可达地址）。
func (h *Hub) ClusterMode() bool {
	return h.PeerURL() != "" && redisclient.Default() != nil
}

// HubMode 返回当前 Hub 运行模式字符串（cluster 或 standalone），供 /health 观测。
func (h *Hub) HubMode() string {
	if h.ClusterMode() {
		return "cluster"
	}
	return "standalone"
}

func peerOwnerKey(nodeUID string) string {
	return "fnd:tunnel:owner:" + nodeUID
}

func peerReplicasKey(appID int64) string {
	return fmt.Sprintf("fnd:tunnel:replicas:%d", appID)
}

// registerPeerOwner 在 Redis 中登记或续期本实例对目标 Agent 隧道的归属权。
func (h *Hub) registerPeerOwner(ctx context.Context, nodeUID string) {
	peerURL := h.PeerURL()
	rc := redisclient.Default()
	if peerURL == "" || rc == nil {
		return
	}
	rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_ = rc.Set(rCtx, peerOwnerKey(nodeUID), peerURL, peerOwnerTTL).Err()
}

// unregisterPeerOwner 在 Agent 断线时安全释放本实例的归属权；返回 true 表示已被其他副本接管。
func (h *Hub) unregisterPeerOwner(ctx context.Context, nodeUID string) (takenOver bool) {
	peerURL := h.PeerURL()
	rc := redisclient.Default()
	if peerURL == "" || rc == nil {
		return false
	}
	rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	deleted, err := releaseOwnerScript.Run(rCtx, rc, []string{peerOwnerKey(nodeUID)}, peerURL).Int()
	if err != nil {
		return false
	}
	if deleted == 1 {
		return false
	}
	// 未删掉说明当前归属已切换至其他副本（如滚动发布期间 Agent 重连到了新 Hub）
	cur, getErr := rc.Get(rCtx, peerOwnerKey(nodeUID)).Result()
	return getErr == nil && cur != "" && cur != peerURL
}

// syncPeerReplicas 将心跳上报的应用副本数同步到 Redis，保证多副本 Hub 状态视图一致。
func (h *Hub) syncPeerReplicas(ctx context.Context, appReplicas map[int64]int) {
	rc := redisclient.Default()
	if rc == nil || len(appReplicas) == 0 {
		return
	}
	rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	pipe := rc.Pipeline()
	for appID, count := range appReplicas {
		pipe.Set(rCtx, peerReplicasKey(appID), count, peerReplicasTTL)
	}
	_, _ = pipe.Exec(rCtx)
}

// FindNodeOwnerPeer 查询目标节点当前归属的远端 Hub 内网地址；若在本地或未找到则返回空字符串。
func (h *Hub) FindNodeOwnerPeer(ctx context.Context, nodeUID string) string {
	if h.HasLocalSession(nodeUID) {
		return ""
	}
	rc := redisclient.Default()
	if rc == nil {
		return ""
	}
	rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	owner, err := rc.Get(rCtx, peerOwnerKey(nodeUID)).Result()
	if err != nil {
		return ""
	}
	owner = strings.TrimRight(strings.TrimSpace(owner), "/")
	if owner == "" || owner == h.PeerURL() {
		return ""
	}
	return owner
}

// SignPeerRequest 生成 Hub 副本间内部调用的 HMAC-SHA256 签名头，防未授权内网调用与重放。
func SignPeerRequest(method, path, scope string) (tsStr, sig string) {
	return SignPeerRequestWithSecret(defaultPeerHMACSecret(), method, path, scope)
}

// VerifyPeerRequest 校验 Hub 副本间内部调用签名与 60 秒时间窗口。
func VerifyPeerRequest(r *http.Request, scope string) bool {
	return VerifyPeerRequestWithSecret(defaultPeerHMACSecret(), r, scope)
}

// DeriveEdgePeerSecret 从 Hub 主密钥单向派生仅用于纯边缘网关间一跳兜底互信的独立 HMAC 密钥，
// 避免直接向边缘下发平台主密钥或 JWT 密钥，同时确保外部伪造 X-Fndeck-Peer-Hop 头无法通过验签。
func DeriveEdgePeerSecret() string {
	mac := hmac.New(sha256.New, []byte("edge-peer-secret:"+defaultPeerHMACSecret()))
	mac.Write([]byte("fndeck-edge-peer-v1"))
	return hex.EncodeToString(mac.Sum(nil))
}

// SignPeerRequestWithSecret 使用指定共享密钥生成一跳内部转发的 HMAC-SHA256 签名（Hub 副本与边缘网关共用）。
func SignPeerRequestWithSecret(secret, method, path, scope string) (tsStr, sig string) {
	tsStr = strconv.FormatInt(time.Now().Unix(), 10)
	sig = computePeerHMACWithSecret(secret, tsStr, method, path, scope)
	return tsStr, sig
}

// VerifyPeerRequestWithSecret 使用指定共享密钥校验一跳内部转发签名与 ±60 秒防重放时间窗。
func VerifyPeerRequestWithSecret(secret string, r *http.Request, scope string) bool {
	if strings.TrimSpace(secret) == "" || r == nil {
		return false
	}
	tsStr := strings.TrimSpace(r.Header.Get(HeaderPeerTs))
	sig := strings.TrimSpace(r.Header.Get(HeaderPeerSig))
	if tsStr == "" || sig == "" {
		return false
	}
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return false
	}
	diff := time.Now().Unix() - ts
	if diff < -60 || diff > 60 {
		return false
	}
	expected := computePeerHMACWithSecret(secret, tsStr, r.Method, r.URL.Path, scope)
	return hmac.Equal([]byte(expected), []byte(sig))
}

func defaultPeerHMACSecret() string {
	secret := strings.TrimSpace(os.Getenv("FNDECK_MASTER_KEY"))
	if secret == "" {
		secret = strings.TrimSpace(os.Getenv("FNDECK_JWT_SECRET"))
	}
	if secret == "" {
		secret = crypto.ProcessFallbackSecret()
	}
	return secret
}

func computePeerHMACWithSecret(secret, tsStr, method, path, scope string) string {
	mac := hmac.New(sha256.New, []byte("peer:"+secret))
	mac.Write([]byte(tsStr + "|" + strings.ToUpper(method) + "|" + path + "|" + scope))
	return hex.EncodeToString(mac.Sum(nil))
}

// forwardControlToPeer 将控制指令安全转发给实际持有该 Agent 隧道的远端 Hub 副本。
func (h *Hub) forwardControlToPeer(ctx context.Context, peerURL, nodeUID, command string, payload any, out any) error {
	return h.forwardControlToPeerWithTimeout(ctx, peerURL, nodeUID, 30*time.Second, command, payload, out)
}

func (h *Hub) forwardControlToPeerWithTimeout(ctx context.Context, peerURL, nodeUID string, timeout time.Duration, command string, payload any, out any) error {
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return gerror.Wrap(err, "序列化跨副本控制指令载荷失败")
	}
	timeoutSec := int(timeout / time.Second)
	if timeoutSec <= 0 {
		timeoutSec = 30
	}
	reqBody, err := json.Marshal(peerControlRequest{
		NodeUID:    nodeUID,
		Command:    command,
		Payload:    rawPayload,
		TimeoutSec: timeoutSec,
	})
	if err != nil {
		return gerror.Wrap(err, "编码跨副本控制请求失败")
	}

	const endpointPath = "/internal/peer/control"
	candidates := h.resolvePeerCandidates(ctx, peerURL)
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
			lastErr = gerror.Wrap(reqErr, "构造跨副本控制请求失败")
			continue
		}
		ts, sig := SignPeerRequest(http.MethodPost, endpointPath, nodeUID)
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set(HeaderPeerHop, "1")
		httpReq.Header.Set(HeaderPeerTs, ts)
		httpReq.Header.Set(HeaderPeerSig, sig)

		resp, err = client.Do(httpReq)
		if err != nil {
			lastErr = gerror.Wrapf(err, "跨副本转发控制指令至 %s 失败", targetPeer)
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
		return gerror.Wrap(err, "读取跨副本控制响应失败")
	}
	var peerResp peerControlResponse
	if err = json.Unmarshal(bodyBytes, &peerResp); err != nil {
		return gerror.Newf("远端 Hub(%s) 返回非法响应（HTTP %d）", peerURL, resp.StatusCode)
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
			return gerror.Wrap(err, "解析跨副本控制返回数据失败")
		}
	}
	return nil
}

// HandlePeerControl 处理来自同集群其他 Hub 副本的内部控制指令转发请求（仅执行本地隧道调用，禁止二次转发）。
func (h *Hub) HandlePeerControl(r *ghttp.Request) {
	var req peerControlRequest
	if err := json.NewDecoder(io.LimitReader(r.Request.Body, 4*1024*1024)).Decode(&req); err != nil {
		r.Response.WriteHeader(http.StatusBadRequest)
		r.Response.WriteJson(peerControlResponse{Error: "无效的跨副本控制请求体"})
		return
	}
	if !VerifyPeerRequest(r.Request, req.NodeUID) {
		r.Response.WriteHeader(http.StatusForbidden)
		r.Response.WriteJson(peerControlResponse{Error: "跨副本内部调用签名校验失败"})
		return
	}
	var rawResult json.RawMessage
	timeout := 30 * time.Second
	if req.TimeoutSec > 0 && req.TimeoutSec <= 300 {
		timeout = time.Duration(req.TimeoutSec) * time.Second
	}
	if err := h.callLocalControlWithTimeout(r.Context(), req.NodeUID, timeout, req.Command, req.Payload, &rawResult); err != nil {
		r.Response.WriteHeader(http.StatusBadGateway)
		r.Response.WriteJson(peerControlResponse{Error: err.Error()})
		return
	}
	r.Response.WriteJson(peerControlResponse{Payload: rawResult})
}
