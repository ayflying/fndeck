package tunnel

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPeerRequestHMACSignAndVerify(t *testing.T) {
	t.Setenv("FNDECK_MASTER_KEY", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")

	ts, sig := SignPeerRequest(http.MethodPost, "/internal/peer/control", "node-abc")
	req := httptest.NewRequest(http.MethodPost, "/internal/peer/control", nil)
	req.Header.Set(HeaderPeerTs, ts)
	req.Header.Set(HeaderPeerSig, sig)

	if !VerifyPeerRequest(req, "node-abc") {
		t.Fatalf("合法跨副本 HMAC 签名未通过校验")
	}
	if VerifyPeerRequest(req, "node-other") {
		t.Fatalf("篡改 scope(nodeUID) 后不应通过校验")
	}
	req.Header.Set(HeaderPeerSig, "deadbeef")
	if VerifyPeerRequest(req, "node-abc") {
		t.Fatalf("错误签名不应通过校验")
	}
}
