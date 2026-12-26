// Package secguard 提供应用层安全防护能力：
// 1. 基于 TrustedProxies 的防伪造真实来源 IP 提取；
// 2. IP 白名单 / 黑名单（支持单 IP 与 CIDR）、单 IP 分布式 QPS 限流与敏感扫描路径拦截；
// 3. 异常高频访问自动临时封禁（Redis 跨副本共享 + 本地降级）与一键解封；
// 4. 泛域名 404 负缓存时长配置与 Serverless 冷启动并发/单 IP 频控闸门。
package secguard

import (
	"context"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/gogf/gf/v2/net/ghttp"
)

// SecurityConfig 定义系统管理中的安全防护动态配置（保存在 system_settings 并通过 clusterbus 热同步）。
type SecurityConfig struct {
	Enabled                 bool     `json:"enabled"`                     // 安全防护总开关
	TrustedProxies          []string `json:"trusted_proxies"`             // 可信反向代理网段/IP（仅当直连来源命中此列表时才解析转发头）
	TrustCDNHeaders         bool     `json:"trust_cdn_headers"`           // 是否在命中可信代理时优先信任 CDN 源 IP 头（CF-Connecting-IP / True-Client-IP）
	IPPerSecQPS             int      `json:"ip_per_sec_qps"`              // 单 IP 全局每秒最大请求数（瞬时允许 2 倍突刺，0 不限）
	AutoBanEnabled          bool     `json:"auto_ban_enabled"`            // 是否开启异常高频自动临时封禁
	AutoBanWindowSec        int      `json:"auto_ban_window_sec"`         // 异常累计统计窗口（秒）
	AutoBanThreshold        int      `json:"auto_ban_threshold"`          // 窗口内异常积分达到该阈值即自动临时封禁（0 不封禁）
	AutoBanDurationSec      int      `json:"auto_ban_duration_sec"`       // 自动临时封禁时长（秒）
	BlockSuspiciousScan     bool     `json:"block_suspicious_scan"`       // 是否快速拦截常见漏洞探测路径（/.env、/.git、/wp-login.php 等）并加重计分
	SubdomainNotFoundTTLSec int      `json:"subdomain_not_found_ttl_sec"` // 泛域名不存在应用的 404 负缓存时长（秒，0 关闭负缓存）
	ColdStartMaxConcurrent  int      `json:"cold_start_max_concurrent"`   // 单个节点池同时冷启动不同应用的最大并发数（0 不限）
	ColdStartIPPerMin       int      `json:"cold_start_ip_per_min"`       // 单 IP 每分钟最多触发的冷启动次数（0 不限）
	WhitelistIPs            []string `json:"whitelist_ips"`               // 永久放行白名单（单 IP 或 CIDR，跳过限流、自动封禁与冷启动单 IP 频控）
	BlacklistIPs            []string `json:"blacklist_ips"`               // 永久拒绝黑名单（单 IP 或 CIDR，直接返回 403）
}

// DefaultConfig 返回开箱即用且不误伤正常业务的安全防护基线配置。
func DefaultConfig() SecurityConfig {
	return SecurityConfig{
		Enabled: true,
		TrustedProxies: []string{
			"127.0.0.1/32",
			"::1/128",
			"10.0.0.0/8",
			"172.16.0.0/12",
			"192.168.0.0/16",
		},
		IPPerSecQPS:             60,
		AutoBanEnabled:          true,
		AutoBanWindowSec:        60,
		AutoBanThreshold:        30,
		AutoBanDurationSec:      900,
		BlockSuspiciousScan:     true,
		SubdomainNotFoundTTLSec: 30,
		ColdStartMaxConcurrent:  8,
		ColdStartIPPerMin:       12,
		WhitelistIPs:            []string{"127.0.0.1/32", "::1/128"},
		BlacklistIPs:            []string{},
	}
}

type ipMatcher struct {
	nets []*net.IPNet
	ips  map[string]struct{}
}

func compileIPMatcher(entries []string) *ipMatcher {
	m := &ipMatcher{
		ips: make(map[string]struct{}),
	}
	for _, raw := range entries {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if strings.Contains(s, "/") {
			if _, ipNet, err := net.ParseCIDR(s); err == nil && ipNet != nil {
				m.nets = append(m.nets, ipNet)
			}
			continue
		}
		if parsed := net.ParseIP(s); parsed != nil {
			m.ips[parsed.String()] = struct{}{}
		}
	}
	return m
}

func (m *ipMatcher) Match(rawIP string) bool {
	if m == nil {
		return false
	}
	parsed := net.ParseIP(strings.TrimSpace(rawIP))
	if parsed == nil {
		return false
	}
	if _, ok := m.ips[parsed.String()]; ok {
		return true
	}
	for _, n := range m.nets {
		if n.Contains(parsed) {
			return true
		}
	}
	return false
}

// NormalizeConfig 清洗并校验安全防护配置，去除非法/重复 IP 项并校正边界值。
func NormalizeConfig(in SecurityConfig) SecurityConfig {
	cleanIPList := func(list []string) []string {
		out := make([]string, 0, len(list))
		seen := make(map[string]struct{}, len(list))
		for _, item := range list {
			s := strings.TrimSpace(item)
			if s == "" {
				continue
			}
			if strings.Contains(s, "/") {
				if _, ipNet, err := net.ParseCIDR(s); err == nil && ipNet != nil {
					norm := ipNet.String()
					if _, dup := seen[norm]; !dup {
						seen[norm] = struct{}{}
						out = append(out, norm)
					}
				}
				continue
			}
			if parsed := net.ParseIP(s); parsed != nil {
				norm := parsed.String()
				if _, dup := seen[norm]; !dup {
					seen[norm] = struct{}{}
					out = append(out, norm)
				}
			}
		}
		return out
	}

	if in.IPPerSecQPS < 0 {
		in.IPPerSecQPS = 0
	}
	if in.AutoBanWindowSec < 10 {
		in.AutoBanWindowSec = 60
	}
	if in.AutoBanWindowSec > 3600 {
		in.AutoBanWindowSec = 3600
	}
	if in.AutoBanThreshold < 0 {
		in.AutoBanThreshold = 0
	}
	if in.AutoBanDurationSec < 30 {
		in.AutoBanDurationSec = 900
	}
	if in.AutoBanDurationSec > 7*24*3600 {
		in.AutoBanDurationSec = 7 * 24 * 3600
	}
	if in.SubdomainNotFoundTTLSec < 0 {
		in.SubdomainNotFoundTTLSec = 0
	}
	if in.SubdomainNotFoundTTLSec > 300 {
		in.SubdomainNotFoundTTLSec = 300
	}
	if in.ColdStartMaxConcurrent < 0 {
		in.ColdStartMaxConcurrent = 0
	}
	if in.ColdStartIPPerMin < 0 {
		in.ColdStartIPPerMin = 0
	}
	in.TrustedProxies = cleanIPList(appendExtraEnvTrustedProxies(in.TrustedProxies))
	in.WhitelistIPs = cleanIPList(in.WhitelistIPs)
	in.BlacklistIPs = cleanIPList(in.BlacklistIPs)
	if strings.EqualFold(strings.TrimSpace(os.Getenv("FNDECK_TRUST_CDN_HEADERS")), "true") {
		in.TrustCDNHeaders = true
	}
	return in
}

func appendExtraEnvTrustedProxies(base []string) []string {
	raw := strings.TrimSpace(os.Getenv("FNDECK_TRUSTED_PROXIES"))
	if raw == "" {
		return base
	}
	out := make([]string, 0, len(base)+4)
	out = append(out, base...)
	for _, item := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\r' || r == ' '
	}) {
		if s := strings.TrimSpace(item); s != "" {
			out = append(out, s)
		}
	}
	return out
}

type runtimeState struct {
	cfg       SecurityConfig
	trusted   *ipMatcher
	whitelist *ipMatcher
	blacklist *ipMatcher
}

var (
	cfgMu sync.RWMutex
	state = buildRuntimeState(DefaultConfig())
)

func buildRuntimeState(cfg SecurityConfig) runtimeState {
	norm := NormalizeConfig(cfg)
	return runtimeState{
		cfg:       norm,
		trusted:   compileIPMatcher(norm.TrustedProxies),
		whitelist: compileIPMatcher(norm.WhitelistIPs),
		blacklist: compileIPMatcher(norm.BlacklistIPs),
	}
}

// CurrentConfig 返回当前热生效的安全防护配置深拷贝。
func CurrentConfig() SecurityConfig {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	cp := state.cfg
	cp.TrustedProxies = append([]string(nil), state.cfg.TrustedProxies...)
	cp.WhitelistIPs = append([]string(nil), state.cfg.WhitelistIPs...)
	cp.BlacklistIPs = append([]string(nil), state.cfg.BlacklistIPs...)
	return cp
}

// ApplyConfig 热应用新的安全防护配置（供启动加载、保存回调与集群广播热重载调用）。
func ApplyConfig(cfg SecurityConfig) {
	next := buildRuntimeState(cfg)
	cfgMu.Lock()
	state = next
	cfgMu.Unlock()
}

// IsWhitelisted 判断 IP 是否命中永久放行白名单。
func IsWhitelisted(ip string) bool {
	cfgMu.RLock()
	m := state.whitelist
	cfgMu.RUnlock()
	return m.Match(ip)
}

// IsBlacklisted 判断 IP 是否命中永久拒绝黑名单。
func IsBlacklisted(ip string) bool {
	cfgMu.RLock()
	m := state.blacklist
	cfgMu.RUnlock()
	return m.Match(ip)
}

// ExtractRealClientIP 根据 TrustedProxies 严格提取真实客户端 IP，防止直连客户端伪造转发头绕过封禁与限流。
// 算法：
//  1. 先解析 TCP RemoteAddr；
//  2. 若 RemoteAddr 不属于可信代理网段，直接返回 RemoteAddr（完全忽略外部伪造的所有转发头与 CDN 头）；
//  3. 若 RemoteAddr 属于可信代理且开启了 TrustCDNHeaders，优先解析 CF-Connecting-IP / True-Client-IP（要求合法 IP 且不在可信代理内）；
//  4. 否则从右向左扫描 X-Forwarded-For，取第一个非可信代理的合法 IP；若无有效 XFF，再尝试 X-Real-IP，最后回落 RemoteAddr。
func ExtractRealClientIP(req *http.Request) string {
	if req == nil {
		return ""
	}
	remoteIP := stripPort(req.RemoteAddr)

	cfgMu.RLock()
	trusted := state.trusted
	trustCDN := state.cfg.TrustCDNHeaders
	cfgMu.RUnlock()

	if remoteIP != "" && !trusted.Match(remoteIP) {
		return remoteIP
	}

	if trustCDN {
		for _, hdr := range []string{"CF-Connecting-IP", "True-Client-IP"} {
			if raw := stripPort(req.Header.Get(hdr)); raw != "" {
				if parsed := net.ParseIP(raw); parsed != nil {
					norm := parsed.String()
					if !trusted.Match(norm) {
						return norm
					}
				}
			}
		}
	}

	if xff := strings.TrimSpace(req.Header.Get("X-Forwarded-For")); xff != "" {
		parts := strings.Split(xff, ",")
		var leftmostValid string
		for i := len(parts) - 1; i >= 0; i-- {
			cand := stripPort(parts[i])
			parsed := net.ParseIP(cand)
			if parsed == nil {
				continue
			}
			norm := parsed.String()
			leftmostValid = norm
			if !trusted.Match(norm) {
				return norm
			}
		}
		if leftmostValid != "" {
			return leftmostValid
		}
	}

	if xri := stripPort(req.Header.Get("X-Real-IP")); xri != "" {
		if parsed := net.ParseIP(xri); parsed != nil {
			return parsed.String()
		}
	}

	return remoteIP
}

// ExtractRealClientIPFromContext 从 GoFrame 请求上下文提取真实客户端 IP。
func ExtractRealClientIPFromContext(ctx context.Context) string {
	if r := ghttp.RequestFromCtx(ctx); r != nil && r.Request != nil {
		return ExtractRealClientIP(r.Request)
	}
	return ""
}

func stripPort(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	s = strings.TrimPrefix(strings.TrimSuffix(s, "]"), "[")
	if parsed := net.ParseIP(s); parsed != nil {
		return parsed.String()
	}
	return s
}
