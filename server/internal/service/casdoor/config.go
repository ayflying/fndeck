// Package casdoor 实现 Casdoor OAuth2/OIDC 单点登录动态配置、协议交互与连通性探针。
// 配置由 sysconfig 模块加密保存在 system_settings 表，并通过内存缓存与集群广播热生效。
package casdoor

import (
	"crypto/x509"
	"encoding/pem"
	"net/url"
	"os"
	"strings"
	"sync"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
)

// Config 定义 Casdoor 单点登录动态配置项。
type Config struct {
	Enabled               bool   `json:"enabled"`
	Endpoint              string `json:"endpoint"`
	ClientId              string `json:"client_id"`
	ClientSecret          string `json:"client_secret"`
	OrganizationName      string `json:"organization_name"`
	ApplicationName       string `json:"application_name"`
	Certificate           string `json:"certificate"`
	RedirectURI           string `json:"redirect_uri"`
	AutoCreateUser        bool   `json:"auto_create_user"`
	DisableLocalUserLogin bool   `json:"disable_local_user_login"`
}

var (
	cfgMu      sync.RWMutex
	currentCfg = DefaultFromEnv()
)

// DefaultFromEnv 从环境变量构建初始默认配置（数据库无持久化记录时回退使用）。
func DefaultFromEnv() Config {
	ep := strings.TrimRight(strings.TrimSpace(os.Getenv("FNDECK_CASDOOR_ENDPOINT")), "/")
	clientID := strings.TrimSpace(os.Getenv("FNDECK_CASDOOR_CLIENT_ID"))
	clientSecret := strings.TrimSpace(os.Getenv("FNDECK_CASDOOR_CLIENT_SECRET"))
	enabled := strings.EqualFold(strings.TrimSpace(os.Getenv("FNDECK_CASDOOR_ENABLED")), "true")
	if !enabled && ep != "" && clientID != "" && clientSecret != "" {
		enabled = true
	}
	disableLocal := strings.EqualFold(strings.TrimSpace(os.Getenv("FNDECK_CASDOOR_DISABLE_LOCAL_USER_LOGIN")), "true")
	autoCreate := !strings.EqualFold(strings.TrimSpace(os.Getenv("FNDECK_CASDOOR_AUTO_CREATE_USER")), "false")
	return NormalizeConfig(Config{
		Enabled:               enabled,
		Endpoint:              ep,
		ClientId:              clientID,
		ClientSecret:          clientSecret,
		OrganizationName:      strings.TrimSpace(os.Getenv("FNDECK_CASDOOR_ORGANIZATION")),
		ApplicationName:       strings.TrimSpace(os.Getenv("FNDECK_CASDOOR_APPLICATION")),
		Certificate:           normalizeCertificate(os.Getenv("FNDECK_CASDOOR_CERTIFICATE")),
		RedirectURI:           strings.TrimSpace(os.Getenv("FNDECK_CASDOOR_REDIRECT_URI")),
		AutoCreateUser:        autoCreate,
		DisableLocalUserLogin: disableLocal,
	})
}

// NormalizeConfig 清洗并规范化配置字段，确保未启用 Casdoor 时不会误触发关闭普通用户本地登录。
func NormalizeConfig(cfg Config) Config {
	cfg.Endpoint = strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	cfg.ClientId = strings.TrimSpace(cfg.ClientId)
	cfg.ClientSecret = strings.TrimSpace(cfg.ClientSecret)
	cfg.OrganizationName = strings.TrimSpace(cfg.OrganizationName)
	cfg.ApplicationName = strings.TrimSpace(cfg.ApplicationName)
	cfg.Certificate = normalizeCertificate(cfg.Certificate)
	cfg.RedirectURI = strings.TrimSpace(cfg.RedirectURI)
	if !cfg.Enabled {
		// 安全兜底：关闭 Casdoor 时强制恢复普通用户本地账密登录，防止平台被锁死。
		cfg.DisableLocalUserLogin = false
	}
	return cfg
}

// ValidateConfig 校验启用或测试时的必填字段、URL 合法性与可选 PEM 证书格式。
func ValidateConfig(cfg Config, requireFields bool) error {
	cfg = NormalizeConfig(cfg)
	if !requireFields && !cfg.Enabled {
		if cfg.Certificate != "" {
			if _, err := parsePublicKeyFromPEM(cfg.Certificate); err != nil {
				return err
			}
		}
		return nil
	}
	if cfg.Endpoint == "" {
		return gerror.NewCode(gcode.CodeValidationFailed, "请填写 Casdoor 服务地址（Endpoint）")
	}
	u, err := url.Parse(cfg.Endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return gerror.NewCode(gcode.CodeValidationFailed, "Casdoor 服务地址必须为合法的 http 或 https URL")
	}
	if cfg.ClientId == "" {
		return gerror.NewCode(gcode.CodeValidationFailed, "请填写 Casdoor Client ID")
	}
	if cfg.ClientSecret == "" {
		return gerror.NewCode(gcode.CodeValidationFailed, "请填写 Casdoor Client Secret")
	}
	if cfg.RedirectURI != "" {
		ru, rErr := url.Parse(cfg.RedirectURI)
		if rErr != nil || (ru.Scheme != "http" && ru.Scheme != "https") || ru.Host == "" {
			return gerror.NewCode(gcode.CodeValidationFailed, "自定义回调地址（Redirect URI）必须为合法的 http 或 https URL")
		}
	}
	if cfg.Certificate != "" {
		if _, err := parsePublicKeyFromPEM(cfg.Certificate); err != nil {
			return err
		}
	}
	return nil
}

// ApplyConfig 将最新配置写入内存缓存，供认证接口实时热生效。
func ApplyConfig(cfg Config) {
	norm := NormalizeConfig(cfg)
	cfgMu.Lock()
	currentCfg = norm
	cfgMu.Unlock()
}

// CurrentConfig 返回当前内存生效的 Casdoor 配置副本。
func CurrentConfig() Config {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	return currentCfg
}

// EffectiveDisableLocalUserLogin 返回当前是否应当禁止普通用户使用本地账号密码登录。
// 仅当 Casdoor 已开启且明确勾选关闭普通用户登录时返回 true；超级管理员始终保留应急登录通道。
func EffectiveDisableLocalUserLogin() bool {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	return currentCfg.Enabled && currentCfg.DisableLocalUserLogin
}

func normalizeCertificate(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	// 兼容通过环境变量或单行 JSON 粘贴的字面量 "\n"
	if !strings.Contains(s, "\n") && strings.Contains(s, `\n`) {
		s = strings.ReplaceAll(s, `\n`, "\n")
	}
	return strings.TrimSpace(s)
}

// parsePublicKeyFromPEM 解析 Casdoor 提供的 X.509 证书或标准 PEM 公钥。
func parsePublicKeyFromPEM(certPEM string) (any, error) {
	block, _ := pem.Decode([]byte(normalizeCertificate(certPEM)))
	if block == nil {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "JWT 公钥证书格式无效，请粘贴完整的 PEM 证书内容")
	}
	if cert, err := x509.ParseCertificate(block.Bytes); err == nil {
		return cert.PublicKey, nil
	}
	if pub, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
		return pub, nil
	}
	if rsaPub, err := x509.ParsePKCS1PublicKey(block.Bytes); err == nil {
		return rsaPub, nil
	}
	return nil, gerror.NewCode(gcode.CodeValidationFailed, "无法从 PEM 内容解析出有效的 X.509 证书或公钥")
}
