package secguard

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
)

const maxSubdomainNegCacheEntries = 8192

var (
	subNegMu    sync.RWMutex
	subNegCache = make(map[string]time.Time)
)

// IsSubdomainNotFound 检查指定泛域名前缀是否命中 404 负缓存（避免随机子域名洪水打穿数据库）。
func IsSubdomainNotFound(prefix string) bool {
	cfg := CurrentConfig()
	if !cfg.Enabled || cfg.SubdomainNotFoundTTLSec <= 0 {
		return false
	}
	key := strings.ToLower(strings.TrimSpace(prefix))
	if key == "" {
		return false
	}
	now := time.Now()
	subNegMu.RLock()
	exp, ok := subNegCache[key]
	subNegMu.RUnlock()
	if !ok {
		return false
	}
	if now.After(exp) {
		subNegMu.Lock()
		if cur, exists := subNegCache[key]; exists && now.After(cur) {
			delete(subNegCache, key)
		}
		subNegMu.Unlock()
		return false
	}
	return true
}

// MarkSubdomainNotFound 将确认不存在的泛域名前缀记入短时 404 负缓存（带条目上限防随机域名 OOM）。
func MarkSubdomainNotFound(prefix string) {
	cfg := CurrentConfig()
	if !cfg.Enabled || cfg.SubdomainNotFoundTTLSec <= 0 {
		return
	}
	key := strings.ToLower(strings.TrimSpace(prefix))
	if key == "" {
		return
	}
	now := time.Now()
	exp := now.Add(time.Duration(cfg.SubdomainNotFoundTTLSec) * time.Second)
	subNegMu.Lock()
	if len(subNegCache) >= maxSubdomainNegCacheEntries {
		for k, v := range subNegCache {
			if now.After(v) {
				delete(subNegCache, k)
			}
		}
		if len(subNegCache) >= maxSubdomainNegCacheEntries {
			subNegCache = make(map[string]time.Time)
		}
	}
	subNegCache[key] = exp
	subNegMu.Unlock()
}

// InvalidateSubdomainCacheLocal 仅清理本进程内的泛域名 404 负缓存（留空清全部，供新建应用/改名及集群广播回调使用）。
func InvalidateSubdomainCacheLocal(prefix string) {
	key := strings.ToLower(strings.TrimSpace(prefix))
	subNegMu.Lock()
	if key == "" {
		subNegCache = make(map[string]time.Time)
	} else {
		delete(subNegCache, key)
	}
	subNegMu.Unlock()
}

// InvalidateSubdomainCache 清理本机并向集群广播失效泛域名 404 负缓存，确保新建应用或改名后秒级可访问。
func InvalidateSubdomainCache(ctx context.Context, prefix string) {
	InvalidateSubdomainCacheLocal(prefix)
	clusterbus.Publish(ctx, clusterbus.TopicDomainInvalidate, prefix)
}
