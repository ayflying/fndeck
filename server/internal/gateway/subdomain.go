package gateway

import (
	"net"
	"net/http"
	"strings"

	"github.com/gogf/gf/v2/net/ghttp"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
)

// SubdomainCandidate 表示单级横杠域名 <app>-<ws> 切分出的一组候选 (appSlug, wsSlug)。
type SubdomainCandidate struct {
	AppSlug string
	WsSlug  string
}

// ExtractSubdomainPrefix 从请求 Host 中剥离端口与 .<baseDomain> 后缀，返回前缀标签。
func ExtractSubdomainPrefix(rawHost, baseDomain string) (string, bool) {
	host := strings.ToLower(strings.TrimSpace(rawHost))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	base := strings.ToLower(strings.TrimSpace(baseDomain))
	if base == "" {
		return "", false
	}
	suffix := "." + base
	if !strings.HasSuffix(host, suffix) {
		return "", false
	}
	prefix := strings.TrimSuffix(host, suffix)
	if prefix == "" {
		return "", false
	}
	return prefix, true
}

// SplitSubdomainCandidates 根据前缀生成所有合法的 (appSlug, wsSlug) 候选组合：
// 1. 含点号（兼容旧版 <app>.<ws>.<base_domain>）：仅接受两段切分；
// 2. 不含点号（新版单级泛域名 <app>-<ws>.<base_domain>）：从右往左枚举全部横杠切分点，
//    保证应用或空间自身含横杠（如 my-blog-my-team）时也能通过真实库记录精准匹配。
func SplitSubdomainCandidates(prefix string) []SubdomainCandidate {
	if prefix == "" {
		return nil
	}
	if strings.Contains(prefix, ".") {
		parts := strings.Split(prefix, ".")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return nil
		}
		return []SubdomainCandidate{{AppSlug: parts[0], WsSlug: parts[1]}}
	}
	var list []SubdomainCandidate
	for i := len(prefix) - 1; i > 0; i-- {
		if prefix[i] != '-' {
			continue
		}
		appPart := prefix[:i]
		wsPart := prefix[i+1:]
		if appPart == "" || wsPart == "" || strings.HasSuffix(appPart, "-") || strings.HasPrefix(wsPart, "-") {
			continue
		}
		list = append(list, SubdomainCandidate{AppSlug: appPart, WsSlug: wsPart})
	}
	return list
}

// ParseSubdomainHost 兼容解析标准两段 <app>.<ws>.<base> 或简单单横杠 <app>-<ws>.<base> 结构。
func ParseSubdomainHost(rawHost, baseDomain string) (appSlug, wsSlug string, ok bool) {
	prefix, matched := ExtractSubdomainPrefix(rawHost, baseDomain)
	if !matched {
		return "", "", false
	}
	candidates := SplitSubdomainCandidates(prefix)
	if len(candidates) == 0 {
		return "", "", false
	}
	return candidates[0].AppSlug, candidates[0].WsSlug, true
}

// serveSubdomainPrefix 解析并转发当前基础域名下的泛域名请求（同时支持新单级 <app>-<ws> 与旧两级 <app>.<ws>）。
func (g *Gateway) serveSubdomainPrefix(r *ghttp.Request, prefix string) {
	ctx := r.Context()
	clientIP := secguard.ExtractRealClientIP(r.Request)
	candidates := SplitSubdomainCandidates(prefix)
	if len(candidates) == 0 {
		secguard.RecordAnomaly(ctx, clientIP, "subdomain_404", 1)
		writeGatewayErr(r, http.StatusNotFound, "目标应用不存在")
		return
	}

	// 泛域名 404 短时负缓存：命中直接快速拒绝，防止随机子域名洪水打穿数据库
	if secguard.IsSubdomainNotFound(prefix) {
		secguard.RecordAnomaly(ctx, clientIP, "subdomain_404", 1)
		writeGatewayErr(r, http.StatusNotFound, "目标应用不存在")
		return
	}

	// 单候选（老格式 <app>.<ws> 或仅含 1 个横杠的 <app>-<ws>）走最简直查路径
	if len(candidates) == 1 {
		var ws *entity.Workspaces
		if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Slug: candidates[0].WsSlug}).Scan(&ws); err != nil || ws == nil {
			secguard.MarkSubdomainNotFound(prefix)
			secguard.RecordAnomaly(ctx, clientIP, "subdomain_404", 1)
			writeGatewayErr(r, http.StatusNotFound, "工作空间不存在")
			return
		}
		var appRec *entity.Apps
		if err := dao.Apps.Ctx(ctx).Where(do.Apps{WorkspaceId: ws.Id, Slug: candidates[0].AppSlug}).Scan(&appRec); err != nil || appRec == nil {
			secguard.MarkSubdomainNotFound(prefix)
			secguard.RecordAnomaly(ctx, clientIP, "subdomain_404", 1)
			writeGatewayErr(r, http.StatusNotFound, "目标应用不存在")
			return
		}
		g.serveResolvedApp(r, ws, appRec)
		return
	}

	// 多横杠前缀（如 my-blog-my-team）：批量查出命中的工作空间后再精确匹配应用
	wsSlugs := make([]string, 0, len(candidates))
	for _, c := range candidates {
		wsSlugs = append(wsSlugs, c.WsSlug)
	}
	var wsList []*entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).WhereIn(dao.Workspaces.Columns().Slug, wsSlugs).Scan(&wsList); err != nil || len(wsList) == 0 {
		secguard.MarkSubdomainNotFound(prefix)
		secguard.RecordAnomaly(ctx, clientIP, "subdomain_404", 1)
		writeGatewayErr(r, http.StatusNotFound, "工作空间不存在")
		return
	}
	wsBySlug := make(map[string]*entity.Workspaces, len(wsList))
	for _, w := range wsList {
		wsBySlug[w.Slug] = w
	}

	for _, c := range candidates {
		ws, exists := wsBySlug[c.WsSlug]
		if !exists {
			continue
		}
		var appRec *entity.Apps
		if err := dao.Apps.Ctx(ctx).Where(do.Apps{WorkspaceId: ws.Id, Slug: c.AppSlug}).Scan(&appRec); err == nil && appRec != nil {
			g.serveResolvedApp(r, ws, appRec)
			return
		}
	}
	secguard.MarkSubdomainNotFound(prefix)
	secguard.RecordAnomaly(ctx, clientIP, "subdomain_404", 1)
	writeGatewayErr(r, http.StatusNotFound, "目标应用不存在")
}
