package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func (c *ControllerV1) ListLedger(ctx context.Context, req *v1.ListLedgerReq) (res *v1.ListLedgerRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	items, total, err := c.svc.ListLedger(ctx, u.UserId, req.Limit, req.Offset)
	if err != nil {
		return nil, err
	}
	return &v1.ListLedgerRes{Total: total, Items: items}, nil
}
