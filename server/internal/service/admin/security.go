package admin

import (
	"context"
	"strings"

	v1 "github.com/ayflying/fndeck/server/api/admin/v1"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
)

// SaveSecurity 保存并热生效安全防护配置（仅 super_admin）。
func (s *Service) SaveSecurity(ctx context.Context, req *v1.SaveSecurityReq) (*v1.SaveSecurityRes, error) {
	actor, err := requireSuperAdmin(ctx)
	if err != nil {
		return nil, err
	}
	view, err := s.cfgSvc.SaveSecurity(ctx, actor.UserId, secguard.SecurityConfig{
		Enabled:                 req.Enabled,
		TrustedProxies:          req.TrustedProxies,
		TrustCDNHeaders:         req.TrustCDNHeaders,
		IPPerSecQPS:             req.IPPerSecQPS,
		AutoBanEnabled:          req.AutoBanEnabled,
		AutoBanWindowSec:        req.AutoBanWindowSec,
		AutoBanThreshold:        req.AutoBanThreshold,
		AutoBanDurationSec:      req.AutoBanDurationSec,
		BlockSuspiciousScan:     req.BlockSuspiciousScan,
		SubdomainNotFoundTTLSec: req.SubdomainNotFoundTTLSec,
		ColdStartMaxConcurrent:  req.ColdStartMaxConcurrent,
		ColdStartIPPerMin:       req.ColdStartIPPerMin,
		WhitelistIPs:            req.WhitelistIPs,
		BlacklistIPs:            req.BlacklistIPs,
	})
	if err != nil {
		return nil, err
	}
	audit.Record(ctx, "settings.security.save", "settings", "security", map[string]any{
		"enabled":              view.Security.Enabled,
		"ip_per_sec_qps":       view.Security.IPPerSecQPS,
		"auto_ban_enabled":     view.Security.AutoBanEnabled,
		"auto_ban_threshold":   view.Security.AutoBanThreshold,
		"cold_start_max":       view.Security.ColdStartMaxConcurrent,
		"whitelist_count":      len(view.Security.WhitelistIPs),
		"blacklist_count":      len(view.Security.BlacklistIPs),
		"trusted_proxies_cnt":  len(view.Security.TrustedProxies),
	})
	return &v1.SaveSecurityRes{Settings: *view}, nil
}

// ListSecurityBans 返回当前生效的临时封禁 IP 列表及调用方真实 IP（仅 super_admin）。
func (s *Service) ListSecurityBans(ctx context.Context, _ *v1.ListSecurityBansReq) (*v1.ListSecurityBansRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	bans := secguard.ListActiveBans(ctx)
	if bans == nil {
		bans = []secguard.BanRecord{}
	}
	return &v1.ListSecurityBansRes{
		ClientIP: secguard.ExtractRealClientIPFromContext(ctx),
		Bans:     bans,
	}, nil
}

// UnbanSecurityIP 解除单个 IP 或全部临时封禁（仅 super_admin）。
func (s *Service) UnbanSecurityIP(ctx context.Context, req *v1.UnbanSecurityIPReq) (*v1.UnbanSecurityIPRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	target := strings.TrimSpace(req.IP)
	removed := secguard.UnbanIP(ctx, target)
	audit.Record(ctx, "settings.security.unban", "settings", target, map[string]any{
		"ip":      target,
		"removed": removed,
	})
	return &v1.UnbanSecurityIPRes{Removed: removed}, nil
}
