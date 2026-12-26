package gateway

import (
	"net/http"
	"strings"
)

// EnsureVaryHost 在响应头中无损补充 Vary: Host（保留既有 Vary 项如 Accept-Encoding），
// 防止多租户泛域名网关前置的反向代理或 CDN 忽略 Host 头导致主站与应用之间串缓存。
// 供中心网关与纯边缘网关统一复用。
func EnsureVaryHost(hdr http.Header) {
	if hdr == nil {
		return
	}
	for _, existing := range hdr.Values("Vary") {
		for _, token := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "host") {
				return
			}
		}
	}
	hdr.Add("Vary", "Host")
}

// ApplyStaticSiteCacheHeaders 为应用静态网页托管设置防串站缓存策略（中心网关与纯边缘网关共用）：
//   - 统一追加 Vary: Host，并禁止共享反向代理（如未将 $host 纳入 proxy_cache_key 的 Nginx/CDN）跨域名缓存；
//   - HTML 入口页采用 private, no-cache, must-revalidate，保证发版即刻生效；
//   - 其他静态资源（JS/CSS/图片等）允许终端浏览器本地缓存 5 分钟（private, max-age=300）。
func ApplyStaticSiteCacheHeaders(hdr http.Header, contentType string) {
	if hdr == nil {
		return
	}
	EnsureVaryHost(hdr)
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if strings.HasPrefix(ct, "text/html") || strings.HasPrefix(ct, "application/xhtml+xml") {
		hdr.Set("Cache-Control", "private, no-cache, must-revalidate")
		return
	}
	hdr.Set("Cache-Control", "private, max-age=300")
}

// SanitizeMultiTenantCacheHeaders 清洗上游应用返回的缓存响应头（中心网关与纯边缘网关共用），
// 防止租户代码主动下发 Cache-Control: public / s-maxage 等共享缓存指令污染平台主站或其他租户域名。
func SanitizeMultiTenantCacheHeaders(statusCode int, hdr http.Header) {
	if hdr == nil || statusCode == http.StatusSwitchingProtocols {
		return
	}
	EnsureVaryHost(hdr)

	rawCC := strings.TrimSpace(hdr.Get("Cache-Control"))
	hasExpires := strings.TrimSpace(hdr.Get("Expires")) != ""
	if rawCC == "" && !hasExpires {
		return
	}

	var (
		kept       []string
		hasPrivate bool
		hasNoStore bool
		needsGuard = hasExpires
	)
	if rawCC != "" {
		for _, part := range strings.Split(rawCC, ",") {
			token := strings.TrimSpace(part)
			if token == "" {
				continue
			}
			lower := strings.ToLower(token)
			switch {
			case lower == "public":
				needsGuard = true
				continue
			case strings.HasPrefix(lower, "s-maxage="):
				needsGuard = true
				continue
			case lower == "private" || strings.HasPrefix(lower, "private="):
				hasPrivate = true
			case lower == "no-store":
				hasNoStore = true
			case strings.HasPrefix(lower, "max-age="):
				needsGuard = true
			}
			kept = append(kept, token)
		}
	}

	if needsGuard && !hasPrivate && !hasNoStore {
		kept = append([]string{"private"}, kept...)
	}
	if len(kept) > 0 {
		hdr.Set("Cache-Control", strings.Join(kept, ", "))
	}
}
