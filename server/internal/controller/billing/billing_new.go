package billing

import (
	"context"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/api/billing"
	svcBilling "github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/sysconfig"
)

// ControllerV1 承接个人计费中心与平台超管计费管理 REST API。
type ControllerV1 struct {
	svc    *svcBilling.Service
	cfgSvc *sysconfig.Service
}

func NewV1() billing.IBillingV1 {
	return &ControllerV1{
		svc:    svcBilling.New(),
		cfgSvc: sysconfig.New(),
	}
}

func requireSuperAdmin(ctx context.Context) (*bizctx.AuthUser, error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if !u.IsSuperAdmin() {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可执行此计费管理操作")
	}
	return u, nil
}
