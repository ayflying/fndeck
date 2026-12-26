package gateway

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/ayflying/fndeck/server/internal/tunnel"
)

var (
	validNodeUIDRe    = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`)
	validInstanceIDRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)
)

// ExtractTargetInstance 从请求头 X-Fndeck-Instance 或查询参数 instance_id 提取显式实例定向路由目标。
// 支持两种合法格式：
//  1. "r0"：定向到所选算力节点上的指定副本 r0；
//  2. "<node_uid>/r0"：定向到指定算力节点的指定副本（调用方必须校核 node_uid 属于当前应用合法后端，防止跨应用越权）。
// 非法字符直接丢弃，避免注入攻击。
func ExtractTargetInstance(r *http.Request) (nodeUID, instanceID string) {
	if r == nil {
		return "", ""
	}
	raw := strings.TrimSpace(r.Header.Get("X-Fndeck-Instance"))
	if raw == "" && r.URL != nil {
		raw = strings.TrimSpace(r.URL.Query().Get("instance_id"))
	}
	if raw == "" {
		return "", ""
	}
	if left, right, hasSlash := strings.Cut(raw, "/"); hasSlash {
		left = strings.TrimSpace(left)
		right = strings.TrimSpace(right)
		if !validNodeUIDRe.MatchString(left) || !validInstanceIDRe.MatchString(right) {
			return "", ""
		}
		return left, right
	}
	if !validInstanceIDRe.MatchString(raw) {
		return "", ""
	}
	return "", raw
}

// ExtractStickyKey 根据应用配置的粘性键规则提取一致性哈希键（中心网关与纯边缘网关共用）：
// 支持 query:<参数名>、header:<请求头名>、cookie:<Cookie名>、client_ip（兜底）。
func ExtractStickyKey(rule string, r *http.Request, clientIP string) string {
	trimmed := strings.TrimSpace(rule)
	if r != nil && trimmed != "" {
		lower := strings.ToLower(trimmed)
		switch {
		case strings.HasPrefix(lower, "query:"):
			if r.URL != nil {
				if v := strings.TrimSpace(r.URL.Query().Get(strings.TrimSpace(trimmed[6:]))); v != "" {
					return v
				}
			}
		case strings.HasPrefix(lower, "header:"):
			if v := strings.TrimSpace(r.Header.Get(strings.TrimSpace(trimmed[7:]))); v != "" {
				return v
			}
		case strings.HasPrefix(lower, "cookie:"):
			if c, err := r.Cookie(strings.TrimSpace(trimmed[7:])); err == nil && strings.TrimSpace(c.Value) != "" {
				return strings.TrimSpace(c.Value)
			}
		}
	}
	if ip := strings.TrimSpace(clientIP); ip != "" {
		return ip
	}
	if r != nil {
		return r.RemoteAddr
	}
	return "default"
}

// HashString64 复用 tunnel 包统一 FNV-1a 哈希实现，保持中心/边缘网关与 Agent 口径一致。
func HashString64(s string) uint64 {
	return tunnel.HashString64(s)
}

// JumpConsistentHash 复用 tunnel 包统一 Jump Consistent Hash 实现。
func JumpConsistentHash(key uint64, numBuckets int) int {
	return tunnel.JumpConsistentHash(key, numBuckets)
}
