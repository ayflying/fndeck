package appdata

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
)

const (
	defaultDataTokenCacheTTL = 60 * time.Second
	maxDataTokenCacheEntries = 20000
)

type cachedDataToken struct {
	appID     int64
	expiresAt time.Time
}

var (
	dataTokenCacheMu sync.RWMutex
	dataTokenCache   = make(map[string]cachedDataToken)
)

// getCachedDataTokenAppID 优先从本机内存 TTL 缓存读取 tokenHash 对应的 appID，消除高频 /data/v1/* 请求回查 PG。
func getCachedDataTokenAppID(tokenHash string) (int64, bool) {
	now := time.Now()
	dataTokenCacheMu.RLock()
	entry, ok := dataTokenCache[tokenHash]
	dataTokenCacheMu.RUnlock()
	if !ok {
		return 0, false
	}
	if now.After(entry.expiresAt) {
		dataTokenCacheMu.Lock()
		if cur, exists := dataTokenCache[tokenHash]; exists && now.After(cur.expiresAt) {
			delete(dataTokenCache, tokenHash)
		}
		dataTokenCacheMu.Unlock()
		return 0, false
	}
	return entry.appID, true
}

func setCachedDataTokenAppID(tokenHash string, appID int64) {
	if tokenHash == "" || appID <= 0 {
		return
	}
	now := time.Now()
	dataTokenCacheMu.Lock()
	// 防内存无界增长：超出上限时优先清理已过期条目，仍超限则重置缓存让热应用自然回填
	if len(dataTokenCache) >= maxDataTokenCacheEntries {
		for k, v := range dataTokenCache {
			if now.After(v.expiresAt) {
				delete(dataTokenCache, k)
			}
		}
		if len(dataTokenCache) >= maxDataTokenCacheEntries {
			dataTokenCache = make(map[string]cachedDataToken)
		}
	}
	dataTokenCache[tokenHash] = cachedDataToken{
		appID:     appID,
		expiresAt: now.Add(defaultDataTokenCacheTTL),
	}
	dataTokenCacheMu.Unlock()
}

// InvalidateDataTokenCacheLocal 驱逐本机缓存中指定应用（appID<=0 时清空全部）的 FNDECK_DATA_TOKEN 映射。
func InvalidateDataTokenCacheLocal(appID int64) {
	dataTokenCacheMu.Lock()
	defer dataTokenCacheMu.Unlock()
	if appID <= 0 {
		dataTokenCache = make(map[string]cachedDataToken)
		return
	}
	for k, v := range dataTokenCache {
		if v.appID == appID {
			delete(dataTokenCache, k)
		}
	}
}

// InvalidateDataTokenApp 驱逐指定应用的本机数据令牌缓存，并经 clusterbus 广播至全部 Hub 副本秒级失效。
func InvalidateDataTokenApp(ctx context.Context, appID int64) {
	InvalidateDataTokenCacheLocal(appID)
	if appID > 0 {
		clusterbus.Publish(ctx, clusterbus.TopicDataTokenInvalidate, strconv.FormatInt(appID, 10))
	}
}

// HandleDataTokenInvalidateEvent 处理来自集群事件总线的令牌缓存失效广播。
func HandleDataTokenInvalidateEvent(_ context.Context, rawAppID string) {
	id, err := strconv.ParseInt(strings.TrimSpace(rawAppID), 10, 64)
	if err != nil {
		InvalidateDataTokenCacheLocal(0)
		return
	}
	InvalidateDataTokenCacheLocal(id)
}
