package billing

import (
	"context"
	"time"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
	"github.com/ayflying/fndeck/server/internal/service/audit"
)

func (c *ControllerV1) AdminSettleNow(ctx context.Context, req *v1.AdminSettleNowReq) (res *v1.AdminSettleNowRes, err error) {
	if _, err = requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	target := time.Now().Truncate(time.Hour)
	if !req.IncludeCurrent {
		target = target.Add(-1 * time.Hour)
	}
	result, err := c.svc.SettleHour(ctx, target)
	if err != nil {
		return nil, err
	}
	audit.Record(ctx, "billing.settle.manual", "billing", result.HourBucket, map[string]any{
		"include_current":  req.IncludeCurrent,
		"settled_apps":     result.SettledApps,
		"settled_users":    result.SettledUsers,
		"total_cost_micro": result.TotalCostMicro,
	})
	return &v1.AdminSettleNowRes{Result: *result}, nil
}
