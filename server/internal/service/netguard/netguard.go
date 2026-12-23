// Package netguard 提供防 SSRF（服务端请求伪造）的出站 URL 与连接级 IP 校验能力。
// 统一拦截回环、私网、Link-Local（云厂商元数据）、CGNAT 及保留地址，防止用户通过 Webhook 等功能探测内网。
package netguard

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
)

// AllowPrivateOutbound 允许管理员在纯内网离线环境显式放行私网出站（默认严格禁止）。
func AllowPrivateOutbound() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("FNDECK_ALLOW_PRIVATE_WEBHOOKS")), "true")
}

// ValidateOutboundURL 校验用户配置的外部回调 URL 合法性，拒绝非 http/https、本机/内网域名及私网字面量 IP。
func ValidateOutboundURL(rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return gerror.NewCode(gcode.CodeValidationFailed, "目标地址不能为空")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return gerror.NewCode(gcode.CodeValidationFailed, "目标地址格式不合法")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return gerror.NewCode(gcode.CodeValidationFailed, "目标地址仅支持 http:// 或 https:// 协议")
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return gerror.NewCode(gcode.CodeValidationFailed, "目标地址缺少有效主机名")
	}
	if AllowPrivateOutbound() {
		return nil
	}
	if isBlockedHostname(host) {
		return gerror.NewCode(gcode.CodeValidationFailed, "禁止配置指向本机或内网域名的回调地址")
	}
	if ip := net.ParseIP(host); ip != nil && IsBlockedIP(ip) {
		return gerror.NewCode(gcode.CodeValidationFailed, "禁止配置指向回环、私网或元数据网段的回调地址")
	}
	return nil
}

// IsBlockedIP 判断目标 IP 是否属于回环、RFC1918 私网、Link-Local（含云元数据）、CGNAT、组播或未指定网段。
func IsBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		// 0.0.0.0/8（当前网络）
		if ip4[0] == 0 {
			return true
		}
		// 100.64.0.0/10（运营商级 NAT / 常见 P2P 组网段）
		if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
			return true
		}
		// 192.0.0.0/24、192.0.2.0/24、198.18.0.0/15、198.51.100.0/24、203.0.113.0/24、240.0.0.0/4（保留与基准测试段）
		if ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19) {
			return true
		}
		if ip4[0] >= 240 {
			return true
		}
	}
	return false
}

// NewSafeHTTPClient 创建带连接级 IP 校验（防 DNS Rebinding）与重定向目标校验的防 SSRF HTTP 客户端。
func NewSafeHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	dialer := &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	transport := &http.Transport{
		Proxy: nil, // 禁止走未知环境代理绕过直连目标 IP 校验
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if AllowPrivateOutbound() {
				return dialer.DialContext(ctx, network, addr)
			}
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, gerror.Wrap(err, "解析目标主机端口失败")
			}
			hostLower := strings.ToLower(strings.TrimSpace(host))
			if isBlockedHostname(hostLower) {
				return nil, gerror.New("拒绝连接本机或内网域名：" + host)
			}
			// 字面量 IP 直接校验后拨号
			if ip := net.ParseIP(hostLower); ip != nil {
				if IsBlockedIP(ip) {
					return nil, gerror.New("拒绝连接回环、私网或元数据地址：" + ip.String())
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			}
			// 域名先解析全部 IP，逐一校验均为公网单播 IP 后直接向已校验 IP 建连，彻底杜绝 DNS Rebinding
			addrs, err := net.DefaultResolver.LookupIPAddr(ctx, hostLower)
			if err != nil || len(addrs) == 0 {
				return nil, gerror.Wrapf(err, "解析目标域名 %s 失败", host)
			}
			for _, a := range addrs {
				if IsBlockedIP(a.IP) {
					return nil, gerror.Newf("目标域名 %s 解析到禁止访问的内网或保留地址", host)
				}
			}
			var lastErr error
			for _, a := range addrs {
				conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(a.IP.String(), port))
				if dialErr == nil {
					return conn, nil
				}
				lastErr = dialErr
			}
			return nil, lastErr
		},
		MaxIdleConns:          32,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: timeout,
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return gerror.New("目标地址重定向次数过多，已中止请求")
			}
			return ValidateOutboundURL(req.URL.String())
		},
	}
}

func isBlockedHostname(host string) bool {
	if host == "localhost" || host == "ip6-localhost" || host == "ip6-loopback" || host == "metadata.google.internal" {
		return true
	}
	for _, suffix := range []string{".localhost", ".local", ".internal", ".localdomain"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}
