package gateway

import (
	"net"
	"net/http"
	"strings"
)

// dangerousProxyResponseHeaders 列出必须从租户应用响应中剥离的反向代理内部指令头，
// 防止租户通过返回 X-Accel-Redirect / X-Sendfile 诱骗前置 Nginx/Caddy 泄露宿主机文件或越权访问内网。
var dangerousProxyResponseHeaders = []string{
	"X-Accel-Redirect",
	"X-Sendfile",
	"X-LiteSpeed-Location",
}

// StripExternalInternalHeaders 清除外部客户端伪造注入的平台内部请求头（中心网关与纯边缘网关共用）。
// 仅保留应用级访问保护令牌头 X-Fndeck-Token；跨网关/跨副本签名头由验签流程单独校验，验签失败后不予信任。
func StripExternalInternalHeaders(req *http.Request) {
	if req == nil || req.Header == nil {
		return
	}
	req.Header.Del("X-Fndeck-Workspace")
	req.Header.Del("X-Fndeck-App")
	req.Header.Del("X-Fndeck-Custom-Domain")
	req.Header.Del("X-Fndeck-Client-IP")
}

// SanitizeTenantResponseHeaders 对租户应用返回的 HTTP 响应头实施多租户纵深隔离清洗（中心网关与纯边缘网关共用）：
//  1. 执行防串站缓存清洗（强制 Vary: Host，降级 public / s-maxage）；
//  2. 剥离 X-Accel-Redirect / X-Sendfile 等反向代理内部指令头，防止租户操控前置代理读取任意文件；
//  3. 清洗 Set-Cookie 中的宽泛 Domain 属性（如 Domain=.fn.example.com），强制收窄为当前应用 Host-Only Cookie，
//     彻底封死同父域名下的跨应用 Cookie 投毒、会话固定与 Cookie Bomb 攻击。
func SanitizeTenantResponseHeaders(statusCode int, hdr http.Header, requestHost string) {
	if hdr == nil || statusCode == http.StatusSwitchingProtocols {
		return
	}
	SanitizeMultiTenantCacheHeaders(statusCode, hdr)

	for _, h := range dangerousProxyResponseHeaders {
		hdr.Del(h)
	}

	rawCookies := hdr.Values("Set-Cookie")
	if len(rawCookies) == 0 {
		return
	}
	expectedHost := normalizeHostOnly(requestHost)
	sanitized := make([]string, 0, len(rawCookies))
	for _, sc := range rawCookies {
		sanitized = append(sanitized, sanitizeSetCookieDomain(sc, expectedHost))
	}
	hdr.Del("Set-Cookie")
	for _, sc := range sanitized {
		hdr.Add("Set-Cookie", sc)
	}
}

// sanitizeSetCookieDomain 移除 Set-Cookie 中指向父域名或其他域名的 Domain 属性，仅允许与当前应用精确同域的 Cookie。
// 移除 Domain 属性后，浏览器会按 RFC 6265 将其作为 Host-Only Cookie 仅发送给当前应用子域名，不影响同应用正常登录态。
func sanitizeSetCookieDomain(rawCookie, expectedHost string) string {
	parts := strings.Split(rawCookie, ";")
	if len(parts) <= 1 {
		return rawCookie
	}
	kept := make([]string, 0, len(parts))
	kept = append(kept, parts[0])
	for _, attr := range parts[1:] {
		trimmed := strings.TrimSpace(attr)
		if trimmed == "" {
			continue
		}
		k, v, hasEq := strings.Cut(trimmed, "=")
		if hasEq && strings.EqualFold(strings.TrimSpace(k), "domain") {
			dom := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(v), "."))
			// 仅当显式声明的 Domain 与当前应用主机完全一致时才保留；父域名（如 .fn.example.com）或第三方域名一律剥离。
			if expectedHost == "" || dom != expectedHost {
				continue
			}
		}
		kept = append(kept, attr)
	}
	return strings.Join(kept, ";")
}

func normalizeHostOnly(rawHost string) string {
	h := strings.ToLower(strings.TrimSpace(rawHost))
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	return strings.TrimSuffix(h, ".")
}
