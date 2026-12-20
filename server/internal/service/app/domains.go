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
	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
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

// ListDomains 列出指定应用绑定的全部自定义独立域名。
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
	items := make([]v1.AppDomainItem, 0, len(list))
	for _, d := range list {
		items = append(items, toAppDomainItem(d))
	}
	return &v1.ListDomainsRes{Items: items}, nil
}

// CreateDomain 为应用绑定新的自定义独立域名（全局未删除唯一）。
func (s *Service) CreateDomain(ctx context.Context, req *v1.CreateDomainReq) (*v1.CreateDomainRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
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

	var created *entity.AppDomains
	_ = dao.AppDomains.Ctx(ctx).Where(do.AppDomains{Id: id}).Scan(&created)

	audit.Record(ctx, "domain.bind", "domain", ws.Slug+"/"+appRec.Slug, map[string]any{
		"domain_id": id,
		"domain":    domain,
	})
	clusterbus.Publish(ctx, clusterbus.TopicDomainInvalidate, domain)
	return &v1.CreateDomainRes{Domain: toAppDomainItem(created)}, nil
}

// UpdateDomain 启停或更新自定义域名备注。
func (s *Service) UpdateDomain(ctx context.Context, req *v1.UpdateDomainReq) (*v1.UpdateDomainRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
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

	var refreshed *entity.AppDomains
	_ = dao.AppDomains.Ctx(ctx).Where(do.AppDomains{Id: target.Id}).Scan(&refreshed)

	audit.Record(ctx, "domain.update", "domain", ws.Slug+"/"+appRec.Slug, map[string]any{
		"domain_id": target.Id,
		"domain":    target.Domain,
		"enabled":   refreshed.Enabled,
	})
	clusterbus.Publish(ctx, clusterbus.TopicDomainInvalidate, target.Domain)
	return &v1.UpdateDomainRes{Domain: toAppDomainItem(refreshed)}, nil
}

// DeleteDomain 解绑并软删除自定义域名。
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
	audit.Record(ctx, "domain.delete", "domain", ws.Slug+"/"+appRec.Slug, map[string]any{
		"domain_id": target.Id,
		"domain":    target.Domain,
	})
	clusterbus.Publish(ctx, clusterbus.TopicDomainInvalidate, target.Domain)
	return &v1.DeleteDomainRes{Deleted: true}, nil
}

func currentBaseDomain() string {
	urlStr := BuildAppURL("w", "a")
	// 从 scheme://a.w.<base> 提取 base
	parts := strings.SplitN(urlStr, "a.w.", 2)
	if len(parts) == 2 {
		return parts[1]
	}
	return "fn.local.test"
}

func toAppDomainItem(d *entity.AppDomains) v1.AppDomainItem {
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
	return v1.AppDomainItem{
		Id:          d.Id,
		Domain:      d.Domain,
		Enabled:     d.Enabled,
		VerifyToken: d.VerifyToken,
		VerifiedAt:  ver,
		Note:        d.Note,
		CreatedAt:   crt,
	}
}
