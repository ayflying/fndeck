package gateway

import (
	"context"
	"net"
	"strings"
	"time"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
)

type customDomainCacheEntry struct {
	appID     int64
	expiresAt time.Time
}

// InvalidateDomainCache 清理单个自定义域名（或留空清理全部）的本地路由缓存（供多副本集群广播调用）。
func (g *Gateway) InvalidateDomainCache(domain string) {
	host := strings.ToLower(strings.TrimSpace(domain))
	g.domainMu.Lock()
	if host == "" {
		g.domainCache = make(map[string]customDomainCacheEntry)
	} else {
		delete(g.domainCache, host)
	}
	g.domainMu.Unlock()
}

// resolveCustomDomain 匹配 app_domains 表中已启用的自定义独立域名（带 3 秒短 TTL 内存缓存降低热路径查库压力）。
func (g *Gateway) resolveCustomDomain(ctx context.Context, rawHost string) (*entity.Workspaces, *entity.Apps, string, bool) {
	host := strings.ToLower(strings.TrimSpace(rawHost))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host == "" || host == "localhost" || net.ParseIP(host) != nil {
		return nil, nil, "", false
	}
	// 不拦截平台自身泛域名根
	if host == BaseDomain() {
		return nil, nil, "", false
	}

	var (
		appID  int64
		cached bool
		now    = time.Now()
	)
	g.domainMu.RLock()
	if ent, ok := g.domainCache[host]; ok && now.Before(ent.expiresAt) {
		appID = ent.appID
		cached = true
	}
	g.domainMu.RUnlock()

	if !cached {
		var dom *entity.AppDomains
		err := dao.AppDomains.Ctx(ctx).Where(do.AppDomains{Domain: host, Enabled: true}).Scan(&dom)
		if err == nil && dom != nil {
			appID = dom.AppId
		}
		g.domainMu.Lock()
		// 控制缓存体量上限，防止恶意随机 Host 撑爆内存
		if len(g.domainCache) > 4096 {
			g.domainCache = make(map[string]customDomainCacheEntry)
		}
		g.domainCache[host] = customDomainCacheEntry{
			appID:     appID,
			expiresAt: now.Add(3 * time.Second),
		}
		g.domainMu.Unlock()
	}

	if appID <= 0 {
		return nil, nil, "", false
	}

	var appRec *entity.Apps
	if err := dao.Apps.Ctx(ctx).Where(do.Apps{Id: appID}).Scan(&appRec); err != nil || appRec == nil {
		return nil, nil, "", false
	}
	var ws *entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Id: appRec.WorkspaceId}).Scan(&ws); err != nil || ws == nil {
		return nil, nil, "", false
	}
	return ws, appRec, host, true
}
