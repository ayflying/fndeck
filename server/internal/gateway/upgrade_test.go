package gateway

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestIsWebSocketUpgradeRequest(t *testing.T) {
	wsReq := httptest.NewRequest(http.MethodGet, "https://tanklet-ayflying.fn.yunloli.cn/ws", nil)
	wsReq.Header.Set("Connection", "Upgrade")
	wsReq.Header.Set("Upgrade", "websocket")
	if !IsWebSocketUpgradeRequest(wsReq) {
		t.Fatalf("标准 Upgrade: websocket 请求必须被识别为 WebSocket 升级请求")
	}

	wsUpper := httptest.NewRequest(http.MethodGet, "https://tanklet-ayflying.fn.yunloli.cn/ws", nil)
	wsUpper.Header.Set("Upgrade", "WebSocket")
	if !IsWebSocketUpgradeRequest(wsUpper) {
		t.Fatalf("大小写混合 Upgrade: WebSocket 也必须被识别")
	}

	normalReq := httptest.NewRequest(http.MethodGet, "https://tanklet-ayflying.fn.yunloli.cn/ws", nil)
	if IsWebSocketUpgradeRequest(normalReq) {
		t.Fatalf("普通 GET 请求不应误判为 WebSocket 升级请求")
	}
}
