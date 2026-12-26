package secguard

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
)

const (
	// defaultMaxConnsPerIP 单 IP 默认最大并发在途连接数（防单 IP 慢连接占坑打爆网关，兼顾浏览器多并发与 WebSocket）。
	defaultMaxConnsPerIP = 120
	// maxHostHeaderBytes Host 请求头最大合法字节长度（RFC 1035 域名上限 253 字节 + 端口，防超长畸形 Host 攻击）。
	maxHostHeaderBytes = 255
)

// suspiciousExactPaths 规范化后命中即判为漏洞探测的精确敏感路径（小写比较）。
var suspiciousExactPaths = map[string]struct{}{
	"/.env":                    {},
	"/.env.local":              {},
	"/.env.production":         {},
	"/.env.development":        {},
	"/.env.bak":                {},
	"/.env.example":            {},
	"/.git/config":             {},
	"/.git/head":               {},
	"/.svn/entries":            {},
	"/.ds_store":               {},
	"/.aws/credentials":        {},
	"/.dockerenv":              {},
	"/docker-compose.yml":      {},
	"/docker-compose.yaml":     {},
	"/wp-login.php":            {},
	"/wp-admin":                {},
	"/xmlrpc.php":              {},
	"/phpmyadmin":              {},
	"/pma":                     {},
	"/phpinfo.php":             {},
	"/info.php":                {},
	"/server-status":           {},
	"/actuator":                {},
	"/actuator/env":            {},
	"/actuator/heapdump":       {},
	"/config.php":              {},
	"/backup.sql":              {},
	"/dump.sql":                {},
	"/boaform/admin/formlogin": {},
}

// suspiciousPathPrefixes 规范化后命中即判为漏洞探测的路径前缀（小写比较）。
var suspiciousPathPrefixes = []string{
	"/.git/",
	"/.svn/",
	"/.hg/",
	"/.aws/",
	"/.ssh/",
	"/wp-admin/",
	"/wp-includes/",
	"/wp-content/",
	"/phpmyadmin/",
	"/cgi-bin/",
	"/actuator/",
}

// IsSuspiciousScanPath 对原始路径进行目录穿越检测、URL 解码与 path.Clean 规范化后再匹配漏洞探测特征，
// 彻底封堵通过 //.env、/./.env、/%2eenv、/a/../.env 或空字节绕过防火墙的攻击手法。
func IsSuspiciousScanPath(rawPath string) bool {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" || trimmed == "/" {
		return false
	}
	lowerRaw := strings.ToLower(trimmed)
	// 1. 直接拦截明显的原始路径穿越、编码点号与空字节注入
	if strings.Contains(lowerRaw, "\x00") ||
		strings.Contains(lowerRaw, "%00") ||
		strings.Contains(lowerRaw, "..") ||
		strings.Contains(lowerRaw, "%2e%2e") ||
		strings.Contains(lowerRaw, "%2e.") ||
		strings.Contains(lowerRaw, ".%2e") ||
		strings.Contains(lowerRaw, "\\") {
		return true
	}

	candidates := []string{trimmed}
	if decoded, err := url.PathUnescape(trimmed); err == nil && decoded != trimmed {
		lowerDec := strings.ToLower(decoded)
		if strings.Contains(lowerDec, "\x00") || strings.Contains(lowerDec, "..") || strings.Contains(lowerDec, "\\") {
			return true
		}
		candidates = append(candidates, decoded)
	}

	for _, cand := range candidates {
		cleaned := strings.ToLower(path.Clean("/" + strings.TrimLeft(cand, "/")))
		if cleaned == "/" {
			continue
		}
		if _, ok := suspiciousExactPaths[cleaned]; ok {
			return true
		}
		for _, pref := range suspiciousPathPrefixes {
			if strings.HasPrefix(cleaned, pref) {
				return true
			}
		}
		if strings.HasSuffix(cleaned, "/.env") || strings.HasSuffix(cleaned, "/id_rsa") {
			return true
		}
	}
	return false
}

// ValidateRequestHost 校验外部请求的 Host 头长度与合法字符集，拦截超长畸形 Host 或 CRLF/空白注入攻击。
func ValidateRequestHost(rawHost string) bool {
	host := strings.TrimSpace(rawHost)
	if host == "" {
		return true
	}
	if len(host) > maxHostHeaderBytes {
		return false
	}
	// 拆分端口（兼容 IPv6 [::1]:8000）
	h := host
	if parsedHost, _, err := net.SplitHostPort(host); err == nil {
		h = parsedHost
	}
	h = strings.TrimPrefix(strings.TrimSuffix(h, "]"), "[")
	if h == "" {
		return false
	}
	if net.ParseIP(h) != nil {
		return true
	}
	for i := 0; i < len(h); i++ {
		c := h[i]
		valid := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '-' || c == '.' || c == '_'
		if !valid {
			return false
		}
	}
	return !strings.Contains(h, "..")
}

// CheckTunnelAuthPrecheck 对 /agent/connect、/gateway/connect、/internal/artifacts/download 等免普通限流入口执行防爆破前置门禁：
// 1. 合法正常节点不受业务 QPS 限流影响；
// 2. 但已被列入黑名单或因高频伪造令牌触发全网联防封禁的攻击者 IP 将被直接拦截，不穿透数据库查询。
func CheckTunnelAuthPrecheck(ctx context.Context, req *http.Request) (clientIP string, decision *BlockDecision) {
	if req == nil {
		return "", nil
	}
	clientIP = ExtractRealClientIP(req)
	cfg := CurrentConfig()
	if !cfg.Enabled || clientIP == "" || IsWhitelisted(clientIP) {
		return clientIP, nil
	}
	if IsBlacklisted(clientIP) {
		return clientIP, &BlockDecision{
			HTTPStatus: http.StatusForbidden,
			Code:       "SEC_IP_BLACKLISTED",
			Message:    "来源 IP 已被列入平台黑名单",
		}
	}
	if ban, ok := GetActiveBan(ctx, clientIP); ok {
		return clientIP, &BlockDecision{
			HTTPStatus: http.StatusForbidden,
			Code:       "SEC_IP_TEMP_BANNED",
			Message:    fmt.Sprintf("来源 IP 因异常认证尝试已被临时封禁（剩余约 %d 秒）", ban.RemainingSec),
		}
	}
	return clientIP, nil
}

// RecordAuthFailure 记录一次控制隧道、网关握手或代码包签名认证失败，加重异常积分防令牌爆破（默认 6 次即触发全网联防封禁）。
func RecordAuthFailure(ctx context.Context, req *http.Request, reason string) {
	if req == nil {
		return
	}
	ip := ExtractRealClientIP(req)
	if ip == "" {
		return
	}
	if strings.TrimSpace(reason) == "" {
		reason = "auth_bruteforce"
	}
	RecordAnomaly(ctx, ip, reason, 5)
}

var (
	ipConnMu    sync.Mutex
	ipConnCount = make(map[string]int)
)

// AcquireIPConnSlot 为来源 IP 申请一个在途并发连接槽位，防御单 IP 慢连接/长连接占坑打垮网关；
// 白名单 IP 不受限。调用方必须在请求结束时执行返回的 release 回调。
func AcquireIPConnSlot(ctx context.Context, ip string, maxPerIP int) (release func(), decision *BlockDecision) {
	if ip == "" || IsWhitelisted(ip) {
		return func() {}, nil
	}
	if maxPerIP <= 0 {
		maxPerIP = defaultMaxConnsPerIP
	}
	ipConnMu.Lock()
	cur := ipConnCount[ip]
	if cur >= maxPerIP {
		ipConnMu.Unlock()
		RecordAnomaly(ctx, ip, "ip_conn_flood", 2)
		return nil, &BlockDecision{
			HTTPStatus: http.StatusTooManyRequests,
			Code:       "SEC_IP_CONN_LIMIT",
			Message:    "单 IP 并发连接数超过防火墙上限，请稍后再试",
		}
	}
	ipConnCount[ip] = cur + 1
	ipConnMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			ipConnMu.Lock()
			if n := ipConnCount[ip]; n <= 1 {
				delete(ipConnCount, ip)
			} else {
				ipConnCount[ip] = n - 1
			}
			ipConnMu.Unlock()
		})
	}, nil
}
