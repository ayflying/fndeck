// Package sysconfig 实现系统管理动态配置中心（OTLP 可观测性、S3 对象存储与平台基础策略）。
// 全部配置使用 AES-256-GCM 加密保存在 PostgreSQL system_settings 表，支持热生效与安全脱敏回显。
package sysconfig

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/autoupdate"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/casdoor"
	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
)

const (
	KeyOTLP      = "otlp"
	KeyS3        = "s3"
	KeyGeneral   = "general"
	KeyBilling   = "billing"
	KeyCasdoor    = "casdoor"
	KeyAntiAbuse  = "anti_abuse"
	KeySecurity     = "security"
	KeyAutoUpdate   = "auto_update"
	KeyHubNodesMeta = "hub_nodes_meta"

	maskedPlaceholder = "********"
)

// GeneralConfig 平台基础策略动态配置。
type GeneralConfig struct {
	AllowRegister      bool   `json:"allow_register"`
	SiteTitle          string `json:"site_title"`
	DefaultDomain      string `json:"default_domain"`
	EnableHTTPS        bool   `json:"enable_https"`
	DefaultUserGroupID int64  `json:"default_user_group_id"` // 新注册用户（含 Casdoor 首次建号）自动加入的默认用户组 ID，0 表示不自动分配
	ICPNumber          string `json:"icp_number"`            // ICP 备案号（如 鄂ICP备2026000001号-1）
	PSBNumber          string `json:"psb_number"`            // 公安联网备案号（如 鄂公网安备42010002000001号）
	PSBUrl             string `json:"psb_url"`               // 公安联网备案查询链接（留空自动根据备案号数字拼接官方地址）
	FooterText         string `json:"footer_text"`           // 底部自定义版权/说明文案（留空默认显示 © 2026 平台名）
	AnalyticsCode      string `json:"analytics_code"`        // 站点统计代码（支持粘贴第三方统计 <script> 或统计展示片段）
}

// PublicSiteInfo 面向公开首页与登录页的脱敏站点展示配置（仅含展示文案、备案号与统计片段，不含管理策略）。
type PublicSiteInfo struct {
	SiteTitle     string `json:"site_title"`
	ICPNumber     string `json:"icp_number"`
	PSBNumber     string `json:"psb_number"`
	PSBUrl        string `json:"psb_url"`
	FooterText    string `json:"footer_text"`
	AnalyticsCode string `json:"analytics_code"`
}

// SanitizedSettingsView 返回给管理 Web 的脱敏配置快照（不回显密文，标明已配置的密钥字段）。
type SanitizedSettingsView struct {
	OTLP             telemetry.OTLPConfig        `json:"otlp"`
	OTLPKeysSet      []string                    `json:"otlp_header_keys_set"`
	S3               artifact.S3Config           `json:"s3"`
	S3HasSecret      bool                        `json:"s3_has_secret"`
	General          GeneralConfig               `json:"general"`
	Casdoor          casdoor.Config              `json:"casdoor"`
	CasdoorHasSecret bool                        `json:"casdoor_has_secret"`
	AntiAbuse        billing.AntiAbuseConfig     `json:"anti_abuse"`
	AntiAbuseToday   billing.AntiAbuseTodayStats `json:"anti_abuse_today"`
	Security         secguard.SecurityConfig     `json:"security"`
}

var (
	generalMu     sync.RWMutex
	generalLoaded bool
	generalCfg    = GeneralConfig{
		AllowRegister: true,
		SiteTitle:     "fndeck",
		EnableHTTPS:   true,
	}
)

// Service 提供系统动态配置读写、热应用与连通性探针校验。
type Service struct{}

// New 创建系统配置服务实例。
func New() *Service {
	return &Service{}
}

// AllowRegister 返回当前是否开放新用户自助注册（供认证服务动态读取）。
func AllowRegister() bool {
	generalMu.RLock()
	defer generalMu.RUnlock()
	return generalCfg.AllowRegister
}

// DefaultUserGroupID 返回新注册普通用户默认加入的用户组 ID（0 表示不自动分配，未分组账号禁止创建应用）。
func DefaultUserGroupID() int64 {
	generalMu.RLock()
	defer generalMu.RUnlock()
	return generalCfg.DefaultUserGroupID
}

// SiteTitle 返回当前平台名称（供登录页等公开接口动态读取）。
func SiteTitle() string {
	generalMu.RLock()
	defer generalMu.RUnlock()
	if strings.TrimSpace(generalCfg.SiteTitle) == "" {
		return "fndeck"
	}
	return generalCfg.SiteTitle
}

// CurrentPublicSiteInfo 返回当前生效的公开站点展示配置（平台名、ICP/公安备案与底部统计代码）。
func CurrentPublicSiteInfo() PublicSiteInfo {
	generalMu.RLock()
	defer generalMu.RUnlock()
	title := strings.TrimSpace(generalCfg.SiteTitle)
	if title == "" {
		title = "fndeck"
	}
	return PublicSiteInfo{
		SiteTitle:     title,
		ICPNumber:     strings.TrimSpace(generalCfg.ICPNumber),
		PSBNumber:     strings.TrimSpace(generalCfg.PSBNumber),
		PSBUrl:        strings.TrimSpace(generalCfg.PSBUrl),
		FooterText:    strings.TrimSpace(generalCfg.FooterText),
		AnalyticsCode: strings.TrimSpace(generalCfg.AnalyticsCode),
	}
}

// NormalizeBaseDomain 清洗默认泛域名后缀（转小写、去除误填的协议前缀、通配符 *. 及末尾斜杠）。
func NormalizeBaseDomain(raw string) string {
	d := strings.ToLower(strings.TrimSpace(raw))
	d = strings.TrimPrefix(d, "https://")
	d = strings.TrimPrefix(d, "http://")
	if idx := strings.IndexByte(d, '/'); idx >= 0 {
		d = d[:idx]
	}
	d = strings.TrimPrefix(d, "*.")
	d = strings.Trim(d, ".")
	return d
}

// DefaultDomain 返回当前生效的默认泛域名后缀（热配置优先，其次环境变量 FNDECK_BASE_DOMAIN，最后兜底 fn.local.test）。
// 供应用 URL 构造、网关泛域名路由、自定义域名保留校验与 Cron 调度统一复用，确保改一处全链路即时生效。
func DefaultDomain() string {
	generalMu.RLock()
	configured := NormalizeBaseDomain(generalCfg.DefaultDomain)
	generalMu.RUnlock()
	if configured != "" {
		return configured
	}
	if envDom := NormalizeBaseDomain(os.Getenv("FNDECK_BASE_DOMAIN")); envDom != "" {
		return envDom
	}
	return "fn.local.test"
}

// PublicScheme 返回应用默认访问协议（"https" 或 "http"）。
// 优先采用平台基础策略中的 HTTPS 开关；未在后台保存过时回落环境变量 FNDECK_PUBLIC_SCHEME（默认 https）。
func PublicScheme() string {
	generalMu.RLock()
	loaded := generalLoaded
	httpsEnabled := generalCfg.EnableHTTPS
	generalMu.RUnlock()
	if loaded {
		if httpsEnabled {
			return "https"
		}
		return "http"
	}
	if defaultEnableHTTPSFromEnv() {
		return "https"
	}
	return "http"
}

func defaultEnableHTTPSFromEnv() bool {
	s := strings.ToLower(strings.TrimSpace(os.Getenv("FNDECK_PUBLIC_SCHEME")))
	return s != "http"
}

// Bootstrap 在 Hub 启动时从数据库加载已保存的 OTLP、S3 与平台基础配置并热应用。
func (s *Service) Bootstrap(ctx context.Context) {
	if otlpCfg, ok := s.loadOTLP(ctx); ok {
		telemetry.Default().Configure(otlpCfg)
		g.Log().Infof(ctx, "已从系统管理加载 OTLP 配置（enabled=%v）", otlpCfg.Enabled)
	}
	if s3Cfg, ok := s.loadS3(ctx); ok {
		if err := artifact.ApplyDynamicS3Config(s3Cfg); err != nil {
			g.Log().Warningf(ctx, "应用数据库 S3 配置失败: %v", err)
		} else {
			g.Log().Infof(ctx, "已从系统管理加载 S3 配置（enabled=%v）", s3Cfg.Enabled)
		}
	}
	if genCfg, ok := s.loadGeneral(ctx); ok {
		setGeneralCache(genCfg)
	}
	if billCfg, ok := s.loadBilling(ctx); ok {
		billing.ApplyConfig(billCfg)
		g.Log().Infof(ctx, "已从系统管理加载按量计费配置（enabled=%v, enforce_mode=%s）", billCfg.Enabled, billCfg.EnforceMode)
	}
	if cdCfg, ok := s.loadCasdoor(ctx); ok {
		casdoor.ApplyConfig(cdCfg)
		g.Log().Infof(ctx, "已从系统管理加载 Casdoor 认证配置（enabled=%v, disable_local_user_login=%v）", cdCfg.Enabled, cdCfg.DisableLocalUserLogin)
	}
	if aaCfg, ok := s.loadAntiAbuse(ctx); ok {
		billing.ApplyAntiAbuseConfig(aaCfg)
		g.Log().Infof(ctx, "已从系统管理加载平台防刷配置（enabled=%v, global_qps=%d, user_qps=%d）", aaCfg.Enabled, aaCfg.Global.MaxQPS, aaCfg.PerUser.MaxQPS)
	}
	if secCfg, ok := s.loadSecurity(ctx); ok {
		secguard.ApplyConfig(secCfg)
		g.Log().Infof(ctx, "已从系统管理加载安全防护配置（enabled=%v, ip_qps=%d, auto_ban=%v, cold_start_max=%d）", secCfg.Enabled, secCfg.IPPerSecQPS, secCfg.AutoBanEnabled, secCfg.ColdStartMaxConcurrent)
	}
	if auCfg, ok := s.loadAutoUpdate(ctx); ok {
		autoupdate.ApplyConfig(auCfg)
		g.Log().Infof(ctx, "已从系统管理加载自动更新配置（agent=%v, gateway=%v, interval=%dm）", auCfg.AutoUpdateAgent, auCfg.AutoUpdateGateway, auCfg.CheckIntervalMin)
	}
	if hubMeta, ok := s.loadHubNodesMeta(ctx); ok {
		autoupdate.ApplyHubNodesMeta(hubMeta)
	}
}

// ReloadKey 根据集群广播按需热重载单个配置分片（多副本下确保全部 Hub 实例内存配置实时一致）。
func (s *Service) ReloadKey(ctx context.Context, key string) {
	switch strings.TrimSpace(key) {
	case KeyOTLP:
		if otlpCfg, ok := s.loadOTLP(ctx); ok {
			telemetry.Default().Configure(otlpCfg)
		}
	case KeyS3:
		if s3Cfg, ok := s.loadS3(ctx); ok {
			_ = artifact.ApplyDynamicS3Config(s3Cfg)
		}
	case KeyGeneral:
		if genCfg, ok := s.loadGeneral(ctx); ok {
			setGeneralCache(genCfg)
		}
	case KeyBilling:
		if billCfg, ok := s.loadBilling(ctx); ok {
			billing.ApplyConfig(billCfg)
		}
	case KeyCasdoor:
		if cdCfg, ok := s.loadCasdoor(ctx); ok {
			casdoor.ApplyConfig(cdCfg)
		}
	case KeyAntiAbuse:
		if aaCfg, ok := s.loadAntiAbuse(ctx); ok {
			billing.ApplyAntiAbuseConfig(aaCfg)
		}
	case KeySecurity:
		if secCfg, ok := s.loadSecurity(ctx); ok {
			secguard.ApplyConfig(secCfg)
		}
	case KeyAutoUpdate:
		if auCfg, ok := s.loadAutoUpdate(ctx); ok {
			autoupdate.ApplyConfig(auCfg)
		}
	case KeyHubNodesMeta:
		hubMeta, _ := s.loadHubNodesMeta(ctx)
		autoupdate.ApplyHubNodesMeta(hubMeta)
	default:
		s.Bootstrap(ctx)
	}
}

// GetAll 返回当前全部系统配置（脱敏后供超管界面编辑）。
func (s *Service) GetAll(ctx context.Context) (*SanitizedSettingsView, error) {
	otlpCfg, ok := s.loadOTLP(ctx)
	if !ok {
		otlpCfg = telemetry.Default().CurrentConfig()
	}
	sanitizedHeaders := make(map[string]string, len(otlpCfg.Headers))
	setKeys := make([]string, 0, len(otlpCfg.Headers))
	for k, v := range otlpCfg.Headers {
		setKeys = append(setKeys, k)
		if isSensitiveHeader(k) && v != "" {
			sanitizedHeaders[k] = maskedPlaceholder
		} else {
			sanitizedHeaders[k] = v
		}
	}
	otlpCfg.Headers = sanitizedHeaders

	s3Cfg, hasS3 := s.loadS3(ctx)
	if !hasS3 {
		s3Cfg = defaultS3FromEnv()
	}
	hasSecret := strings.TrimSpace(s3Cfg.SecretKey) != ""
	if hasSecret {
		s3Cfg.SecretKey = ""
	}

	genCfg, hasGen := s.loadGeneral(ctx)
	if !hasGen {
		genCfg = defaultGeneralFromEnv()
	}

	cdCfg, hasCasdoor := s.loadCasdoor(ctx)
	if !hasCasdoor {
		cdCfg = casdoor.DefaultFromEnv()
	}
	cdCfg = casdoor.NormalizeConfig(cdCfg)
	cdHasSecret := strings.TrimSpace(cdCfg.ClientSecret) != ""
	if cdHasSecret {
		cdCfg.ClientSecret = ""
	}

	aaCfg, hasAA := s.loadAntiAbuse(ctx)
	if !hasAA {
		aaCfg = billing.CurrentAntiAbuseConfig()
	}

	secCfg, hasSec := s.loadSecurity(ctx)
	if !hasSec {
		secCfg = secguard.CurrentConfig()
	}

	return &SanitizedSettingsView{
		OTLP:             otlpCfg,
		OTLPKeysSet:      setKeys,
		S3:               s3Cfg,
		S3HasSecret:      hasSecret,
		General:          genCfg,
		Casdoor:          cdCfg,
		CasdoorHasSecret: cdHasSecret,
		AntiAbuse:        billing.NormalizeAntiAbuseConfig(aaCfg),
		AntiAbuseToday:   billing.DefaultMeter().GetGlobalTodayStats(ctx),
		Security:         secguard.NormalizeConfig(secCfg),
	}, nil
}

// SaveOTLP 保存并热生效 OTLP 日志与指标配置（若敏感 Header 传入掩码或留空则保留原密文）。
func (s *Service) SaveOTLP(ctx context.Context, userID int64, incoming telemetry.OTLPConfig) (*SanitizedSettingsView, error) {
	merged := s.mergeOTLPSecrets(ctx, incoming)
	if merged.Enabled && strings.TrimSpace(merged.Endpoint) == "" &&
		strings.TrimSpace(merged.LogsEndpoint) == "" &&
		strings.TrimSpace(merged.MetricsEndpoint) == "" {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "开启 OTLP 上报前请填写 Endpoint 地址")
	}
	if err := s.saveEncrypted(ctx, KeyOTLP, userID, merged); err != nil {
		return nil, err
	}
	telemetry.Default().Configure(merged)
	clusterbus.Publish(ctx, clusterbus.TopicSysConfigReload, KeyOTLP)
	return s.GetAll(ctx)
}

// TestOTLP 使用前端提交的配置（自动合并库中保留的密文头）发送真实测试探针。
func (s *Service) TestOTLP(ctx context.Context, incoming telemetry.OTLPConfig) (map[string]any, error) {
	merged := s.mergeOTLPSecrets(ctx, incoming)
	return telemetry.Default().SendTestProbe(ctx, merged)
}

// SaveS3 保存并热生效 S3 对象存储配置（留空 SecretKey 时保留库中原密文）。
func (s *Service) SaveS3(ctx context.Context, userID int64, incoming artifact.S3Config) (*SanitizedSettingsView, error) {
	merged := s.mergeS3Secret(ctx, incoming)
	if err := artifact.ApplyDynamicS3Config(merged); err != nil {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, err.Error())
	}
	if err := s.saveEncrypted(ctx, KeyS3, userID, merged); err != nil {
		return nil, err
	}
	clusterbus.Publish(ctx, clusterbus.TopicSysConfigReload, KeyS3)
	return s.GetAll(ctx)
}

// TestS3 真实探测 S3 桶连通性（自动合并已保存的 SecretKey）。
func (s *Service) TestS3(ctx context.Context, incoming artifact.S3Config) error {
	merged := s.mergeS3Secret(ctx, incoming)
	return artifact.TestS3Connection(ctx, merged)
}

// SaveGeneral 保存平台基础策略配置并立即热生效至全链路与多副本集群。
func (s *Service) SaveGeneral(ctx context.Context, userID int64, cfg GeneralConfig) (*SanitizedSettingsView, error) {
	cfg.SiteTitle = strings.TrimSpace(cfg.SiteTitle)
	if cfg.SiteTitle == "" {
		cfg.SiteTitle = "fndeck"
	}
	cfg.DefaultDomain = NormalizeBaseDomain(cfg.DefaultDomain)
	cfg.ICPNumber = strings.TrimSpace(cfg.ICPNumber)
	cfg.PSBNumber = strings.TrimSpace(cfg.PSBNumber)
	cfg.PSBUrl = strings.TrimSpace(cfg.PSBUrl)
	cfg.FooterText = strings.TrimSpace(cfg.FooterText)
	cfg.AnalyticsCode = strings.TrimSpace(cfg.AnalyticsCode)
	if len([]rune(cfg.ICPNumber)) > 128 || len([]rune(cfg.PSBNumber)) > 128 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "备案号长度不能超过 128 个字符")
	}
	if len([]rune(cfg.FooterText)) > 256 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "底部版权说明长度不能超过 256 个字符")
	}
	if len(cfg.AnalyticsCode) > 8192 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "统计代码总长度不能超过 8 KB")
	}
	if cfg.PSBUrl != "" {
		lowURL := strings.ToLower(cfg.PSBUrl)
		if !strings.HasPrefix(lowURL, "https://") && !strings.HasPrefix(lowURL, "http://") {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "公安备案链接仅支持 http:// 或 https:// 地址")
		}
		if len(cfg.PSBUrl) > 512 {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "公安备案链接长度不能超过 512 个字符")
		}
	}
	if cfg.DefaultUserGroupID < 0 {
		cfg.DefaultUserGroupID = 0
	}
	if cfg.DefaultUserGroupID > 0 {
		cnt, err := dao.UserGroups.Ctx(ctx).Where(do.UserGroups{Id: cfg.DefaultUserGroupID}).Count()
		if err != nil {
			return nil, gerror.Wrap(err, "校验默认注册用户组失败")
		}
		if cnt == 0 {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "所选默认注册用户组不存在")
		}
	}
	if err := s.saveEncrypted(ctx, KeyGeneral, userID, cfg); err != nil {
		return nil, err
	}
	setGeneralCache(cfg)
	clusterbus.Publish(ctx, clusterbus.TopicSysConfigReload, KeyGeneral)
	return s.GetAll(ctx)
}

// SaveCasdoor 保存并热生效 Casdoor 单点登录配置（留空 ClientSecret 时保留库中原密文）。
func (s *Service) SaveCasdoor(ctx context.Context, userID int64, incoming casdoor.Config) (*SanitizedSettingsView, error) {
	merged := casdoor.NormalizeConfig(s.mergeCasdoorSecret(ctx, incoming))
	if err := casdoor.ValidateConfig(merged, false); err != nil {
		return nil, err
	}
	if err := s.saveEncrypted(ctx, KeyCasdoor, userID, merged); err != nil {
		return nil, err
	}
	casdoor.ApplyConfig(merged)
	clusterbus.Publish(ctx, clusterbus.TopicSysConfigReload, KeyCasdoor)
	return s.GetAll(ctx)
}

// TestCasdoor 真实探测 Casdoor 服务连通性与证书格式（自动合并已保存的 ClientSecret）。
func (s *Service) TestCasdoor(ctx context.Context, incoming casdoor.Config) (string, error) {
	merged := casdoor.NormalizeConfig(s.mergeCasdoorSecret(ctx, incoming))
	return casdoor.TestConnection(ctx, merged)
}

// SaveAntiAbuse 保存并热生效平台全局防刷与统一单用户防刷配置，同步广播集群各 Hub 副本。
func (s *Service) SaveAntiAbuse(ctx context.Context, userID int64, incoming billing.AntiAbuseConfig) (*SanitizedSettingsView, error) {
	norm := billing.NormalizeAntiAbuseConfig(incoming)
	if err := s.saveEncrypted(ctx, KeyAntiAbuse, userID, norm); err != nil {
		return nil, err
	}
	billing.ApplyAntiAbuseConfig(norm)
	clusterbus.Publish(ctx, clusterbus.TopicSysConfigReload, KeyAntiAbuse)
	return s.GetAll(ctx)
}

func (s *Service) loadAntiAbuse(ctx context.Context) (billing.AntiAbuseConfig, bool) {
	cfg := billing.DefaultAntiAbuseConfig()
	ok := s.loadEncrypted(ctx, KeyAntiAbuse, &cfg)
	return cfg, ok
}

// SaveSecurity 保存并热生效安全防护配置（真实 IP 限流、黑白名单、自动临时封禁、泛域名 404 负缓存与冷启动闸门），同步广播多副本集群。
func (s *Service) SaveSecurity(ctx context.Context, userID int64, incoming secguard.SecurityConfig) (*SanitizedSettingsView, error) {
	norm := secguard.NormalizeConfig(incoming)
	if err := s.saveEncrypted(ctx, KeySecurity, userID, norm); err != nil {
		return nil, err
	}
	secguard.ApplyConfig(norm)
	clusterbus.Publish(ctx, clusterbus.TopicSysConfigReload, KeySecurity)
	return s.GetAll(ctx)
}

func (s *Service) loadSecurity(ctx context.Context) (secguard.SecurityConfig, bool) {
	cfg := secguard.DefaultConfig()
	ok := s.loadEncrypted(ctx, KeySecurity, &cfg)
	return cfg, ok
}

// GetAutoUpdateConfig 读取当前生效的算力节点与边缘网关自动更新策略。
func (s *Service) GetAutoUpdateConfig(ctx context.Context) autoupdate.Config {
	if cfg, ok := s.loadAutoUpdate(ctx); ok {
		return autoupdate.NormalizeConfig(cfg)
	}
	return autoupdate.CurrentConfig()
}

// SaveAutoUpdateConfig 保存并热生效算力节点与边缘网关自动更新策略，并广播多副本集群。
func (s *Service) SaveAutoUpdateConfig(ctx context.Context, userID int64, incoming autoupdate.Config) (autoupdate.Config, error) {
	norm := autoupdate.NormalizeConfig(incoming)
	if err := s.saveEncrypted(ctx, KeyAutoUpdate, userID, norm); err != nil {
		return autoupdate.Config{}, err
	}
	autoupdate.ApplyConfig(norm)
	clusterbus.Publish(ctx, clusterbus.TopicSysConfigReload, KeyAutoUpdate)
	return norm, nil
}

func (s *Service) loadAutoUpdate(ctx context.Context) (autoupdate.Config, bool) {
	cfg := autoupdate.DefaultConfig()
	ok := s.loadEncrypted(ctx, KeyAutoUpdate, &cfg)
	return cfg, ok
}

// GetBillingConfig 读取当前按量计费配置（未持久化时返回默认推荐配置）。
func (s *Service) GetBillingConfig(ctx context.Context) billing.Config {
	if cfg, ok := s.loadBilling(ctx); ok {
		return billing.NormalizeConfig(cfg)
	}
	return billing.CurrentConfig()
}

// SaveBillingConfig 保存并热生效按量计费单价、欠费模式与节点池倍率配置。
func (s *Service) SaveBillingConfig(ctx context.Context, userID int64, incoming billing.Config) (billing.Config, error) {
	norm := billing.NormalizeConfig(incoming)
	if err := s.saveEncrypted(ctx, KeyBilling, userID, norm); err != nil {
		return billing.Config{}, err
	}
	billing.ApplyConfig(norm)
	clusterbus.Publish(ctx, clusterbus.TopicSysConfigReload, KeyBilling)
	return norm, nil
}

func (s *Service) loadBilling(ctx context.Context) (billing.Config, bool) {
	// 读取密文原始 JSON 并执行兼容迁移：旧单维度配置（缺 fn_vcpu_sec_price_yuan）自动平滑拆分为双维度默认单价
	var rec *entity.SystemSettings
	err := dao.SystemSettings.Ctx(ctx).Where(do.SystemSettings{SettingKey: KeyBilling}).Scan(&rec)
	if err != nil || rec == nil || strings.TrimSpace(rec.ValueCipher) == "" {
		return billing.DefaultConfig(), false
	}
	plain, err := crypto.DecryptSecret(rec.ValueCipher)
	if err != nil {
		return billing.DefaultConfig(), false
	}
	cfg, err := billing.UnmarshalConfigWithMigration([]byte(plain))
	if err != nil {
		return billing.DefaultConfig(), false
	}
	return cfg, true
}

func (s *Service) mergeOTLPSecrets(ctx context.Context, incoming telemetry.OTLPConfig) telemetry.OTLPConfig {
	prev, _ := s.loadOTLP(ctx)
	if incoming.Headers == nil {
		incoming.Headers = map[string]string{}
	}
	mergedHeaders := make(map[string]string, len(incoming.Headers))
	for k, v := range incoming.Headers {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		val := strings.TrimSpace(v)
		if (val == "" || val == maskedPlaceholder) && prev.Headers != nil {
			if oldVal, ok := prev.Headers[key]; ok {
				val = oldVal
			}
		}
		if val != "" {
			mergedHeaders[key] = val
		}
	}
	incoming.Headers = mergedHeaders
	return incoming
}

func (s *Service) mergeS3Secret(ctx context.Context, incoming artifact.S3Config) artifact.S3Config {
	if strings.TrimSpace(incoming.SecretKey) == "" || strings.TrimSpace(incoming.SecretKey) == maskedPlaceholder {
		if prev, ok := s.loadS3(ctx); ok && strings.TrimSpace(prev.SecretKey) != "" {
			incoming.SecretKey = prev.SecretKey
		} else {
			incoming.SecretKey = strings.TrimSpace(os.Getenv("FNDECK_S3_SECRET_KEY"))
		}
	}
	return incoming
}

func (s *Service) mergeCasdoorSecret(ctx context.Context, incoming casdoor.Config) casdoor.Config {
	if strings.TrimSpace(incoming.ClientSecret) == "" || strings.TrimSpace(incoming.ClientSecret) == maskedPlaceholder {
		if prev, ok := s.loadCasdoor(ctx); ok && strings.TrimSpace(prev.ClientSecret) != "" {
			incoming.ClientSecret = prev.ClientSecret
		} else {
			incoming.ClientSecret = strings.TrimSpace(os.Getenv("FNDECK_CASDOOR_CLIENT_SECRET"))
		}
	}
	return incoming
}

func (s *Service) loadCasdoor(ctx context.Context) (casdoor.Config, bool) {
	var cfg casdoor.Config
	ok := s.loadEncrypted(ctx, KeyCasdoor, &cfg)
	return cfg, ok
}

func (s *Service) loadOTLP(ctx context.Context) (telemetry.OTLPConfig, bool) {
	var cfg telemetry.OTLPConfig
	ok := s.loadEncrypted(ctx, KeyOTLP, &cfg)
	// 兼容存量配置：已从自定义 Headers 迁移到独立字段的 stream-name，避免重复出现两处配置入口。
	const streamHeader = "stream-name"
	if strings.TrimSpace(cfg.StreamName) == "" {
		if stream, exists := cfg.Headers[streamHeader]; exists && strings.TrimSpace(stream) != "" {
			cfg.StreamName = strings.TrimSpace(stream)
		}
	}
	delete(cfg.Headers, "Stream-Name")
	return cfg, ok
}

func (s *Service) loadS3(ctx context.Context) (artifact.S3Config, bool) {
	var cfg artifact.S3Config
	ok := s.loadEncrypted(ctx, KeyS3, &cfg)
	return cfg, ok
}

func (s *Service) loadGeneral(ctx context.Context) (GeneralConfig, bool) {
	// 预填环境变量推断的默认 HTTPS 开关，兼容旧版本 JSON 中尚未写入 enable_https 字段的存量记录
	cfg := GeneralConfig{
		AllowRegister: true,
		SiteTitle:     "fndeck",
		EnableHTTPS:   defaultEnableHTTPSFromEnv(),
	}
	ok := s.loadEncrypted(ctx, KeyGeneral, &cfg)
	return cfg, ok
}

func (s *Service) loadHubNodesMeta(ctx context.Context) (map[string]autoupdate.HubNodeMeta, bool) {
	var meta map[string]autoupdate.HubNodeMeta
	ok := s.loadEncrypted(ctx, KeyHubNodesMeta, &meta)
	if meta == nil {
		meta = make(map[string]autoupdate.HubNodeMeta)
	}
	return meta, ok
}

// GetHubNodesMeta 返回主库持久化的 Hub 控制面节点元数据映射。
func (s *Service) GetHubNodesMeta(ctx context.Context) map[string]autoupdate.HubNodeMeta {
	meta, _ := s.loadHubNodesMeta(ctx)
	return meta
}

// UpsertHubNodeMeta 更新单个 Hub 控制面节点的自定义元数据（主机名、地域、备注、排空态），
// 落盘后热应用本实例并通过集群事件总线秒级同步至全部在线 Hub 副本。
func (s *Service) UpsertHubNodeMeta(ctx context.Context, userID int64, hubID string, mutate func(*autoupdate.HubNodeMeta)) (autoupdate.HubNodeMeta, error) {
	normID := autoupdate.NormalizeHubID(hubID)
	if normID == "" {
		return autoupdate.HubNodeMeta{}, gerror.NewCode(gcode.CodeValidationFailed, "Hub 实例标识不能为空")
	}
	meta, _ := s.loadHubNodesMeta(ctx)
	cur := meta[normID]
	if mutate != nil {
		mutate(&cur)
	}
	cur.DisplayHostname = strings.TrimSpace(cur.DisplayHostname)
	cur.Region = strings.TrimSpace(cur.Region)
	cur.Note = strings.TrimSpace(cur.Note)
	if cur.DisplayHostname == "" && cur.Region == "" && cur.Note == "" && !cur.Draining {
		delete(meta, normID)
	} else {
		meta[normID] = cur
	}
	if err := s.saveEncrypted(ctx, KeyHubNodesMeta, userID, meta); err != nil {
		return autoupdate.HubNodeMeta{}, err
	}
	autoupdate.ApplyHubNodesMeta(meta)
	clusterbus.Publish(ctx, clusterbus.TopicSysConfigReload, KeyHubNodesMeta)
	return cur, nil
}

// DeleteHubNodeMeta 移除指定 Hub 控制面节点的持久化元数据并同步集群缓存。
func (s *Service) DeleteHubNodeMeta(ctx context.Context, userID int64, hubID string) error {
	normID := autoupdate.NormalizeHubID(hubID)
	if normID == "" {
		return nil
	}
	meta, ok := s.loadHubNodesMeta(ctx)
	if !ok {
		return nil
	}
	if _, exists := meta[normID]; !exists {
		return nil
	}
	delete(meta, normID)
	if err := s.saveEncrypted(ctx, KeyHubNodesMeta, userID, meta); err != nil {
		return err
	}
	autoupdate.ApplyHubNodesMeta(meta)
	clusterbus.Publish(ctx, clusterbus.TopicSysConfigReload, KeyHubNodesMeta)
	return nil
}

func (s *Service) loadEncrypted(ctx context.Context, key string, dest any) bool {
	var rec *entity.SystemSettings
	err := dao.SystemSettings.Ctx(ctx).Where(do.SystemSettings{SettingKey: key}).Scan(&rec)
	if err != nil || rec == nil || strings.TrimSpace(rec.ValueCipher) == "" {
		return false
	}
	plain, err := crypto.DecryptSecret(rec.ValueCipher)
	if err != nil {
		return false
	}
	return json.Unmarshal([]byte(plain), dest) == nil
}

func (s *Service) saveEncrypted(ctx context.Context, key string, userID int64, val any) error {
	raw, err := json.Marshal(val)
	if err != nil {
		return gerror.Wrap(err, "序列化系统配置失败")
	}
	cipherText, err := crypto.EncryptSecret(string(raw))
	if err != nil {
		return gerror.Wrap(err, "加密系统配置失败")
	}
	var existing *entity.SystemSettings
	_ = dao.SystemSettings.Ctx(ctx).Where(do.SystemSettings{SettingKey: key}).Scan(&existing)
	if existing == nil {
		_, err = dao.SystemSettings.Ctx(ctx).Data(do.SystemSettings{
			SettingKey:  key,
			ValueCipher: cipherText,
			UpdatedBy:   userID,
		}).Insert()
	} else {
		_, err = dao.SystemSettings.Ctx(ctx).
			Where(do.SystemSettings{Id: existing.Id}).
			Data(do.SystemSettings{
				ValueCipher: cipherText,
				UpdatedBy:   userID,
			}).Update()
	}
	if err != nil {
		return gerror.Wrap(err, "保存系统配置失败")
	}
	return nil
}

func isSensitiveHeader(k string) bool {
	low := strings.ToLower(strings.TrimSpace(k))
	return strings.Contains(low, "auth") || strings.Contains(low, "token") || strings.Contains(low, "key") || strings.Contains(low, "secret")
}

func defaultS3FromEnv() artifact.S3Config {
	ep := strings.TrimSpace(os.Getenv("FNDECK_S3_ENDPOINT"))
	bkt := strings.TrimSpace(os.Getenv("FNDECK_S3_BUCKET"))
	region := strings.TrimSpace(os.Getenv("FNDECK_S3_REGION"))
	if region == "" {
		region = "us-east-1"
	}
	prefix := strings.TrimSpace(os.Getenv("FNDECK_S3_PREFIX"))
	if prefix == "" {
		prefix = "artifacts"
	}
	return artifact.S3Config{
		Enabled:   ep != "" && bkt != "",
		Endpoint:  ep,
		Bucket:    bkt,
		Region:    region,
		Prefix:    prefix,
		AccessKey: strings.TrimSpace(os.Getenv("FNDECK_S3_ACCESS_KEY")),
		SecretKey: strings.TrimSpace(os.Getenv("FNDECK_S3_SECRET_KEY")),
		PathStyle: !strings.EqualFold(strings.TrimSpace(os.Getenv("FNDECK_S3_PATH_STYLE")), "false"),
	}
}

func defaultGeneralFromEnv() GeneralConfig {
	dom := strings.TrimSpace(os.Getenv("FNDECK_BASE_DOMAIN"))
	if dom == "" {
		dom = "fn.local.test"
	}
	return GeneralConfig{
		AllowRegister: AllowRegister(),
		SiteTitle:     "fndeck",
		DefaultDomain: dom,
		EnableHTTPS:   defaultEnableHTTPSFromEnv(),
	}
}

func setGeneralCache(cfg GeneralConfig) {
	cfg.DefaultDomain = NormalizeBaseDomain(cfg.DefaultDomain)
	generalMu.Lock()
	generalCfg = cfg
	generalLoaded = true
	generalMu.Unlock()
}
