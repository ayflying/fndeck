package app

import (
	"context"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/domaintls"
	"github.com/ayflying/fndeck/server/internal/service/sysconfig"
)

var customDomainPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// NormalizeCustomDomain 规范化并校验自定义独立域名格式（禁止 IP、端口、通配符或保留泛域名后缀）。
func NormalizeCustomDomain(raw, baseDomain string) (string, error) {
	host := strings.ToLower(strings.TrimSpace(raw))
	host = strings.TrimPrefix(host, "http://")
	host = strings.TrimPrefix(host, "https://")
	host = strings.TrimRight(host, "/")
	if idx := strings.IndexByte(host, '/'); idx >= 0 {
		host = host[:idx]
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host == "" || len(host) > 253 {
		return "", gerror.NewCode(gcode.CodeValidationFailed, "自定义域名长度不合法")
	}
	if net.ParseIP(host) != nil {
		return "", gerror.NewCode(gcode.CodeValidationFailed, "自定义域名不能填写 IP 地址")
	}
	if !customDomainPattern.MatchString(host) {
		return "", gerror.NewCode(gcode.CodeValidationFailed, "自定义域名格式不合法，请输入如 api.example.com 的标准域名")
	}
	base := strings.ToLower(strings.TrimSpace(baseDomain))
	if base != "" && (host == base || strings.HasSuffix(host, "."+base)) {
		return "", gerror.NewCodef(gcode.CodeValidationFailed, "禁止将平台内置泛域名后缀 %s 绑定为自定义域名", base)
	}
	return host, nil
}

// hasCrossWorkspaceSubdomainConflict 校验单级横杠域名 <app>-<ws> 是否与其他空间已有应用冲突。
// 例如空间 b-c 下的应用 a 与空间 c 下的应用 a-b 都会拼出 a-b-c，创建时拦截可彻底杜绝跨租户域名碰撞。
func hasCrossWorkspaceSubdomainConflict(ctx context.Context, currentWsID int64, currentWsSlug, appSlug string) (bool, error) {
	combined := appSlug + "-" + currentWsSlug
	type pair struct {
		appPart string
		wsPart  string
	}
	var others []pair
	wsSlugSet := make(map[string]struct{})
	for i := len(combined) - 1; i > 0; i-- {
		if combined[i] != '-' {
			continue
		}
		aPart := combined[:i]
		wPart := combined[i+1:]
		if wPart == currentWsSlug || aPart == "" || wPart == "" {
			continue
		}
		others = append(others, pair{appPart: aPart, wsPart: wPart})
		wsSlugSet[wPart] = struct{}{}
	}
	if len(others) == 0 {
		return false, nil
	}
	wsSlugs := make([]string, 0, len(wsSlugSet))
	for s := range wsSlugSet {
		wsSlugs = append(wsSlugs, s)
	}
	var wsList []*entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).WhereIn(dao.Workspaces.Columns().Slug, wsSlugs).Scan(&wsList); err != nil {
		return false, err
	}
	if len(wsList) == 0 {
		return false, nil
	}
	wsBySlug := make(map[string]int64, len(wsList))
	for _, w := range wsList {
		if w.Id != currentWsID {
			wsBySlug[w.Slug] = w.Id
		}
	}
	for _, p := range others {
		otherWsID, ok := wsBySlug[p.wsPart]
		if !ok {
			continue
		}
		cnt, err := dao.Apps.Ctx(ctx).Where(do.Apps{WorkspaceId: otherWsID, Slug: p.appPart}).Count()
		if err != nil {
			return false, err
		}
		if cnt > 0 {
			return true, nil
		}
	}
	return false, nil
}

// ListDomains 列出指定应用绑定的全部自定义独立域名（包含 HTTPS 状态与脱敏证书摘要）。
func (s *Service) ListDomains(ctx context.Context, req *v1.ListDomainsReq) (*v1.ListDomainsRes, error) {
	_, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeAppsRead)
	if err != nil {
		return nil, err
	}
	var list []*entity.AppDomains
	if err = dao.AppDomains.Ctx(ctx).
		Where(do.AppDomains{AppId: appRec.Id}).
		OrderDesc(dao.AppDomains.Columns().Id).
		Scan(&list); err != nil {
		return nil, gerror.Wrap(err, "查询应用自定义域名列表失败")
	}
	ids := make([]int64, 0, len(list))
	for _, d := range list {
		ids = append(ids, d.Id)
	}
	tlsMap := domaintls.LoadMap(ctx, ids)
	defaultHTTPS := sysconfig.PublicScheme() == "https"

	items := make([]v1.AppDomainItem, 0, len(list))
	for _, d := range list {
		cfg, ok := tlsMap[d.Id]
		if !ok {
			cfg.EnableHTTPS = defaultHTTPS
		}
		items = append(items, toAppDomainItem(d, cfg))
	}
	return &v1.ListDomainsRes{Items: items}, nil
}

// CreateDomain 为应用绑定新的自定义独立域名（全局未删除唯一，支持同时配置 HTTPS 与证书）。
func (s *Service) CreateDomain(ctx context.Context, req *v1.CreateDomainReq) (*v1.CreateDomainRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	var actorID int64
	if u, _ := bizctx.MustAuthUser(ctx); u != nil {
		actorID = u.UserId
	}
	domain, err := NormalizeCustomDomain(req.Domain, currentBaseDomain())
	if err != nil {
		return nil, err
	}

	dupCount, err := dao.AppDomains.Ctx(ctx).Where(do.AppDomains{Domain: domain}).Count()
	if err != nil {
		return nil, gerror.Wrap(err, "校验域名唯一性失败")
	}
	if dupCount > 0 {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "该自定义域名已被其他应用绑定")
	}

	enableHTTPS := sysconfig.PublicScheme() == "https"
	if req.EnableHttps != nil {
		enableHTTPS = *req.EnableHttps
	}
	tlsCfg := domaintls.Config{
		EnableHTTPS: enableHTTPS,
	}
	certPEM := strings.TrimSpace(req.TlsCertPem)
	keyPEM := strings.TrimSpace(req.TlsKeyPem)
	if certPEM != "" || keyPEM != "" {
		sub, notAfter, dnsNames, certErr := domaintls.ValidateAndParseCert(domain, certPEM, keyPEM)
		if certErr != nil {
			return nil, certErr
		}
		tlsCfg.EnableHTTPS = true
		tlsCfg.CertPEM = certPEM
		tlsCfg.KeyPEM = keyPEM
		tlsCfg.Subject = sub
		tlsCfg.NotAfter = notAfter
		tlsCfg.DNSNames = dnsNames
	}

	verifyToken, err := crypto.GenerateRandomToken("fnd-verify-", 12)
	if err != nil {
		return nil, err
	}

	id, err := dao.AppDomains.Ctx(ctx).Data(do.AppDomains{
		AppId:       appRec.Id,
		Domain:      domain,
		Enabled:     true,
		VerifyToken: verifyToken,
		Note:        strings.TrimSpace(req.Note),
	}).InsertAndGetId()
	if err != nil {
		return nil, gerror.Wrap(err, "绑定自定义域名失败")
	}

	if err = domaintls.Save(ctx, id, actorID, domain, tlsCfg); err != nil {
		return nil, err
	}

	var created *entity.AppDomains
	_ = dao.AppDomains.Ctx(ctx).Where(do.AppDomains{Id: id}).Scan(&created)

	audit.Record(ctx, "domain.bind", "domain", ws.Slug+"/"+appRec.Slug, map[string]any{
		"domain_id":    id,
		"domain":       domain,
		"enable_https": tlsCfg.EnableHTTPS,
		"has_tls_cert": tlsCfg.CertPEM != "",
	})
	clusterbus.Publish(ctx, clusterbus.TopicDomainInvalidate, domain)
	return &v1.CreateDomainRes{Domain: toAppDomainItem(created, tlsCfg)}, nil
}

// UpdateDomain 启停或更新自定义域名备注、HTTPS 开关与 TLS 证书。
func (s *Service) UpdateDomain(ctx context.Context, req *v1.UpdateDomainReq) (*v1.UpdateDomainRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	var actorID int64
	if u, _ := bizctx.MustAuthUser(ctx); u != nil {
		actorID = u.UserId
	}
	var target *entity.AppDomains
	if err = dao.AppDomains.Ctx(ctx).Where(do.AppDomains{Id: req.DomainId, AppId: appRec.Id}).Scan(&target); err != nil || target == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "自定义域名记录不存在")
	}

	updateData := do.AppDomains{}
	hasFields := false
	if req.Enabled != nil {
		updateData.Enabled = *req.Enabled
		hasFields = true
	}
	if req.Note != nil {
		updateData.Note = strings.TrimSpace(*req.Note)
		hasFields = true
	}
	if hasFields {
		if _, err = dao.AppDomains.Ctx(ctx).Where(do.AppDomains{Id: target.Id}).Data(updateData).Update(); err != nil {
			return nil, gerror.Wrap(err, "更新自定义域名失败")
		}
	}

	// 读取并按需更新 HTTPS 协议开关及自定义 TLS 证书
	tlsCfg, ok := domaintls.Load(ctx, target.Id)
	if !ok {
		tlsCfg.EnableHTTPS = sysconfig.PublicScheme() == "https"
	}
	tlsDirty := false
	if req.EnableHttps != nil {
		tlsCfg.EnableHTTPS = *req.EnableHttps
		tlsDirty = true
	}
	if req.ClearTlsCert {
		tlsCfg.CertPEM = ""
		tlsCfg.KeyPEM = ""
		tlsCfg.Subject = ""
		tlsCfg.NotAfter = ""
		tlsCfg.DNSNames = nil
		tlsDirty = true
	}
	certPEM := ""
	keyPEM := ""
	if req.TlsCertPem != nil {
		certPEM = strings.TrimSpace(*req.TlsCertPem)
	}
	if req.TlsKeyPem != nil {
		keyPEM = strings.TrimSpace(*req.TlsKeyPem)
	}
	if certPEM != "" || keyPEM != "" {
		sub, notAfter, dnsNames, certErr := domaintls.ValidateAndParseCert(target.Domain, certPEM, keyPEM)
		if certErr != nil {
			return nil, certErr
		}
		tlsCfg.CertPEM = certPEM
		tlsCfg.KeyPEM = keyPEM
		tlsCfg.Subject = sub
		tlsCfg.NotAfter = notAfter
		tlsCfg.DNSNames = dnsNames
		if req.EnableHttps == nil {
			tlsCfg.EnableHTTPS = true
		}
		tlsDirty = true
	}
	if tlsDirty {
		if err = domaintls.Save(ctx, target.Id, actorID, target.Domain, tlsCfg); err != nil {
			return nil, err
		}
	}

	var refreshed *entity.AppDomains
	_ = dao.AppDomains.Ctx(ctx).Where(do.AppDomains{Id: target.Id}).Scan(&refreshed)

	audit.Record(ctx, "domain.update", "domain", ws.Slug+"/"+appRec.Slug, map[string]any{
		"domain_id":    target.Id,
		"domain":       target.Domain,
		"enabled":      refreshed.Enabled,
		"enable_https": tlsCfg.EnableHTTPS,
		"has_tls_cert": tlsCfg.CertPEM != "",
	})
	clusterbus.Publish(ctx, clusterbus.TopicDomainInvalidate, target.Domain)
	return &v1.UpdateDomainRes{Domain: toAppDomainItem(refreshed, tlsCfg)}, nil
}

// DeleteDomain 解绑并软删除自定义域名，同时清理关联的加密证书配置。
func (s *Service) DeleteDomain(ctx context.Context, req *v1.DeleteDomainReq) (*v1.DeleteDomainRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	var target *entity.AppDomains
	if err = dao.AppDomains.Ctx(ctx).Where(do.AppDomains{Id: req.DomainId, AppId: appRec.Id}).Scan(&target); err != nil || target == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "自定义域名记录不存在")
	}
	if _, err = dao.AppDomains.Ctx(ctx).Where(do.AppDomains{Id: target.Id}).Delete(); err != nil {
		return nil, gerror.Wrap(err, "解绑自定义域名失败")
	}
	domaintls.Delete(ctx, target.Id, target.Domain)
	audit.Record(ctx, "domain.delete", "domain", ws.Slug+"/"+appRec.Slug, map[string]any{
		"domain_id": target.Id,
		"domain":    target.Domain,
	})
	clusterbus.Publish(ctx, clusterbus.TopicDomainInvalidate, target.Domain)
	return &v1.DeleteDomainRes{Deleted: true}, nil
}

func currentBaseDomain() string {
	return sysconfig.DefaultDomain()
}

func toAppDomainItem(d *entity.AppDomains, tlsCfg domaintls.Config) v1.AppDomainItem {
	if d == nil {
		return v1.AppDomainItem{}
	}
	crt, ver := "", ""
	if d.CreatedAt != nil && !d.CreatedAt.IsZero() {
		crt = d.CreatedAt.Time.Format(time.RFC3339)
	}
	if d.VerifiedAt != nil && !d.VerifiedAt.IsZero() {
		ver = d.VerifiedAt.Time.Format(time.RFC3339)
	}
	dnsNames := tlsCfg.DNSNames
	if dnsNames == nil {
		dnsNames = []string{}
	}
	return v1.AppDomainItem{
		Id:              d.Id,
		Domain:          d.Domain,
		Url:             domaintls.BuildDomainURL(d.Domain, tlsCfg.EnableHTTPS),
		Enabled:         d.Enabled,
		EnableHttps:     tlsCfg.EnableHTTPS,
		HasTlsCert:      tlsCfg.CertPEM != "" && tlsCfg.KeyPEM != "",
		TlsCertSubject:  tlsCfg.Subject,
		TlsCertNotAfter: tlsCfg.NotAfter,
		TlsCertDnsNames: dnsNames,
		VerifyToken:     d.VerifyToken,
		VerifiedAt:      ver,
		Note:            d.Note,
		CreatedAt:       crt,
	}
}
