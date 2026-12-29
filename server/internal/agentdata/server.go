// Package agentdata 提供运行在托管数据节点 Agent 内的就近 PG / Redis HTTP 数据代理，
// 使业务容器通过内网直接访问同机房 Agent 的 /data/v1/sql 与 /data/v1/kv，彻底卸载 Hub 数据面压力并保持精确计费。
package agentdata

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const (
	// DefaultListenAddr 为 Agent 本地数据代理默认监听地址（设为空或 off 可关闭）。
	DefaultListenAddr = ":18081"
)

// Config 定义 Agent 本地数据代理启动配置。
type Config struct {
	ListenAddr   string // 本地监听地址（如 ":18081" 或 "0.0.0.0:18081"）
	AdvertiseURL string // 可选：对外显式宣告基地址（不含 /data/v1，如 "http://10.7.0.10:18081"）
	FallbackHub  string // 初始回退 Hub HTTP 基地址（快照未到达前兜底，通常从 FNDECK_HUB_WS_URL 推导）
}

type usageBucket struct {
	ru int64
	wu int64
}

// Server 承载 Agent 本地 /data/v1/* 就近数据代理服务。
type Server struct {
	cfg   Config
	pools *poolManager

	mu            sync.RWMutex
	port          int
	snapVersion   int64
	hubBaseURL    string
	hubProxy      *httputil.ReverseProxy
	appsByToken   map[string]*tunnel.DataProxyAppEntry
	httpServer    *http.Server
	listener      net.Listener

	usageMu sync.Mutex
	usage   map[int64]*usageBucket
}

// New 创建 Agent 本地数据代理实例。
func New(cfg Config) *Server {
	s := &Server{
		cfg:         cfg,
		pools:       newPoolManager(),
		appsByToken: make(map[string]*tunnel.DataProxyAppEntry),
		usage:       make(map[int64]*usageBucket),
	}
	if base := strings.TrimRight(strings.TrimSpace(cfg.FallbackHub), "/"); base != "" {
		s.hubBaseURL = base
		s.hubProxy = buildReverseProxy(base)
	}
	return s
}

// DeriveHubHTTPBaseURL 从 Agent 的 WebSocket 隧道地址（wss://host/agent/connect）推导出 Hub HTTP 基地址（https://host）。
func DeriveHubHTTPBaseURL(hubWSURL string) string {
	u, err := url.Parse(strings.TrimSpace(hubWSURL))
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := "http"
	if strings.EqualFold(u.Scheme, "wss") || strings.EqualFold(u.Scheme, "https") {
		scheme = "https"
	}
	return scheme + "://" + u.Host
}

// Start 启动 Agent 本地 HTTP 数据代理监听（异步服务，受 ctx 生命周期控制）。
func (s *Server) Start(ctx context.Context) error {
	addr := strings.TrimSpace(s.cfg.ListenAddr)
	if addr == "" || strings.EqualFold(addr, "off") || strings.EqualFold(addr, "none") || addr == "0" {
		return nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	tcpAddr, _ := ln.Addr().(*net.TCPAddr)
	port := 0
	if tcpAddr != nil {
		port = tcpAddr.Port
	}

	srv := &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	s.mu.Lock()
	s.listener = ln
	s.httpServer = srv
	s.port = port
	s.mu.Unlock()

	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil && serveErr != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "[agent-data-proxy] HTTP 监听异常退出: %v\n", serveErr)
		}
	}()
	go func() {
		<-ctx.Done()
		_ = s.Stop(context.Background())
	}()
	return nil
}

// Stop 优雅关闭 Agent 本地数据代理并释放全部数据库连接池。
func (s *Server) Stop(ctx context.Context) error {
	s.mu.Lock()
	srv := s.httpServer
	s.httpServer = nil
	s.listener = nil
	s.port = 0
	s.mu.Unlock()

	var err error
	if srv != nil {
		shutCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = srv.Shutdown(shutCtx)
		cancel()
	}
	s.pools.closeAll()
	return err
}

// Port 返回当前实际监听的数据代理端口（未启用时返回 0）。
func (s *Server) Port() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.port
}

// HandleSyncDataProxy 实现 tunnel.DataProxyHandler，原子应用 Hub 下发的最新数据代理快照并回收无用连接池。
func (s *Server) HandleSyncDataProxy(_ context.Context, snap tunnel.DataProxySnapshot) error {
	byToken := make(map[string]*tunnel.DataProxyAppEntry, len(snap.Apps))
	activePG := make(map[string]struct{}, len(snap.Apps)*2)
	activeRedis := make(map[string]struct{}, len(snap.Apps))

	for i := range snap.Apps {
		cp := snap.Apps[i]
		hash := strings.ToLower(strings.TrimSpace(cp.DataTokenHash))
		if hash == "" || cp.AppID <= 0 {
			continue
		}
		byToken[hash] = &cp
		if cp.PgWriteDSN != "" {
			activePG[strings.TrimSpace(cp.PgWriteDSN)] = struct{}{}
		}
		if cp.PgReadDSN != "" {
			activePG[strings.TrimSpace(cp.PgReadDSN)] = struct{}{}
		}
		if cp.RedisDSN != "" {
			activeRedis[redisPoolKey(cp.RedisDSN, cp.RedisMaster)] = struct{}{}
		}
	}

	s.mu.Lock()
	s.snapVersion = snap.Version
	s.appsByToken = byToken
	if hubURL := strings.TrimRight(strings.TrimSpace(snap.HubAPIURL), "/"); hubURL != "" && hubURL != s.hubBaseURL {
		s.hubBaseURL = hubURL
		s.hubProxy = buildReverseProxy(hubURL)
	}
	s.mu.Unlock()

	s.pools.retain(activePG, activeRedis)
	return nil
}

// CollectDataProxyHeartbeat 返回当前监听端口、显式宣告地址及自上次心跳以来精确累积的 RU/WU 增量（原子取出清零）。
func (s *Server) CollectDataProxyHeartbeat() (int, string, []tunnel.DataUsageDelta) {
	s.mu.RLock()
	port := s.port
	adv := strings.TrimRight(strings.TrimSpace(s.cfg.AdvertiseURL), "/")
	s.mu.RUnlock()
	if port <= 0 {
		return 0, "", nil
	}

	s.usageMu.Lock()
	var deltas []tunnel.DataUsageDelta
	if len(s.usage) > 0 {
		deltas = make([]tunnel.DataUsageDelta, 0, len(s.usage))
		for appID, b := range s.usage {
			if b != nil && (b.ru > 0 || b.wu > 0) {
				deltas = append(deltas, tunnel.DataUsageDelta{
					AppID: appID,
					RU:    b.ru,
					WU:    b.wu,
				})
			}
		}
		s.usage = make(map[int64]*usageBucket)
	}
	s.usageMu.Unlock()
	return port, adv, deltas
}

// RestoreDataUsageDeltas 在心跳发送失败时把未送达 Hub 的计量增量无损放回内存桶，防止漏计。
func (s *Server) RestoreDataUsageDeltas(deltas []tunnel.DataUsageDelta) {
	if len(deltas) == 0 {
		return
	}
	s.usageMu.Lock()
	for _, d := range deltas {
		if d.AppID <= 0 || (d.RU <= 0 && d.WU <= 0) {
			continue
		}
		b, ok := s.usage[d.AppID]
		if !ok {
			b = &usageBucket{}
			s.usage[d.AppID] = b
		}
		b.ru += d.RU
		b.wu += d.WU
	}
	s.usageMu.Unlock()
}

func (s *Server) recordUsage(appID, ru, wu int64) {
	if appID <= 0 || (ru <= 0 && wu <= 0) {
		return
	}
	s.usageMu.Lock()
	b, ok := s.usage[appID]
	if !ok {
		b = &usageBucket{}
		s.usage[appID] = b
	}
	b.ru += ru
	b.wu += wu
	s.usageMu.Unlock()
}

func (s *Server) lookupAppByAuthHeader(authHeader string) (*tunnel.DataProxyAppEntry, bool) {
	header := strings.TrimSpace(authHeader)
	if !strings.HasPrefix(strings.ToLower(header), "bearer ") {
		return nil, false
	}
	plain := strings.TrimSpace(header[len("Bearer "):])
	if plain == "" {
		return nil, false
	}
	sum := sha256.Sum256([]byte(plain))
	hash := hex.EncodeToString(sum[:])

	s.mu.RLock()
	entry, ok := s.appsByToken[hash]
	s.mu.RUnlock()
	return entry, ok
}

func (s *Server) proxyToHub(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	proxy := s.hubProxy
	s.mu.RUnlock()
	if proxy == nil {
		writeAPIError(w, http.StatusBadGateway, http.StatusBadGateway, "当前数据代理尚未配置 Hub 回退地址")
		return
	}
	proxy.ServeHTTP(w, r)
}

func buildReverseProxy(baseURL string) *httputil.ReverseProxy {
	target, err := url.Parse(baseURL)
	if err != nil || target.Host == "" {
		return nil
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	origDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		origDirector(req)
		req.Host = target.Host
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, pErr error) {
		writeAPIError(w, http.StatusBadGateway, http.StatusBadGateway, "转发数据请求至 Hub 失败: "+pErr.Error())
	}
	return proxy
}

// ParseListenPort 辅助从监听地址字符串解析端口号（仅作静态提示用）。
func ParseListenPort(addr string) int {
	_, portStr, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(portStr)
	return n
}

type apiEnvelope struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func writeAPIJSON(w http.ResponseWriter, statusCode int, env apiEnvelope) int {
	raw, _ := json.Marshal(env)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(statusCode)
	_, _ = w.Write(raw)
	return len(raw)
}

func writeAPIError(w http.ResponseWriter, httpStatus, bizCode int, msg string) {
	_ = writeAPIJSON(w, httpStatus, apiEnvelope{
		Code:    bizCode,
		Message: msg,
	})
}
