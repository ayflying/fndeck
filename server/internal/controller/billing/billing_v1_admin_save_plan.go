package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
	svcBilling "github.com/ayflying/fndeck/server/internal/service/billing"
)

func (c *ControllerV1) AdminSavePlan(ctx context.Context, req *v1.AdminSavePlanReq) (res *v1.AdminSavePlanRes, err error) {
	u, err := requireSuperAdmin(ctx)
	if err != nil {
		return nil, err
	}
	plan, err := c.svc.AdminSavePlan(ctx, u.UserId, svcBilling.SavePlanInput{
		Id:              req.Id,
		Code:            req.Code,
		Name:            req.Name,
		Description:     req.Description,
		PriceMonthMicro: req.PriceMonthMicro,
		SortOrder:       req.SortOrder,
		IsPublic:        req.IsPublic,
		IsEnabled:       req.IsEnabled,
		PlanQuota: svcBilling.PlanQuota{
			QuotaMonthlyVCPUSec:            req.QuotaMonthlyVcpuSec,
			QuotaMonthlyGBs:                req.QuotaMonthlyGbs,
			QuotaMonthlyInvocations:        req.QuotaMonthlyInvocations,
			QuotaMonthlyFnEgressMB:         req.QuotaMonthlyFnEgressMb,
			QuotaDBStorageMB:               req.QuotaDbStorageMb,
			QuotaDailyRU:                   req.QuotaDailyRu,
			QuotaDailyWU:                   req.QuotaDailyWu,
			QuotaDBCollections:             req.QuotaDbCollections,
			QuotaDBIndexes:                 req.QuotaDbIndexes,
			QuotaCloudStorageMB:            req.QuotaCloudStorageMb,
			QuotaMonthlyStorageDownloadOps: req.QuotaMonthlyStorageDownloadOps,
			QuotaMonthlyStorageUploadOps:   req.QuotaMonthlyStorageUploadOps,
			QuotaMonthlyStorageEgressMB:    req.QuotaMonthlyStorageEgressMb,
			QuotaStaticStorageMB:           req.QuotaStaticStorageMb,
			QuotaMonthlyStaticEgressMB:     req.QuotaMonthlyStaticEgressMb,
			AllowPGDirect:                  req.AllowPgDirect,
		},
	})
	if err != nil {
		return nil, err
	}
	return &v1.AdminSavePlanRes{Plan: *plan}, nil
}
