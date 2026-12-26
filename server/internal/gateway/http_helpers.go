package gateway

import (
	"bufio"
	"net"
	"net/http"
	"strings"
)

// ExtractAppAccessToken 统一从请求头提取应用级访问令牌（优先 X-Fndeck-Token，其次 Authorization: Bearer）。
// 供中心网关与纯边缘网关共用，确保 auth_mode=token 鉴权口径完全一致。
func ExtractAppAccessToken(req *http.Request) string {
	if req == nil {
		return ""
	}
	if token := strings.TrimSpace(req.Header.Get("X-Fndeck-Token")); token != "" {
		return token
	}
	authHdr := strings.TrimSpace(req.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(authHdr), "bearer ") {
		return strings.TrimSpace(authHdr[len("Bearer "):])
	}
	return ""
}

// IsWebSocketUpgradeRequest 识别 RFC 6455 WebSocket 升级握手请求，
// 确保前后端混合托管开启 SPA 回退时，GET /ws 等实时长连接升级请求绝不被静态 index.html 拦截。
func IsWebSocketUpgradeRequest(req *http.Request) bool {
	if req == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(req.Header.Get("Upgrade")), "websocket")
}

// CountingResponseWriter 统计网关实际写回客户端的响应体字节数，
// 同时完整透传 http.Flusher（SSE 流式刷新）与 http.Hijacker（WebSocket 升级）接口。
type CountingResponseWriter struct {
	http.ResponseWriter
	BytesWritten int64
}

func (c *CountingResponseWriter) Write(p []byte) (int, error) {
	n, err := c.ResponseWriter.Write(p)
	c.BytesWritten += int64(n)
	return n, err
}

func (c *CountingResponseWriter) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (c *CountingResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := c.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, http.ErrNotSupported
}
