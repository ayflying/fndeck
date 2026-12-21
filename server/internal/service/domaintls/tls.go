// Package domaintls 提供自定义独立域名的 HTTPS 开关、TLS 证书校验、AES-256-GCM 加密存储
// 以及基于 SNI 的热加载证书回调（支持多副本集群广播失效）。
package domaintls

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
)

const settingKeyPrefix = "dom_tls:"

// Config 表示单个自定义域名的 HTTPS 与证书配置（整包 AES-256-GCM 加密持久化）。
type Config struct {
	EnableHTTPS bool     `json:"enable_https"`
	CertPEM     string   `json:"cert_pem,omitempty"`
	KeyPEM      string   `json:"key_pem,omitempty"`
	Subject     string   `json:"subject,omitempty"`
	NotAfter    string   `json:"not_after,omitempty"`
	DNSNames    []string `json:"dns_names,omitempty"`
}

type cachedCertEntry struct {
	cert      *tls.Certificate
	expiresAt time.Time
}

var (
	certCacheMu sync.RWMutex
	certCache   = make(map[string]cachedCertEntry)
)

func settingKey(domainID int64) string {
	return fmt.Sprintf("%s%d", settingKeyPrefix, domainID)
}

// BuildDomainURL 按域名 HTTPS 开关构造完整访问地址。
func BuildDomainURL(domain string, enableHTTPS bool) string {
	scheme := "http"
	if enableHTTPS {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s", scheme, strings.TrimSpace(domain))
}

// ValidateAndParseCert 校验证书与私钥 PEM 是否匹配、未过期且覆盖目标自定义域名，并返回证书摘要。
func ValidateAndParseCert(domain, certPEM, keyPEM string) (subject, notAfter string, dnsNames []string, err error) {
	cPEM := strings.TrimSpace(certPEM)
	kPEM := strings.TrimSpace(keyPEM)
	if cPEM == "" || kPEM == "" {
		return "", "", nil, gerror.NewCode(gcode.CodeValidationFailed, "证书公钥（Cert PEM）与私钥（Key PEM）必须同时填写")
	}
	pair, err := tls.X509KeyPair([]byte(cPEM), []byte(kPEM))
	if err != nil {
		return "", "", nil, gerror.NewCodef(gcode.CodeValidationFailed, "TLS 证书与私钥解析或匹配失败：%v", err)
	}
	if len(pair.Certificate) == 0 {
		return "", "", nil, gerror.NewCode(gcode.CodeValidationFailed, "证书内容中未包含有效的 X.509 证书链")
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return "", "", nil, gerror.NewCodef(gcode.CodeValidationFailed, "解析 X.509 证书失败：%v", err)
	}
	if time.Now().After(leaf.NotAfter) {
		return "", "", nil, gerror.NewCodef(gcode.CodeValidationFailed, "该证书已于 %s 过期，请上传有效证书", leaf.NotAfter.UTC().Format("2006-01-02"))
	}
	targetHost := strings.ToLower(strings.TrimSpace(domain))
	if targetHost != "" {
		if verifyErr := leaf.VerifyHostname(targetHost); verifyErr != nil {
			return "", "", nil, gerror.NewCodef(gcode.CodeValidationFailed, "证书覆盖的域名与 %s 不匹配（%v）", targetHost, verifyErr)
		}
	}
	names := make([]string, 0, len(leaf.DNSNames))
	for _, n := range leaf.DNSNames {
		if s := strings.TrimSpace(n); s != "" {
			names = append(names, s)
		}
	}
	sub := strings.TrimSpace(leaf.Subject.CommonName)
	if sub == "" && len(names) > 0 {
		sub = names[0]
	}
	return sub, leaf.NotAfter.UTC().Format(time.RFC3339), names, nil
}

// Save 加密保存自定义域名的 HTTPS 与证书配置，并失效本机 SNI 缓存。
func Save(ctx context.Context, domainID, userID int64, domain string, cfg Config) error {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return gerror.Wrap(err, "序列化域名证书配置失败")
	}
	cipher, err := crypto.EncryptSecret(string(raw))
	if err != nil {
		return gerror.Wrap(err, "加密域名证书配置失败")
	}
	key := settingKey(domainID)
	var existing *entity.SystemSettings
	if err = dao.SystemSettings.Ctx(ctx).Where(do.SystemSettings{SettingKey: key}).Scan(&existing); err != nil {
		return gerror.Wrap(err, "查询域名证书配置失败")
	}
	if existing == nil {
		_, err = dao.SystemSettings.Ctx(ctx).Data(do.SystemSettings{
			SettingKey:  key,
			ValueCipher: cipher,
			UpdatedBy:   userID,
		}).Insert()
	} else {
		_, err = dao.SystemSettings.Ctx(ctx).
			Where(do.SystemSettings{Id: existing.Id}).
			Data(do.SystemSettings{
				ValueCipher: cipher,
				UpdatedBy:   userID,
			}).Update()
	}
	if err != nil {
		return gerror.Wrap(err, "保存域名证书配置失败")
	}
	InvalidateHost(domain)
	return nil
}

// Load 读取并解密单个自定义域名的 HTTPS 与证书配置。
func Load(ctx context.Context, domainID int64) (Config, bool) {
	var rec *entity.SystemSettings
	if err := dao.SystemSettings.Ctx(ctx).Where(do.SystemSettings{SettingKey: settingKey(domainID)}).Scan(&rec); err != nil || rec == nil || rec.ValueCipher == "" {
		return Config{}, false
	}
	plain, err := crypto.DecryptSecret(rec.ValueCipher)
	if err != nil {
		return Config{}, false
	}
	var cfg Config
	if err := json.Unmarshal([]byte(plain), &cfg); err != nil {
		return Config{}, false
	}
	return cfg, true
}

// LoadMap 批量加载一组自定义域名的 HTTPS 与证书配置，避免列表接口产生 N+1 查询。
func LoadMap(ctx context.Context, domainIDs []int64) map[int64]Config {
	out := make(map[int64]Config, len(domainIDs))
	if len(domainIDs) == 0 {
		return out
	}
	keys := make([]string, 0, len(domainIDs))
	keyToID := make(map[string]int64, len(domainIDs))
	for _, id := range domainIDs {
		k := settingKey(id)
		keys = append(keys, k)
		keyToID[k] = id
	}
	var rows []*entity.SystemSettings
	if err := dao.SystemSettings.Ctx(ctx).WhereIn(dao.SystemSettings.Columns().SettingKey, keys).Scan(&rows); err != nil {
		return out
	}
	for _, r := range rows {
		id, ok := keyToID[r.SettingKey]
		if !ok || r.ValueCipher == "" {
			continue
		}
		plain, err := crypto.DecryptSecret(r.ValueCipher)
		if err != nil {
			continue
		}
		var cfg Config
		if json.Unmarshal([]byte(plain), &cfg) == nil {
			out[id] = cfg
		}
	}
	return out
}

// Delete 清理自定义域名对应的加密证书记录与本地 SNI 缓存。
func Delete(ctx context.Context, domainID int64, domain string) {
	_, _ = dao.SystemSettings.Ctx(ctx).Where(do.SystemSettings{SettingKey: settingKey(domainID)}).Delete()
	InvalidateHost(domain)
}

// InvalidateHost 清理指定域名（或留空清理全部）的本地 SNI 证书缓存，供多副本事件总线调用。
func InvalidateHost(domain string) {
	host := strings.ToLower(strings.TrimSpace(domain))
	certCacheMu.Lock()
	if host == "" {
		certCache = make(map[string]cachedCertEntry)
	} else {
		delete(certCache, host)
	}
	certCacheMu.Unlock()
}

// GetCertificate 按 TLS SNI 动态返回自定义域名上传的证书，未命中时尝试回落到平台默认证书文件。
func GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	host := strings.ToLower(strings.TrimSpace(hello.ServerName))
	if host != "" {
		now := time.Now()
		certCacheMu.RLock()
		ent, ok := certCache[host]
		certCacheMu.RUnlock()
		if ok && now.Before(ent.expiresAt) {
			if ent.cert != nil {
				return ent.cert, nil
			}
			return loadFallbackCert()
		}

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		var loaded *tls.Certificate
		var dom *entity.AppDomains
		if err := dao.AppDomains.Ctx(ctx).Where(do.AppDomains{Domain: host, Enabled: true}).Scan(&dom); err == nil && dom != nil {
			if cfg, exists := Load(ctx, dom.Id); exists && cfg.EnableHTTPS && cfg.CertPEM != "" && cfg.KeyPEM != "" {
				if pair, pErr := tls.X509KeyPair([]byte(cfg.CertPEM), []byte(cfg.KeyPEM)); pErr == nil {
					loaded = &pair
				}
			}
		}
		certCacheMu.Lock()
		if len(certCache) > 2048 {
			certCache = make(map[string]cachedCertEntry)
		}
		certCache[host] = cachedCertEntry{
			cert:      loaded,
			expiresAt: now.Add(60 * time.Second),
		}
		certCacheMu.Unlock()
		if loaded != nil {
			return loaded, nil
		}
	}
	return loadFallbackCert()
}

func loadFallbackCert() (*tls.Certificate, error) {
	certFile := strings.TrimSpace(os.Getenv("FNDECK_DEFAULT_TLS_CERT_FILE"))
	keyFile := strings.TrimSpace(os.Getenv("FNDECK_DEFAULT_TLS_KEY_FILE"))
	if certFile != "" && keyFile != "" {
		pair, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err == nil {
			return &pair, nil
		}
	}
	return nil, gerror.New("未找到匹配当前域名的 TLS 证书")
}
