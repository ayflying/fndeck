package alert

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/alert/v1"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func (c *ControllerV1) ListEvents(ctx context.Context, req *v1.ListEventsReq) (res *v1.ListEventsRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	items, total, err := c.svc.ListEvents(ctx, u.UserId, u.IsSuperAdmin(), req.Limit, req.Offset)
	if err != nil {
		return nil, err
	}
	return &v1.ListEventsRes{Total: total, Items: items}, nil
}
