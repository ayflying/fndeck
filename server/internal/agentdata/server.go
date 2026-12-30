// Package agentdata 提供运行在托管数据节点 Agent 内的就近三协议数据代理：
//   - HTTP 数据代理（默认 :18081）：承接 /data/v1/sql 与 /data/v1/kv，零驱动依赖，最适合轻量云函数与 AI 迷你工具；
//   - PG 原生线协议代理（默认 :15432）：兼容 PostgreSQL v3 协议，支持标准 DATABASE_URL / FNDECK_PG_*，底层真实 PG 端口与密码永不暴露；
//   - Redis 原生 RESP 协议代理（默认 :16379）：兼容 RESP2 与 Cluster/Sentinel/单机，按应用前缀硬隔离，支持 REDIS_URL / FNDECK_REDIS_*。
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
	"sync/atomic"
	"time"

	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const (
	// DefaultListenAddr 为 Agent 本地 HTTP 数据代理默认监听地址（设为空或 off 可关闭）。
	DefaultListenAddr = ":18081"
)

// Config 定义 Agent 本地三协议数据代理启动配置。
type Config struct {
	ListenAddr      string // HTTP 数据代理监听地址（默认 ":18081"，设为 off 关闭）
	AdvertiseURL    string // 可选：对外显式宣告 HTTP 基地址（不含 /data/v1，如 "http://10.7.0.10:18081"）
	PGListenAddr    string // PG 原生线协议代理监听地址（默认 ":15432"，设为 off 关闭）
	RedisListenAddr string // Redis 原生 RESP 协议代理监听地址（默认 ":16379"，设为 off 关闭）
	AdvertiseHost   string // 可选：对外显式宣告 PG/Redis 线协议代理主机（如 "10.7.0.10"）
	FallbackHub     string // 初始回退 Hub HTTP 基地址（快照未到达前兜底，通常从 FNDECK_HUB_WS_URL 推导）
}

type usageBucket struct {
	ru int64
	wu int64
}

type wireKind uint8

const (
	wireKindPG wireKind = iota + 1
	wireKindRedis
)

type activeWireConn struct {
	id    uint64
	kind  wireKind
	dsn   string
	conns []net.Conn
}

// Server 承载 Agent 本地 HTTP (/data/v1/*) + PG (:15432) + Redis (:16379) 就近数据代理服务。
type Server struct {
	cfg   Config
	pools *poolManager

	mu            sync.RWMutex
	port          int
	pgPort        int
	redisPort     int
	snapVersion   int64
	hubBaseURL    string
	hubProxy      *httputil.ReverseProxy
	appsByToken   map[string]*tunnel.DataProxyAppEntry
	appsByID      map[int64]*tunnel.DataProxyAppEntry
	httpServer    *http.Server
	listener      net.Listener
	pgListener    net.Listener
	redisListener net.Listener

	wireMu    sync.Mutex
	wireSeq   atomic.Uint64
	wireConns map[int64]map[uint64]*activeWireConn

	usageMu sync.Mutex
	usage   map[int64]*usageBucket
}

// New 创建 Agent 本地数据代理实例。
func New(cfg Config) *Server {
	s := &Server{
		cfg:         cfg,
		pools:       newPoolManager(),
		appsByToken: make(map[string]*tunnel.DataProxyAppEntry),
		appsByID:    make(map[int64]*tunnel.DataProxyAppEntry),
		wireConns:   make(map[int64]map[uint64]*activeWireConn),
		usage:       make(map[int64]*usageBucket),
	}
	if base := strings.TrimRight(strings.TrimSpace(cfg.FallbackHub), "/"); base != "" {
		s.hubBaseURL = base
		s.hubProxy = buildReverseProxy(base)
	}
	return s
}

// DeriveHubHTTPBaseURL 从 Agent 的 WebSocket 隧道地址（支持逗号分隔多地址）推导出首个有效 Hub HTTP 基地址（https://host）。
func DeriveHubHTTPBaseURL(hubWSURL string) string {
	for _, item := range strings.Split(hubWSURL, ",") {
		u, err := url.Parse(strings.TrimSpace(item))
		if err != nil || u.Host == "" {
			continue
		}
		scheme := "http"
		if strings.EqualFold(u.Scheme, "wss") || strings.EqualFold(u.Scheme, "https") {
			scheme = "https"
		}
		return scheme + "://" + u.Host
	}
	return ""
}

// Start 启动 Agent 本地 HTTP、PG 与 Redis 三协议数据代理监听（受 ctx 生命周期控制）。
func (s *Server) Start(ctx context.Context) error {
	var firstErr error

	// 1. HTTP 数据代理（默认 :18081，端口冲突时自动向后顺延最多 20 个端口）
	if !isDisabledListenAddr(s.cfg.ListenAddr) {
		ln, err := listenTCPWithPortFallback(strings.TrimSpace(s.cfg.ListenAddr), 20)
		if err != nil {
			firstErr = err
		} else {
			port := tcpListenerPort(ln)
			if reqPort := ParseListenPort(s.cfg.ListenAddr); reqPort > 0 && port != reqPort {
				fmt.Fprintf(os.Stderr, "[agent-data-proxy] HTTP 代理端口 %d 已被占用，已自动顺延监听 :%d\n", reqPort, port)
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
		}
	}

	// 2. PG 原生线协议代理（:15432）
	if err := s.startPGProxy(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "[agent-data-proxy] PG 线协议代理监听(%s)启动失败: %v\n", s.cfg.PGListenAddr, err)
		if firstErr == nil {
			firstErr = err
		}
	}

	// 3. Redis 原生 RESP 协议代理（:16379）
	if err := s.startRedisProxy(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "[agent-data-proxy] Redis 线协议代理监听(%s)启动失败: %v\n", s.cfg.RedisListenAddr, err)
		if firstErr == nil {
			firstErr = err
		}
	}

	go func() {
		<-ctx.Done()
		_ = s.Stop(context.Background())
	}()

	// 只要至少成功开启一个协议监听即认为可运行，全部失败才返回错误
	if s.Port() > 0 || s.PGProxyPort() > 0 || s.RedisProxyPort() > 0 {
		return nil
	}
	return firstErr
}

// Stop 优雅关闭 Agent 本地全部数据代理监听、踢断全部活跃线协议连接并释放连接池。
func (s *Server) Stop(ctx context.Context) error {
	s.mu.Lock()
	srv := s.httpServer
	pgLn := s.pgListener
	rdLn := s.redisListener
	s.httpServer = nil
	s.listener = nil
	s.pgListener = nil
	s.redisListener = nil
	s.port = 0
	s.pgPort = 0
	s.redisPort = 0
	s.mu.Unlock()

	var err error
	if srv != nil {
		shutCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = srv.Shutdown(shutCtx)
		cancel()
	}
	if pgLn != nil {
		_ = pgLn.Close()
	}
	if rdLn != nil {
		_ = rdLn.Close()
	}
	s.closeAllWireConns()
	s.pools.closeAll()
	return err
}

// Port 返回当前实际监听的 HTTP 数据代理端口（未启用时返回 0）。
func (s *Server) Port() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.port
}

// HandleSyncDataProxy 实现 tunnel.DataProxyHandler：
// 1. 原子替换 Hub 下发的最新数据代理快照；
// 2. 回收不再使用的 PG/Redis 连接池；
// 3. 立即踢断已冻结、欠费拦截、被移除或底层 DSN 变更的应用活跃 PG/Redis 代理长连接。
func (s *Server) HandleSyncDataProxy(_ context.Context, snap tunnel.DataProxySnapshot) error {
	byToken := make(map[string]*tunnel.DataProxyAppEntry, len(snap.Apps))
	byID := make(map[int64]*tunnel.DataProxyAppEntry, len(snap.Apps))
	activePG := make(map[string]struct{}, len(snap.Apps)*2)
	activeRedis := make(map[string]struct{}, len(snap.Apps))

	for i := range snap.Apps {
		cp := snap.Apps[i]
		hash := strings.ToLower(strings.TrimSpace(cp.DataTokenHash))
		if hash == "" || cp.AppID <= 0 {
			continue
		}
		entry := &cp
		byToken[hash] = entry
		byID[entry.AppID] = entry
		if entry.PgWriteDSN != "" {
			activePG[strings.TrimSpace(entry.PgWriteDSN)] = struct{}{}
		}
		if entry.PgReadDSN != "" {
			activePG[strings.TrimSpace(entry.PgReadDSN)] = struct{}{}
		}
		if entry.RedisDSN != "" {
			activeRedis[redisPoolKey(entry.RedisDSN, entry.RedisMaster)] = struct{}{}
		}
	}

	s.mu.Lock()
	s.snapVersion = snap.Version
	s.appsByToken = byToken
	s.appsByID = byID
	if hubURL := strings.TrimRight(strings.TrimSpace(snap.HubAPIURL), "/"); hubURL != "" && hubURL != s.hubBaseURL {
		s.hubBaseURL = hubURL
		s.hubProxy = buildReverseProxy(hubURL)
	}
	s.mu.Unlock()

	s.reconcileWireConns(byID)
	s.pools.retain(activePG, activeRedis)
	return nil
}

// CollectDataProxyHeartbeat 返回当前三协议监听端口、显式宣告地址及自上次心跳以来精确累积的 RU/WU 增量（原子取出清零）。
func (s *Server) CollectDataProxyHeartbeat() tunnel.DataProxyHeartbeatInfo {
	s.mu.RLock()
	httpPort := s.port
	pgPort := s.pgPort
	rdPort := s.redisPort
	advURL := strings.TrimRight(strings.TrimSpace(s.cfg.AdvertiseURL), "/")
	advHost := strings.TrimSpace(s.cfg.AdvertiseHost)
	s.mu.RUnlock()

	if httpPort <= 0 && pgPort <= 0 && rdPort <= 0 {
		return tunnel.DataProxyHeartbeatInfo{}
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

	return tunnel.DataProxyHeartbeatInfo{
		HTTPPort:      httpPort,
		HTTPURL:       advURL,
		PGPort:        pgPort,
		RedisPort:     rdPort,
		AdvertiseHost: advHost,
		Deltas:        deltas,
	}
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

func (s *Server) canAcceptWireConn(appID int64, kind wireKind, maxAllowed int) bool {
	s.wireMu.Lock()
	defer s.wireMu.Unlock()
	m := s.wireConns[appID]
	cnt := 0
	for _, c := range m {
		if c != nil && c.kind == kind {
			cnt++
		}
	}
	return cnt < maxAllowed
}

func (s *Server) registerWireConn(appID int64, kind wireKind, dsn string, conns ...net.Conn) uint64 {
	id := s.wireSeq.Add(1)
	s.wireMu.Lock()
	m, ok := s.wireConns[appID]
	if !ok {
		m = make(map[uint64]*activeWireConn)
		s.wireConns[appID] = m
	}
	m[id] = &activeWireConn{
		id:    id,
		kind:  kind,
		dsn:   strings.TrimSpace(dsn),
		conns: conns,
	}
	s.wireMu.Unlock()
	return id
}

func (s *Server) unregisterWireConn(appID int64, id uint64) {
	s.wireMu.Lock()
	if m, ok := s.wireConns[appID]; ok {
		delete(m, id)
		if len(m) == 0 {
			delete(s.wireConns, appID)
		}
	}
	s.wireMu.Unlock()
}

// reconcileWireConns 在快照刷新时主动断开冻结、欠费、下线或底层 DSN 变更的 PG/Redis 代理长连接。
func (s *Server) reconcileWireConns(latest map[int64]*tunnel.DataProxyAppEntry) {
	var toClose []net.Conn
	s.wireMu.Lock()
	for appID, m := range s.wireConns {
		entry := latest[appID]
		for id, wc := range m {
			kill := false
			if entry == nil || entry.DataFrozen || entry.BlockedStatus > 0 {
				kill = true
			} else if wc.kind == wireKindPG {
				if !entry.EnablePostgres || strings.TrimSpace(entry.PgWriteDSN) == "" || strings.TrimSpace(entry.PgWriteDSN) != wc.dsn {
					kill = true
				}
			} else if wc.kind == wireKindRedis {
				if strings.TrimSpace(entry.RedisDSN) == "" || strings.TrimSpace(entry.RedisDSN) != wc.dsn {
					kill = true
				}
			}
			if kill {
				toClose = append(toClose, wc.conns...)
				delete(m, id)
			}
		}
		if len(m) == 0 {
			delete(s.wireConns, appID)
		}
	}
	s.wireMu.Unlock()

	for _, c := range toClose {
		if c != nil {
			_ = c.Close()
		}
	}
}

func (s *Server) closeAllWireConns() {
	s.reconcileWireConns(nil)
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

// listenTCPWithPortFallback 优先绑定目标 TCP 地址；若目标端口已被宿主机其他进程占用（address already in use）
// 且端口 > 0，则自动向后顺延探测最多 maxShift 个相邻端口，防止因单机端口冲突导致就近数据代理静默降级失效。
func listenTCPWithPortFallback(addr string, maxShift int) (net.Listener, error) {
	addr = strings.TrimSpace(addr)
	ln, err := net.Listen("tcp", addr)
	if err == nil || maxShift <= 0 {
		return ln, err
	}
	host, portStr, splitErr := net.SplitHostPort(addr)
	if splitErr != nil {
		return nil, err
	}
	basePort, convErr := strconv.Atoi(portStr)
	if convErr != nil || basePort <= 0 {
		return nil, err
	}
	for step := 1; step <= maxShift; step++ {
		nextPort := basePort + step
		if nextPort > 65535 {
			break
		}
		candidate := net.JoinHostPort(host, strconv.Itoa(nextPort))
		if ln2, err2 := net.Listen("tcp", candidate); err2 == nil {
			return ln2, nil
		}
	}
	return nil, err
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
