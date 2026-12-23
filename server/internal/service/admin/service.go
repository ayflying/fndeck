// Package admin 实现平台管理端核心业务逻辑：实时仪表盘汇总、用户管理、用户组管理与系统动态配置桥接。
package admin

import (
	"context"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/admin/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/sysconfig"
	svcWorkspace "github.com/ayflying/fndeck/server/internal/service/workspace"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// Service 提供平台管理与仪表盘聚合能力。
type Service struct {
	wsSvc  *svcWorkspace.Service
	cfgSvc *sysconfig.Service
	hub    *tunnel.Hub
}

// New 创建平台管理服务实例。
func New() *Service {
	return &Service{
		wsSvc:  svcWorkspace.New(),
		cfgSvc: sysconfig.New(),
		hub:    tunnel.DefaultHub(),
	}
}

// requireSuperAdmin 统一校验当前调用方必须为平台超级管理员（且 PAT 需具备 admin:write 权限）。
func requireSuperAdmin(ctx context.Context) (*bizctx.AuthUser, error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if !u.IsSuperAdmin() || !u.HasScope(consts.ScopeAdminWrite) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可执行此操作")
	}
	return u, nil
}

// GetSettings 获取全部脱敏系统动态配置（仅 super_admin）。
func (s *Service) GetSettings(ctx context.Context) (*v1.GetSettingsRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	view, err := s.cfgSvc.GetAll(ctx)
	if err != nil {
		return nil, err
	}
	return &v1.GetSettingsRes{Settings: *view}, nil
}

// SaveOTLP 保存并热生效 OTLP 配置（仅 super_admin）。
func (s *Service) SaveOTLP(ctx context.Context, req *v1.SaveOTLPReq) (*v1.SaveOTLPRes, error) {
	actor, err := requireSuperAdmin(ctx)
	if err != nil {
		return nil, err
	}
	view, err := s.cfgSvc.SaveOTLP(ctx, actor.UserId, req.ToOTLPConfig())
	if err != nil {
		return nil, err
	}
	audit.Record(ctx, "settings.otlp.save", "settings", "otlp", map[string]any{
		"enabled":        req.Enabled,
		"enable_logs":    req.EnableLogs,
		"enable_metrics": req.EnableMetrics,
		"endpoint":       req.Endpoint,
	})
	return &v1.SaveOTLPRes{Settings: *view}, nil
}

// TestOTLP 发送 OTLP 真实探针测试连通性（仅 super_admin）。
func (s *Service) TestOTLP(ctx context.Context, req *v1.TestOTLPReq) (*v1.TestOTLPRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	detail, err := s.cfgSvc.TestOTLP(ctx, req.ToOTLPConfig())
	if err != nil {
		return nil, err
	}
	return &v1.TestOTLPRes{Ok: true, Detail: detail}, nil
}

// SaveS3 保存并热生效 S3 配置（仅 super_admin）。
func (s *Service) SaveS3(ctx context.Context, req *v1.SaveS3Req) (*v1.SaveS3Res, error) {
	actor, err := requireSuperAdmin(ctx)
	if err != nil {
		return nil, err
	}
	view, err := s.cfgSvc.SaveS3(ctx, actor.UserId, req.ToS3Config())
	if err != nil {
		return nil, err
	}
	audit.Record(ctx, "settings.s3.save", "settings", "s3", map[string]any{
		"enabled":  req.Enabled,
		"endpoint": req.Endpoint,
		"bucket":   req.Bucket,
		"region":   req.Region,
	})
	return &v1.SaveS3Res{Settings: *view}, nil
}

// TestS3 探测 S3 桶读写连通性（仅 super_admin）。
func (s *Service) TestS3(ctx context.Context, req *v1.TestS3Req) (*v1.TestS3Res, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	if err := s.cfgSvc.TestS3(ctx, req.ToS3Config()); err != nil {
		return nil, err
	}
	return &v1.TestS3Res{Ok: true, Message: "S3 桶读写连通性验证通过"}, nil
}

// SaveGeneral 保存平台基础策略（仅 super_admin）。
func (s *Service) SaveGeneral(ctx context.Context, req *v1.SaveGeneralReq) (*v1.SaveGeneralRes, error) {
	actor, err := requireSuperAdmin(ctx)
	if err != nil {
		return nil, err
	}
	enableHTTPS := sysconfig.PublicScheme() == "https"
	if req.EnableHTTPS != nil {
		enableHTTPS = *req.EnableHTTPS
	}
	view, err := s.cfgSvc.SaveGeneral(ctx, actor.UserId, sysconfig.GeneralConfig{
		AllowRegister:      req.AllowRegister,
		SiteTitle:          req.SiteTitle,
		DefaultDomain:      req.DefaultDomain,
		EnableHTTPS:        enableHTTPS,
		DefaultUserGroupID: req.DefaultUserGroupId,
		ICPNumber:          req.ICPNumber,
		PSBNumber:          req.PSBNumber,
		PSBUrl:             req.PSBUrl,
		FooterText:         req.FooterText,
		AnalyticsCode:      req.AnalyticsCode,
	})
	if err != nil {
		return nil, err
	}
	audit.Record(ctx, "settings.general.save", "settings", "general", map[string]any{
		"allow_register":        req.AllowRegister,
		"site_title":            req.SiteTitle,
		"default_domain":        req.DefaultDomain,
		"enable_https":          enableHTTPS,
		"default_user_group_id": view.General.DefaultUserGroupID,
		"icp_number":            view.General.ICPNumber,
		"psb_number":            view.General.PSBNumber,
		"has_analytics_code":    view.General.AnalyticsCode != "",
	})
	return &v1.SaveGeneralRes{Settings: *view}, nil
}

// SaveAntiAbuse 保存并热生效平台全局防刷与统一单用户防刷配置（仅 super_admin）。
func (s *Service) SaveAntiAbuse(ctx context.Context, req *v1.SaveAntiAbuseReq) (*v1.SaveAntiAbuseRes, error) {
	actor, err := requireSuperAdmin(ctx)
	if err != nil {
		return nil, err
	}
	view, err := s.cfgSvc.SaveAntiAbuse(ctx, actor.UserId, billing.AntiAbuseConfig{
		Enabled: req.Enabled,
		Global:  req.Global,
		PerUser: req.PerUser,
	})
	if err != nil {
		return nil, err
	}
	audit.Record(ctx, "settings.anti_abuse.save", "settings", "anti_abuse", map[string]any{
		"enabled":  view.AntiAbuse.Enabled,
		"global":   view.AntiAbuse.Global,
		"per_user": view.AntiAbuse.PerUser,
	})
	return &v1.SaveAntiAbuseRes{Settings: *view}, nil
}

// SaveCasdoor 保存并热生效 Casdoor 单点登录配置（仅 super_admin）。
func (s *Service) SaveCasdoor(ctx context.Context, req *v1.SaveCasdoorReq) (*v1.SaveCasdoorRes, error) {
	actor, err := requireSuperAdmin(ctx)
	if err != nil {
		return nil, err
	}
	view, err := s.cfgSvc.SaveCasdoor(ctx, actor.UserId, req.ToCasdoorConfig())
	if err != nil {
		return nil, err
	}
	audit.Record(ctx, "settings.casdoor.save", "settings", "casdoor", map[string]any{
		"enabled":                  view.Casdoor.Enabled,
		"endpoint":                 view.Casdoor.Endpoint,
		"organization_name":        view.Casdoor.OrganizationName,
		"application_name":         view.Casdoor.ApplicationName,
		"auto_create_user":         view.Casdoor.AutoCreateUser,
		"disable_local_user_login": view.Casdoor.DisableLocalUserLogin,
	})
	return &v1.SaveCasdoorRes{Settings: *view}, nil
}

// TestCasdoor 探测 Casdoor 服务连通性与证书配置（仅 super_admin）。
func (s *Service) TestCasdoor(ctx context.Context, req *v1.TestCasdoorReq) (*v1.TestCasdoorRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	msg, err := s.cfgSvc.TestCasdoor(ctx, req.ToCasdoorConfig())
	if err != nil {
		return nil, err
	}
	return &v1.TestCasdoorRes{Ok: true, Message: msg}, nil
}
