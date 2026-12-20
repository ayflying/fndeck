package alert

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/alert/v1"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func (c *ControllerV1) DeleteChannel(ctx context.Context, req *v1.DeleteChannelReq) (res *v1.DeleteChannelRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if err = c.svc.DeleteChannel(ctx, req.Id, u.UserId, u.IsSuperAdmin()); err != nil {
		return nil, err
	}
	return &v1.DeleteChannelRes{Deleted: true}, nil
}
