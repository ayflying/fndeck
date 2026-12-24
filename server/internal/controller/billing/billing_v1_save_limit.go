package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
	svcBilling "github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func (c *ControllerV1) SaveLimit(ctx context.Context, req *v1.SaveLimitReq) (res *v1.SaveLimitRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	item, err := c.svc.SaveLimit(ctx, u.UserId, svcBilling.SaveLimitInput{
		AppID:                        req.AppId,
		MaxDailyVCPUSec:              req.MaxDailyVcpuSec,
		MaxDailyGBs:                  req.MaxDailyGbs,
		MaxDailyInvocations:          req.MaxDailyInvocations,
		MaxDailyEgressMB:             req.MaxDailyEgressMb,
		MaxDailyRU:                   req.MaxDailyRu,
		MaxDailyWU:                   req.MaxDailyWu,
		MaxStorageMB:                 req.MaxStorageMb,
		MaxMonthlyVCPUSec:            req.MaxMonthlyVcpuSec,
		MaxMonthlyGBs:                req.MaxMonthlyGbs,
		MaxMonthlyInvocations:        req.MaxMonthlyInvocations,
		MaxMonthlyFnEgressMB:         req.MaxMonthlyFnEgressMb,
		MaxDBStorageMB:               req.MaxDbStorageMb,
		MaxDBCollections:             req.MaxDbCollections,
		MaxDBIndexes:                 req.MaxDbIndexes,
		MaxCloudStorageMB:            req.MaxCloudStorageMb,
		MaxMonthlyStorageDownloadOps: req.MaxMonthlyStorageDownloadOps,
		MaxMonthlyStorageUploadOps:   req.MaxMonthlyStorageUploadOps,
		MaxMonthlyStorageEgressMB:    req.MaxMonthlyStorageEgressMb,
		MaxStaticStorageMB:           req.MaxStaticStorageMb,
		MaxMonthlyStaticEgressMB:     req.MaxMonthlyStaticEgressMb,
		Enabled:                      req.Enabled,
	})
	if err != nil {
		return nil, err
	}
	return &v1.SaveLimitRes{Limit: *item}, nil
}
