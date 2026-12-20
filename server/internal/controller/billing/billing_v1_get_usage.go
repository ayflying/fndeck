package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func (c *ControllerV1) GetUsage(ctx context.Context, req *v1.GetUsageReq) (res *v1.GetUsageRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	report, err := c.svc.QueryUserUsage(ctx, u.UserId, req.Granularity, req.Days)
	if err != nil {
		return nil, err
	}
	return &v1.GetUsageRes{Report: *report}, nil
}
