package casdoor

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestEffectiveDisableLocalUserLoginGuard(t *testing.T) {
	t.Cleanup(func() {
		ApplyConfig(Config{})
	})

	// 关闭 Casdoor 时，即便勾选了关闭普通用户登录也必须自动重置为 false，防止锁死系统
	ApplyConfig(Config{
		Enabled:               false,
		DisableLocalUserLogin: true,
	})
	if EffectiveDisableLocalUserLogin() {
		t.Fatalf("关闭 Casdoor 时不应禁止普通用户本地登录")
	}

	// 开启 Casdoor 且勾选关闭普通用户登录时才生效
	ApplyConfig(Config{
		Enabled:               true,
		DisableLocalUserLogin: true,
	})
	if !EffectiveDisableLocalUserLogin() {
		t.Fatalf("开启 Casdoor 且启用限制时应返回 true")
	}
}

func TestStateSignVerifyAndReplayProtection(t *testing.T) {
	t.Setenv("FNDECK_JWT_SECRET", "unit-test-secret-for-casdoor-state")
	ctx := context.Background()

	state, err := GenerateState()
	if err != nil {
		t.Fatalf("GenerateState 失败: %v", err)
	}
	if err := VerifyAndConsumeState(ctx, state); err != nil {
		t.Fatalf("首次校验 state 失败: %v", err)
	}
	// 重放应被拒绝
	if err := VerifyAndConsumeState(ctx, state); err == nil {
		t.Fatalf("重复消费同一 state 应当失败")
	}
	// 篡改应被拒绝
	if err := VerifyAndConsumeState(ctx, state+"tampered"); err == nil {
		t.Fatalf("篡改后的 state 应当校验失败")
	}
}

func TestBuildAuthorizeURLAndValidateConfig(t *testing.T) {
	cfg := Config{
		Enabled:      true,
		Endpoint:     "https://auth.example.com/",
		ClientId:     "cid-123",
		ClientSecret: "csec-456",
	}
	authURL, err := BuildAuthorizeURL(cfg, "https://deck.example.com/", "st-1")
	if err != nil {
		t.Fatalf("BuildAuthorizeURL 失败: %v", err)
	}
	parsed, err := url.Parse(authURL)
	if err != nil {
		t.Fatalf("解析授权地址失败: %v", err)
	}
	if parsed.Path != "/login/oauth/authorize" {
		t.Fatalf("授权路径不符合预期: %s", parsed.Path)
	}
	if parsed.Query().Get("client_id") != "cid-123" || parsed.Query().Get("state") != "st-1" {
		t.Fatalf("授权查询参数不符合预期: %s", parsed.RawQuery)
	}

	invalidCertCfg := cfg
	invalidCertCfg.Certificate = "not-a-pem"
	if err := ValidateConfig(invalidCertCfg, true); err == nil {
		t.Fatalf("非法 PEM 证书应当校验失败")
	}
}

func TestCasdoorOAuthWithCertificateAndUserInfo(t *testing.T) {
	privKey, certPEM := generateSelfSignedRSACert(t)

	// 签发 RS256 Casdoor JWT
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, casdoorJWTClaims{
		Owner:       "built-in",
		Name:        "alice",
		Id:          "casdoor-uid-1",
		DisplayName: "爱丽丝",
		Email:       "Alice@Example.com",
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   "casdoor-uid-1",
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	})
	signedJWT, err := token.SignedString(privKey)
	if err != nil {
		t.Fatalf("签发测试 JWT 失败: %v", err)
	}

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 srvURL,
				"authorization_endpoint": srvURL + "/login/oauth/authorize",
				"token_endpoint":         srvURL + "/api/login/oauth/access_token",
			})
		case "/api/login/oauth/access_token":
			_ = r.ParseForm()
			if r.FormValue("code") != "good-code" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error":             "invalid_grant",
					"error_description": "code invalid",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": signedJWT,
				"token_type":   "Bearer",
			})
		case "/api/userinfo":
			if r.Header.Get("Authorization") != "Bearer "+signedJWT {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sub":                "casdoor-uid-1",
				"preferred_username": "alice",
				"displayName":        "爱丽丝",
				"email":              "alice@example.com",
				"picture":            "https://cdn.example.com/avatars/alice.png",
				"owner":              "built-in",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	ctx := context.Background()

	// 1. 连通性探测 + 证书验证路径
	cfgWithCert := Config{
		Enabled:          true,
		Endpoint:         srv.URL,
		ClientId:         "cid",
		ClientSecret:     "csec",
		OrganizationName: "built-in",
		Certificate:      certPEM,
	}
	msg, err := TestConnection(ctx, cfgWithCert)
	if err != nil {
		t.Fatalf("TestConnection 失败: %v", err)
	}
	if !strings.Contains(msg, "JWT 公钥证书校验通过") {
		t.Fatalf("连通性提示不符合预期: %s", msg)
	}

	user, err := ExchangeCodeAndGetUser(ctx, cfgWithCert, "good-code", "https://deck.example.com/")
	if err != nil {
		t.Fatalf("证书验签路径获取用户失败: %v", err)
	}
	if user.Name != "alice" || user.Email != "alice@example.com" || user.DisplayName != "爱丽丝" || user.Avatar != "https://cdn.example.com/avatars/alice.png" {
		t.Fatalf("证书验签解析用户不符（应自动补全头像）: %+v", user)
	}

	// 2. 组织不匹配时应拒绝登录
	wrongOrgCfg := cfgWithCert
	wrongOrgCfg.OrganizationName = "other-org"
	if _, err := ExchangeCodeAndGetUser(ctx, wrongOrgCfg, "good-code", "https://deck.example.com/"); err == nil {
		t.Fatalf("组织不匹配时应当拒绝登录")
	}

	// 3. 无证书时降级走 /api/userinfo 路径
	cfgNoCert := Config{
		Enabled:          true,
		Endpoint:         srv.URL,
		ClientId:         "cid",
		ClientSecret:     "csec",
		OrganizationName: "built-in",
	}
	user2, err := ExchangeCodeAndGetUser(ctx, cfgNoCert, "good-code", "https://deck.example.com/")
	if err != nil {
		t.Fatalf("userinfo 路径获取用户失败: %v", err)
	}
	if user2.Name != "alice" || user2.Email != "alice@example.com" || user2.Avatar != "https://cdn.example.com/avatars/alice.png" {
		t.Fatalf("userinfo 解析用户不符: %+v", user2)
	}
}

func TestFetchUserInfoBackfillsEmailFromGetAccount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login/oauth/access_token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "tok-123",
				"token_type":   "Bearer",
			})
		case "/api/userinfo":
			// 模拟部分 Casdoor 配置下 userinfo 仅返回 sub/name 而不返回 email
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sub":                "cd-u-2",
				"preferred_username": "casdoor_user",
			})
		case "/api/get-account":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"data": map[string]any{
					"owner":       "built-in",
					"name":        "casdoor_user",
					"id":          "cd-u-2",
					"displayName": "安酱",
					"email":       "AnJiang@Example.com",
					"avatar":      "/files/avatars/anjiang.jpg",
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := Config{
		Enabled:          true,
		Endpoint:         srv.URL,
		ClientId:         "cid",
		ClientSecret:     "csec",
		OrganizationName: "built-in",
	}
	user, err := ExchangeCodeAndGetUser(context.Background(), cfg, "ok-code", "https://deck.example.com/")
	if err != nil {
		t.Fatalf("补全邮箱路径失败: %v", err)
	}
	wantAvatar := srv.URL + "/files/avatars/anjiang.jpg"
	if user.Email != "anjiang@example.com" || user.Owner != "built-in" || user.Avatar != wantAvatar {
		t.Fatalf("期望从 /api/get-account 补全小写邮箱、组织和相对头像地址，实际: %+v", user)
	}
}

func TestSanitizeAvatarURL(t *testing.T) {
	if got := SanitizeAvatarURL("https://auth.example.com/", "/img/a.png"); got != "https://auth.example.com/img/a.png" {
		t.Fatalf("相对路径拼接错误: %q", got)
	}
	if got := SanitizeAvatarURL("https://auth.example.com", "https://cdn.example.com/u.webp"); got != "https://cdn.example.com/u.webp" {
		t.Fatalf("绝对 HTTPS 地址不应被改动: %q", got)
	}
	for _, bad := range []string{"javascript:alert(1)", "data:image/png;base64,xxx", "//evil.com/a.png", "ftp://a.com/x.png"} {
		if got := SanitizeAvatarURL("https://auth.example.com", bad); got != "" {
			t.Fatalf("非法头像地址 %q 应被过滤，实际返回 %q", bad, got)
		}
	}
}

func generateSelfSignedRSACert(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("生成测试 RSA 密钥失败: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "casdoor-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("生成测试证书失败: %v", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return priv, string(pemBytes)
}
