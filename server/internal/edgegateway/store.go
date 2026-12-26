// Package edgegateway 实现零主库依赖的纯边缘入口网关：
// 启动仅需 Hub 地址与网关凭据，通过加密长连接接收 Hub 下发的路由/安全/证书/节点快照，
// 100% 纯内存查表路由，承接公网泛域名、自定义域名 SNI HTTPS、静态托管与 Agent 数据隧道，
// 并通过有界排队队列削峰上报访问日志、预聚合用量与 CC 清洗封禁 IP。
package edgegateway

import (
	"crypto/tls"
	"fmt"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"

	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const (
	defaultStaticCacheMaxBytes = 128 * 1024 * 1024 // 边缘静态文件内存缓存默认上限 128MB
	maxStaticCacheEntryBytes   = 8 * 1024 * 1024   // 超过 8MB 的单文件不常驻内存缓存，防单文件挤爆缓存
)

type cachedStaticBlob struct {
	data     []byte
	lastUsed int64
}

type edgeAppLimiter struct {
	qps     int
	limiter *rate.Limiter
}

// Store 维护纯边缘网关的全内存路由、节点令牌哈希、自定义域名 SNI 证书与静态文件 LRU 缓存。
type Store struct {
	mu            sync.RWMutex
	version       int64
	baseDomain    string
	gatewayRegion string
	draining      atomic.Bool
	appsByID      map[int64]*tunnel.EdgeAppRoute
	appsByKey     map[string]*tunnel.EdgeAppRoute // "<ws_slug>/<app_slug>" -> route
	customDomains map[string]int64                // lower host -> appID
	nodesByUID    map[string]tunnel.EdgeNodeInfo
	peerGateways  map[string]string
	peerSecret    string // Hub 下发的边缘间一跳兜底专用派生 HMAC 密钥
	certs         map[string]*tls.Certificate
	fallbackCert  *tls.Certificate

	limitMu  sync.Mutex
	limiters map[int64]*edgeAppLimiter

	staticMu       sync.Mutex
	staticBlobs    map[string]*cachedStaticBlob // "<app_id>:<storage_key>" -> bytes
	staticBytes    int64
	staticMaxBytes int64

	onSnapshot func(*tunnel.EdgeSnapshot) // 快照更新后同步刷新四层 TCP/UDP 监听端口
}

// SetSnapshotCallback 注册快照生效后的异步通知钩子（供四层端口池管理器实时增删端口）。
func (s *Store) SetSnapshotCallback(fn func(*tunnel.EdgeSnapshot)) {
	s.mu.Lock()
	s.onSnapshot = fn
	s.mu.Unlock()
}

// NewStore 初始化边缘纯内存路由与缓存存储。
func NewStore(fallbackCertFile, fallbackKeyFile string, maxStaticCacheMB int) *Store {
	maxBytes := int64(defaultStaticCacheMaxBytes)
	if maxStaticCacheMB > 0 {
		maxBytes = int64(maxStaticCacheMB) * 1024 * 1024
	}
	st := &Store{
		appsByID:       make(map[int64]*tunnel.EdgeAppRoute),
		appsByKey:      make(map[string]*tunnel.EdgeAppRoute),
		customDomains:  make(map[string]int64),
		nodesByUID:     make(map[string]tunnel.EdgeNodeInfo),
		peerGateways:   make(map[string]string),
		certs:          make(map[string]*tls.Certificate),
		limiters:       make(map[int64]*edgeAppLimiter),
		staticBlobs:    make(map[string]*cachedStaticBlob),
		staticMaxBytes: maxBytes,
	}
	if strings.TrimSpace(fallbackCertFile) != "" && strings.TrimSpace(fallbackKeyFile) != "" {
		if pair, err := tls.LoadX509KeyPair(strings.TrimSpace(fallbackCertFile), strings.TrimSpace(fallbackKeyFile)); err == nil {
			st.fallbackCert = &pair
		}
	}
	return st
}

// ApplySnapshot 原子替换边缘网关的全内存快照，并同步更新本地安全配置与全网联防封禁表。
func (s *Store) ApplySnapshot(snap *tunnel.EdgeSnapshot) {
	if snap == nil {
		return
	}
	appsByID := make(map[int64]*tunnel.EdgeAppRoute, len(snap.Apps))
	appsByKey := make(map[string]*tunnel.EdgeAppRoute, len(snap.Apps))
	// 记录新快照中仍被引用的静态存储键，清理已下线/换版应用的陈旧静态内存缓存，防长期发版内存无效占用。
	validStaticKeys := make(map[string]struct{})
	for i := range snap.Apps {
		cp := snap.Apps[i]
		appsByID[cp.AppID] = &cp
		key := strings.ToLower(strings.TrimSpace(cp.WorkspaceSlug)) + "/" + strings.ToLower(strings.TrimSpace(cp.AppSlug))
		appsByKey[key] = &cp
		if cp.StaticSite != nil {
			for _, ent := range cp.StaticSite.Entries {
				if strings.TrimSpace(ent.StorageKey) != "" {
					validStaticKeys[fmt.Sprintf("%d:%s", cp.AppID, ent.StorageKey)] = struct{}{}
				}
			}
		}
	}

	customDomains := make(map[string]int64, len(snap.CustomDomains))
	for host, appID := range snap.CustomDomains {
		h := strings.ToLower(strings.TrimSpace(host))
		if h != "" && appID > 0 {
			customDomains[h] = appID
		}
	}

	nodesByUID := make(map[string]tunnel.EdgeNodeInfo, len(snap.Nodes))
	for uid, info := range snap.Nodes {
		nodesByUID[strings.TrimSpace(uid)] = info
	}

	peerGateways := make(map[string]string, len(snap.PeerGateways))
	for uid, u := range snap.PeerGateways {
		peerGateways[strings.TrimSpace(uid)] = strings.TrimRight(strings.TrimSpace(u), "/")
	}

	certs := make(map[string]*tls.Certificate, len(snap.Certs))
	for _, c := range snap.Certs {
		host := strings.ToLower(strings.TrimSpace(c.Domain))
		if host == "" || strings.TrimSpace(c.CertPEM) == "" || strings.TrimSpace(c.KeyPEM) == "" {
			continue
		}
		if pair, err := tls.X509KeyPair([]byte(c.CertPEM), []byte(c.KeyPEM)); err == nil {
			p := pair
			certs[host] = &p
		}
	}

	s.mu.Lock()
	s.version = snap.Version
	if strings.TrimSpace(snap.BaseDomain) != "" {
		s.baseDomain = strings.ToLower(strings.TrimSpace(snap.BaseDomain))
	}
	s.gatewayRegion = strings.TrimSpace(snap.GatewayRegion)
	s.appsByID = appsByID
	s.appsByKey = appsByKey
	s.customDomains = customDomains
	s.nodesByUID = nodesByUID
	s.peerGateways = peerGateways
	if secret := strings.TrimSpace(snap.PeerSecret); secret != "" {
		s.peerSecret = secret
	}
	s.certs = certs
	s.mu.Unlock()
	s.pruneStaleStaticBlobs(validStaticKeys)
	s.pruneStaleLimiters(appsByID)

	s.draining.Store(snap.Draining)
	secguard.ApplyConfig(snap.SecurityConfig)
	if len(snap.Bans) > 0 {
		secguard.ApplySyncedBanList(secguard.BanSyncPayload{
			FullSync: true,
			Bans:     snap.Bans,
		})
	}
	s.mu.RLock()
	cb := s.onSnapshot
	s.mu.RUnlock()
	if cb != nil {
		go cb(snap)
	}
}

// SetDraining 实时切换排空维护标记（/health 立即返回 503，方便外层 LB/CDN 自动摘流）。
func (s *Store) SetDraining(draining bool) {
	s.draining.Store(draining)
}

// IsDraining 返回当前网关是否处于排空维护状态。
func (s *Store) IsDraining() bool {
	return s.draining.Load()
}

// BaseDomain 返回当前生效的平台泛域名后缀。
func (s *Store) BaseDomain() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.baseDomain == "" {
		return "fn.local.test"
	}
	return s.baseDomain
}

// GatewayRegion 返回当前边缘网关所属地域/分组标识（供非粘性路由做同区节点亲和调度）。
func (s *Store) GatewayRegion() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.gatewayRegion
}

// SnapshotVersion 返回当前内存快照版本号（0 表示尚未完成首次同步）。
func (s *Store) SnapshotVersion() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.version
}

// LookupByAppID 按应用主键 ID 在内存中 O(1) 查找路由快照（供四层 TCP/UDP 端口转发使用）。
func (s *Store) LookupByAppID(appID int64) (*tunnel.EdgeAppRoute, bool) {
	s.mu.RLock()
	rec, ok := s.appsByID[appID]
	s.mu.RUnlock()
	return rec, ok
}

// LookupBySlug 按工作空间与应用的 slug 在内存中 O(1) 查找路由快照。
func (s *Store) LookupBySlug(wsSlug, appSlug string) (*tunnel.EdgeAppRoute, bool) {
	key := strings.ToLower(strings.TrimSpace(wsSlug)) + "/" + strings.ToLower(strings.TrimSpace(appSlug))
	s.mu.RLock()
	rec, ok := s.appsByKey[key]
	s.mu.RUnlock()
	return rec, ok
}

// LookupByCustomDomain 按自定义域名在内存中 O(1) 查找目标应用路由快照。
func (s *Store) LookupByCustomDomain(host string) (*tunnel.EdgeAppRoute, bool) {
	h := strings.ToLower(strings.TrimSpace(host))
	s.mu.RLock()
	appID, ok := s.customDomains[h]
	if !ok {
		s.mu.RUnlock()
		return nil, false
	}
	rec, exists := s.appsByID[appID]
	s.mu.RUnlock()
	return rec, exists
}

// LookupNode 按节点 UID 查询节点元信息（含直连入口与令牌哈希）。
func (s *Store) LookupNode(nodeUID string) (tunnel.EdgeNodeInfo, bool) {
	s.mu.RLock()
	info, ok := s.nodesByUID[strings.TrimSpace(nodeUID)]
	s.mu.RUnlock()
	return info, ok
}

// VerifyAgentToken 使用内存快照中的 SHA-256 哈希完成 Agent 身份鉴权，Hub 短暂重启期间照常可用。
func (s *Store) VerifyAgentToken(nodeUID, agentToken string) bool {
	info, ok := s.LookupNode(nodeUID)
	if !ok || strings.TrimSpace(info.AgentTokenHash) == "" {
		return false
	}
	return crypto.SHA256Hex(strings.TrimSpace(agentToken)) == strings.TrimSpace(info.AgentTokenHash)
}

// LookupPeerGateway 查询某算力节点当前在其他健康网关上的兜底 PeerURL。
func (s *Store) LookupPeerGateway(nodeUID string) string {
	s.mu.RLock()
	u := s.peerGateways[strings.TrimSpace(nodeUID)]
	s.mu.RUnlock()
	return u
}

// PeerSecret 返回边缘网关间一跳兜底转发专用的派生 HMAC 密钥。
func (s *Store) PeerSecret() string {
	s.mu.RLock()
	secret := s.peerSecret
	s.mu.RUnlock()
	return secret
}

// GetCertificate 按 TLS SNI 返回自定义域名证书，未命中时回落至可选默认泛域名证书。
func (s *Store) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	host := ""
	if hello != nil {
		host = strings.ToLower(strings.TrimSpace(hello.ServerName))
	}
	s.mu.RLock()
	if host != "" {
		if cert, ok := s.certs[host]; ok && cert != nil {
			s.mu.RUnlock()
			return cert, nil
		}
	}
	fallback := s.fallbackCert
	s.mu.RUnlock()
	if fallback != nil {
		return fallback, nil
	}
	return nil, tls.RecordHeaderError{Msg: "未找到匹配的 SNI 证书"}
}

// AllowAppQPS 边缘本地应用级令牌桶限流（无须访问中心 Redis）。
func (s *Store) AllowAppQPS(appID int64, qps int) bool {
	if qps <= 0 {
		return true
	}
	s.limitMu.Lock()
	ent, ok := s.limiters[appID]
	if !ok || ent.qps != qps {
		burst := qps * 2
		if burst < 10 {
			burst = 10
		}
		ent = &edgeAppLimiter{
			qps:     qps,
			limiter: rate.NewLimiter(rate.Limit(qps), burst),
		}
		s.limiters[appID] = ent
	}
	lim := ent.limiter
	s.limitMu.Unlock()
	return lim.Allow()
}

// MatchStaticEntry 按与中心网关一致的静态托管规则在纯内存中匹配静态文件元信息。
func MatchStaticEntry(site *tunnel.EdgeStaticSite, hasBackend bool, reqPath string) (*tunnel.EdgeStaticEntry, bool) {
	if site == nil || len(site.Entries) == 0 {
		return nil, false
	}
	clean := path.Clean("/" + strings.TrimSpace(reqPath))
	if hasBackend && (clean == "/api" || strings.HasPrefix(clean, "/api/")) {
		return nil, false
	}
	rel := strings.TrimPrefix(clean, "/")
	if rel == "" {
		rel = "index.html"
	}
	if ent, ok := site.Entries[rel]; ok {
		cp := ent
		return &cp, true
	}
	dirIndex := strings.TrimSuffix(rel, "/") + "/index.html"
	if ent, ok := site.Entries[dirIndex]; ok {
		cp := ent
		return &cp, true
	}
	// SPA 回退：开启 spa_fallback 且路径不带文件扩展名时回落根目录 index.html
	if site.SPAFallback && path.Ext(rel) == "" {
		if ent, ok := site.Entries["index.html"]; ok {
			cp := ent
			return &cp, true
		}
	}
	return nil, false
}

// GetStaticBlob 读取边缘静态文件内存缓存并刷新 LRU 时间戳。
func (s *Store) GetStaticBlob(cacheKey string) ([]byte, bool) {
	s.staticMu.Lock()
	defer s.staticMu.Unlock()
	ent, ok := s.staticBlobs[cacheKey]
	if !ok {
		return nil, false
	}
	ent.lastUsed = time.Now().UnixNano()
	return ent.data, true
}

// PutStaticBlob 写入边缘静态文件内存缓存，超出容量上限时按最久未使用（LRU）自动淘汰。
func (s *Store) PutStaticBlob(cacheKey string, data []byte) {
	size := int64(len(data))
	if size <= 0 || size > maxStaticCacheEntryBytes || size > s.staticMaxBytes {
		return
	}
	s.staticMu.Lock()
	defer s.staticMu.Unlock()
	if old, ok := s.staticBlobs[cacheKey]; ok {
		s.staticBytes -= int64(len(old.data))
		delete(s.staticBlobs, cacheKey)
	}
	for s.staticBytes+size > s.staticMaxBytes && len(s.staticBlobs) > 0 {
		var oldestKey string
		var oldestTS int64
		for k, v := range s.staticBlobs {
			if oldestKey == "" || v.lastUsed < oldestTS {
				oldestKey = k
				oldestTS = v.lastUsed
			}
		}
		if oldestKey == "" {
			break
		}
		s.staticBytes -= int64(len(s.staticBlobs[oldestKey].data))
		delete(s.staticBlobs, oldestKey)
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	s.staticBlobs[cacheKey] = &cachedStaticBlob{
		data:     cp,
		lastUsed: time.Now().UnixNano(),
	}
	s.staticBytes += size
}

// pruneStaleStaticBlobs 在收到新快照后淘汰已被新版本替代或已删除应用的静态内存缓存条目。
func (s *Store) pruneStaleStaticBlobs(validKeys map[string]struct{}) {
	s.staticMu.Lock()
	defer s.staticMu.Unlock()
	for k, v := range s.staticBlobs {
		if _, ok := validKeys[k]; !ok {
			s.staticBytes -= int64(len(v.data))
			delete(s.staticBlobs, k)
		}
	}
	if s.staticBytes < 0 {
		s.staticBytes = 0
	}
}

// pruneStaleLimiters 在快照刷新后释放已下线/删除应用的限流器条目，防止长期运行限流表无界增长。
func (s *Store) pruneStaleLimiters(activeApps map[int64]*tunnel.EdgeAppRoute) {
	s.limitMu.Lock()
	for appID := range s.limiters {
		if _, ok := activeApps[appID]; !ok {
			delete(s.limiters, appID)
		}
	}
	s.limitMu.Unlock()
}
