package alert

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/alert/v1"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func (c *ControllerV1) TestChannel(ctx context.Context, req *v1.TestChannelReq) (res *v1.TestChannelRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	r, err := c.svc.TestChannel(ctx, req.Id, u.UserId, u.IsSuperAdmin())
	if err != nil {
		return nil, err
	}
	return &v1.TestChannelRes{Result: *r}, nil
}
