package casdoor

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

const (
	oauthStateTTL        = 10 * time.Minute
	oauthHTTPTimeout     = 10 * time.Second
	maxOAuthResponseSize = 1 << 20 // 1MB
)

// UserInfo 表示从 Casdoor OAuth2 令牌或 UserInfo 端点解析出的标准用户身份。
type UserInfo struct {
	Sub         string `json:"sub"`
	Id          string `json:"id"`
	Owner       string `json:"owner"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
	Avatar      string `json:"avatar"`
}

// localUsedStates 在未配置 Redis 时用于单实例防 OAuth State 重放消费。
var (
	usedStateMu    sync.Mutex
	localUsedState = map[string]time.Time{}
)

// ResolveRedirectURI 按优先级解析最终使用的回调地址：优先配置值，其次调用方传入值。
func ResolveRedirectURI(cfg Config, fallback string) (string, error) {
	uri := strings.TrimSpace(cfg.RedirectURI)
	if uri == "" {
		uri = strings.TrimSpace(fallback)
	}
	if uri == "" {
		return "", gerror.NewCode(gcode.CodeValidationFailed, "缺少 Casdoor 回调地址（redirect_uri）")
	}
	u, err := url.Parse(uri)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", gerror.NewCode(gcode.CodeValidationFailed, "Casdoor 回调地址格式不合法")
	}
	return uri, nil
}

// GenerateState 生成带过期时间戳与 HMAC-SHA256 签名的防 CSRF state（天然支持多副本无状态校验）。
func GenerateState() (string, error) {
	nonce, err := crypto.GenerateRandomToken("", 12)
	if err != nil {
		return "", err
	}
	exp := time.Now().Add(oauthStateTTL).Unix()
	payload := fmt.Sprintf("%s.%d", nonce, exp)
	sig, err := signStatePayload(payload)
	if err != nil {
		return "", err
	}
	return payload + "." + sig, nil
}

// VerifyAndConsumeState 校验 OAuth state 签名与有效期，并执行一次性消费防止重放。
func VerifyAndConsumeState(ctx context.Context, state string) error {
	parts := strings.Split(strings.TrimSpace(state), ".")
	if len(parts) != 3 {
		return gerror.NewCode(gcode.CodeNotAuthorized, "无效的 Casdoor 登录状态参数（state），请重新发起登录")
	}
	nonce, expStr, gotSig := parts[0], parts[1], parts[2]
	if nonce == "" || expStr == "" || gotSig == "" {
		return gerror.NewCode(gcode.CodeNotAuthorized, "无效的 Casdoor 登录状态参数（state），请重新发起登录")
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return gerror.NewCode(gcode.CodeNotAuthorized, "Casdoor 登录状态已过期，请重新发起登录")
	}
	payload := nonce + "." + expStr
	wantSig, err := signStatePayload(payload)
	if err != nil {
		return err
	}
	if !hmac.Equal([]byte(gotSig), []byte(wantSig)) {
		return gerror.NewCode(gcode.CodeNotAuthorized, "Casdoor 登录状态签名校验失败，请重新发起登录")
	}

	// 一次性防重放：优先写入共享 Redis（多副本一致），无 Redis 时退回进程内缓存。
	ttl := time.Until(time.Unix(exp, 0))
	if ttl < time.Second {
		ttl = time.Second
	}
	if rdb := redisclient.Default(); rdb != nil {
		ok, redisErr := rdb.SetNX(ctx, "fnd:casdoor:state:"+nonce, "1", ttl).Result()
		if redisErr == nil && !ok {
			return gerror.NewCode(gcode.CodeNotAuthorized, "Casdoor 登录回调已失效或被重复使用，请重新发起登录")
		}
		return nil
	}

	now := time.Now()
	usedStateMu.Lock()
	defer usedStateMu.Unlock()
	for k, until := range localUsedState {
		if now.After(until) {
			delete(localUsedState, k)
		}
	}
	if _, exists := localUsedState[nonce]; exists {
		return gerror.NewCode(gcode.CodeNotAuthorized, "Casdoor 登录回调已失效或被重复使用，请重新发起登录")
	}
	localUsedState[nonce] = now.Add(ttl)
	return nil
}

// BuildAuthorizeURL 拼接 Casdoor 标准 OAuth2 授权跳转地址。
func BuildAuthorizeURL(cfg Config, redirectURI, state string) (string, error) {
	cfg = NormalizeConfig(cfg)
	if err := ValidateConfig(cfg, true); err != nil {
		return "", err
	}
	finalRedirect, err := ResolveRedirectURI(cfg, redirectURI)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	q.Set("client_id", cfg.ClientId)
	q.Set("response_type", "code")
	q.Set("redirect_uri", finalRedirect)
	q.Set("scope", "openid profile email")
	q.Set("state", state)
	return cfg.Endpoint + "/login/oauth/authorize?" + q.Encode(), nil
}

// ExchangeCodeAndGetUser 使用授权码向 Casdoor 换取令牌并解析标准用户信息。
// 若配置了 JWT 公钥证书则优先本地验签解析，否则调用 OIDC /api/userinfo（并兼容 /api/get-account）。
func ExchangeCodeAndGetUser(ctx context.Context, cfg Config, code, redirectURI string) (*UserInfo, error) {
	cfg = NormalizeConfig(cfg)
	if err := ValidateConfig(cfg, true); err != nil {
		return nil, err
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "缺少 Casdoor 授权码（code）")
	}
	finalRedirect, err := ResolveRedirectURI(cfg, redirectURI)
	if err != nil {
		return nil, err
	}

	accessToken, err := exchangeAccessToken(ctx, cfg, code, finalRedirect)
	if err != nil {
		return nil, err
	}

	if cfg.Certificate != "" {
		user, parseErr := parseUserFromJWT(cfg, accessToken)
		if parseErr != nil {
			return nil, parseErr
		}
		// 若 JWT 中未携带邮箱、用户名或头像，尝试通过 userinfo 补充
		if user.Email == "" || user.Name == "" || user.Avatar == "" {
			if fetched, fetchErr := fetchUserInfo(ctx, cfg, accessToken); fetchErr == nil {
				mergeMissingUserFields(user, fetched)
			}
		}
		return finalizeUserInfo(cfg, user)
	}

	user, err := fetchUserInfo(ctx, cfg, accessToken)
	if err != nil {
		return nil, err
	}
	return finalizeUserInfo(cfg, user)
}

// TestConnection 真实探测 Casdoor OIDC 发现端点并校验必填配置与可选证书格式。
func TestConnection(ctx context.Context, cfg Config) (string, error) {
	cfg = NormalizeConfig(cfg)
	if err := ValidateConfig(cfg, true); err != nil {
		return "", err
	}

	discoveryURL := cfg.Endpoint + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, discoveryURL, nil)
	if err != nil {
		return "", gerror.Wrap(err, "构造 Casdoor 探针请求失败")
	}
	req.Header.Set("Accept", "application/json")

	client := &http.Client{Timeout: oauthHTTPTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return "", gerror.Wrapf(err, "无法连接 Casdoor 服务（%s）", discoveryURL)
	}
	defer resp.Body.Close()

	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, maxOAuthResponseSize))
	if err != nil {
		return "", gerror.Wrap(err, "读取 Casdoor OIDC 发现响应失败")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", gerror.NewCodef(gcode.CodeOperationFailed, "Casdoor OIDC 发现接口返回 HTTP %d，请确认服务地址是否正确", resp.StatusCode)
	}

	var doc struct {
		Issuer                string `json:"issuer"`
		AuthorizationEndpoint string `json:"authorization_endpoint"`
		TokenEndpoint         string `json:"token_endpoint"`
	}
	if err := json.Unmarshal(rawBody, &doc); err != nil || doc.TokenEndpoint == "" {
		return "", gerror.NewCode(gcode.CodeOperationFailed, "Casdoor OIDC 发现响应格式异常，未找到 token_endpoint")
	}

	certNote := "未填写证书（将通过 OIDC UserInfo 获取身份）"
	if cfg.Certificate != "" {
		certNote = "JWT 公钥证书校验通过"
	}
	issuer := strings.TrimSpace(doc.Issuer)
	if issuer == "" {
		issuer = cfg.Endpoint
	}
	return fmt.Sprintf("Casdoor 服务连通正常（issuer: %s，%s）", issuer, certNote), nil
}

func exchangeAccessToken(ctx context.Context, cfg Config, code, redirectURI string) (string, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", cfg.ClientId)
	form.Set("client_secret", cfg.ClientSecret)
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)

	tokenURL := cfg.Endpoint + "/api/login/oauth/access_token"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", gerror.Wrap(err, "构造 Casdoor 令牌请求失败")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	client := &http.Client{Timeout: oauthHTTPTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return "", gerror.Wrap(err, "请求 Casdoor 令牌接口失败")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxOAuthResponseSize))
	if err != nil {
		return "", gerror.Wrap(err, "读取 Casdoor 令牌响应失败")
	}

	var tokenResp struct {
		AccessToken      string `json:"access_token"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
		Status           string `json:"status"`
		Msg              string `json:"msg"`
	}
	if err := json.Unmarshal(body, &tokenResp); err != nil {
		return "", gerror.NewCodef(gcode.CodeNotAuthorized, "解析 Casdoor 令牌响应失败（HTTP %d）", resp.StatusCode)
	}
	if tokenResp.Error != "" {
		detail := strings.TrimSpace(tokenResp.ErrorDescription)
		if detail == "" {
			detail = tokenResp.Error
		}
		return "", gerror.NewCodef(gcode.CodeNotAuthorized, "Casdoor 授权换取令牌失败：%s", detail)
	}
	if strings.EqualFold(tokenResp.Status, "error") {
		return "", gerror.NewCodef(gcode.CodeNotAuthorized, "Casdoor 授权换取令牌失败：%s", strings.TrimSpace(tokenResp.Msg))
	}
	if strings.TrimSpace(tokenResp.AccessToken) == "" {
		return "", gerror.NewCodef(gcode.CodeNotAuthorized, "Casdoor 未返回有效 access_token（HTTP %d）", resp.StatusCode)
	}
	return strings.TrimSpace(tokenResp.AccessToken), nil
}

type casdoorJWTClaims struct {
	Owner       string `json:"owner"`
	Name        string `json:"name"`
	Id          string `json:"id"`
	DisplayName string `json:"displayName"`
	Email       string `json:"email"`
	Avatar      string `json:"avatar"`
	Preferred   string `json:"preferred_username"`
	jwt.RegisteredClaims
}

func parseUserFromJWT(cfg Config, accessToken string) (*UserInfo, error) {
	pubKey, err := parsePublicKeyFromPEM(cfg.Certificate)
	if err != nil {
		return nil, err
	}
	claims := &casdoorJWTClaims{}
	parsed, err := jwt.ParseWithClaims(accessToken, claims, func(t *jwt.Token) (any, error) {
		switch t.Method.(type) {
		case *jwt.SigningMethodRSA, *jwt.SigningMethodECDSA, *jwt.SigningMethodRSAPSS:
			return pubKey, nil
		default:
			return nil, gerror.NewCodef(gcode.CodeNotAuthorized, "不支持的 Casdoor JWT 签名算法: %v", t.Header["alg"])
		}
	})
	if err != nil || !parsed.Valid {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "Casdoor 访问令牌验签失败，请检查系统管理中的 JWT 公钥证书配置")
	}

	name := firstNonEmpty(claims.Name, claims.Preferred)
	return &UserInfo{
		Sub:         firstNonEmpty(claims.Subject, claims.Id),
		Id:          firstNonEmpty(claims.Id, claims.Subject),
		Owner:       strings.TrimSpace(claims.Owner),
		Name:        name,
		DisplayName: firstNonEmpty(claims.DisplayName, name),
		Email:       strings.ToLower(strings.TrimSpace(claims.Email)),
		Avatar:      strings.TrimSpace(claims.Avatar),
	}, nil
}

func fetchUserInfo(ctx context.Context, cfg Config, accessToken string) (*UserInfo, error) {
	client := &http.Client{Timeout: oauthHTTPTimeout}
	// 优先调用标准 OIDC /api/userinfo
	if u, err := requestUserInfoEndpoint(ctx, client, cfg.Endpoint+"/api/userinfo", accessToken); err == nil {
		// 部分 Casdoor 实例的 /api/userinfo 不返回邮箱、组织或头像字段，补充请求 /api/get-account 确保完整同步
		if u.Email == "" || u.Owner == "" || u.Avatar == "" {
			if acc, accErr := requestAccountEndpoint(ctx, client, cfg.Endpoint+"/api/get-account", accessToken); accErr == nil {
				mergeMissingUserFields(u, acc)
			}
		}
		return u, nil
	}
	// 兼容部分 Casdoor 旧版或定制部署，降级尝试 /api/get-account
	return requestAccountEndpoint(ctx, client, cfg.Endpoint+"/api/get-account", accessToken)
}

func requestUserInfoEndpoint(ctx context.Context, client *http.Client, endpoint, accessToken string) (*UserInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, gerror.NewCodef(gcode.CodeNotAuthorized, "Casdoor userinfo 返回 HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxOAuthResponseSize))
	if err != nil {
		return nil, err
	}

	var payload struct {
		Sub               string `json:"sub"`
		Name              string `json:"name"`
		PreferredUsername string `json:"preferred_username"`
		DisplayName       string `json:"displayName"`
		Email             string `json:"email"`
		Picture           string `json:"picture"`
		Avatar            string `json:"avatar"`
		Owner             string `json:"owner"`
		Error             string `json:"error"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil || payload.Error != "" {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "解析 Casdoor userinfo 响应失败")
	}
	username := firstNonEmpty(payload.PreferredUsername, payload.Name)
	if username == "" && payload.Email == "" && payload.Sub == "" {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "Casdoor userinfo 未返回有效用户标识")
	}
	return &UserInfo{
		Sub:         strings.TrimSpace(payload.Sub),
		Id:          strings.TrimSpace(payload.Sub),
		Owner:       strings.TrimSpace(payload.Owner),
		Name:        username,
		DisplayName: firstNonEmpty(payload.DisplayName, payload.Name, username),
		Email:       strings.ToLower(strings.TrimSpace(payload.Email)),
		Avatar:      firstNonEmpty(payload.Picture, payload.Avatar),
	}, nil
}

func requestAccountEndpoint(ctx context.Context, client *http.Client, endpoint, accessToken string) (*UserInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, gerror.Wrap(err, "获取 Casdoor 用户信息失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, gerror.NewCodef(gcode.CodeNotAuthorized, "获取 Casdoor 用户信息失败（HTTP %d）", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxOAuthResponseSize))
	if err != nil {
		return nil, gerror.Wrap(err, "读取 Casdoor 用户信息失败")
	}

	var wrap struct {
		Status string `json:"status"`
		Msg    string `json:"msg"`
		Data   struct {
			Owner       string `json:"owner"`
			Name        string `json:"name"`
			Id          string `json:"id"`
			DisplayName string `json:"displayName"`
			Email       string `json:"email"`
			Avatar      string `json:"avatar"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "解析 Casdoor 账户响应失败")
	}
	if strings.EqualFold(wrap.Status, "error") {
		return nil, gerror.NewCodef(gcode.CodeNotAuthorized, "获取 Casdoor 用户信息失败：%s", strings.TrimSpace(wrap.Msg))
	}
	return &UserInfo{
		Sub:         strings.TrimSpace(wrap.Data.Id),
		Id:          strings.TrimSpace(wrap.Data.Id),
		Owner:       strings.TrimSpace(wrap.Data.Owner),
		Name:        strings.TrimSpace(wrap.Data.Name),
		DisplayName: firstNonEmpty(wrap.Data.DisplayName, wrap.Data.Name),
		Email:       strings.ToLower(strings.TrimSpace(wrap.Data.Email)),
		Avatar:      strings.TrimSpace(wrap.Data.Avatar),
	}, nil
}

func finalizeUserInfo(cfg Config, u *UserInfo) (*UserInfo, error) {
	if u == nil {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "无法解析 Casdoor 用户信息")
	}
	if cfg.OrganizationName != "" && u.Owner != "" && !strings.EqualFold(cfg.OrganizationName, u.Owner) {
		return nil, gerror.NewCodef(gcode.CodeNotAuthorized, "当前 Casdoor 账号所属组织（%s）不在允许范围内", u.Owner)
	}
	if u.Name == "" && u.Email == "" {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "Casdoor 用户缺少用户名与邮箱，无法登录")
	}
	u.Avatar = SanitizeAvatarURL(cfg.Endpoint, u.Avatar)
	return u, nil
}

// SanitizeAvatarURL 校验并规整外部单点登录返回的头像地址：
// 1. 允许标准 http/https 绝对 URL；
// 2. 允许以单斜杠开头的相对路径（自动拼接 Casdoor Endpoint）；
// 3. 拒绝 javascript:/data: 等不安全协议，并限制长度不超过数据库列宽（512）。
func SanitizeAvatarURL(endpoint, raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "//") {
		base := strings.TrimRight(strings.TrimSpace(endpoint), "/")
		if base == "" {
			return ""
		}
		s = base + s
	}
	parsed, err := url.Parse(s)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return ""
	}
	if len(s) > 512 {
		return ""
	}
	return s
}

func mergeMissingUserFields(dst, src *UserInfo) {
	if dst == nil || src == nil {
		return
	}
	if dst.Sub == "" {
		dst.Sub = src.Sub
	}
	if dst.Id == "" {
		dst.Id = src.Id
	}
	if dst.Owner == "" {
		dst.Owner = src.Owner
	}
	if dst.Name == "" {
		dst.Name = src.Name
	}
	if dst.DisplayName == "" {
		dst.DisplayName = src.DisplayName
	}
	if dst.Email == "" {
		dst.Email = src.Email
	}
	if dst.Avatar == "" {
		dst.Avatar = src.Avatar
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func signStatePayload(payload string) (string, error) {
	secret := strings.TrimSpace(os.Getenv("FNDECK_JWT_SECRET"))
	if secret == "" {
		secret = strings.TrimSpace(os.Getenv("FNDECK_MASTER_KEY"))
	}
	if secret == "" {
		return "", gerror.New("未配置环境变量 FNDECK_JWT_SECRET 或 FNDECK_MASTER_KEY")
	}
	mac := hmac.New(sha256.New, []byte("casdoor_oauth_state:"+secret))
	_, _ = mac.Write([]byte(payload))
	sum := mac.Sum(nil)
	return base64.RawURLEncoding.EncodeToString(sum[:16]), nil
}

// SanitizeUsername 将外部 Casdoor 用户名/邮箱前缀规整为满足本地 3-32 位规则的用户名。
func SanitizeUsername(name, email, fallbackID string) string {
	raw := strings.TrimSpace(name)
	if raw == "" && strings.Contains(email, "@") {
		raw = strings.SplitN(email, "@", 2)[0]
	}
	if raw == "" {
		raw = fallbackID
	}
	var b strings.Builder
	for _, r := range raw {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-':
			b.WriteRune(r)
		case r == '.' || r == ' ':
			b.WriteRune('_')
		}
	}
	out := strings.Trim(b.String(), "_-")
	if len(out) > 28 {
		out = out[:28]
	}
	if len(out) < 3 {
		suffix := hex.EncodeToString(sha256.New().Sum([]byte(raw + email + fallbackID)))
		out = "u_" + out + suffix[:6]
		if len(out) > 28 {
			out = out[:28]
		}
	}
	return out
}
