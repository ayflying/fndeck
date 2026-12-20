package alert

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/alert/v1"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func (c *ControllerV1) ListChannels(ctx context.Context, req *v1.ListChannelsReq) (res *v1.ListChannelsRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	items, err := c.svc.ListChannels(ctx, u.UserId, u.IsSuperAdmin())
	if err != nil {
		return nil, err
	}
	return &v1.ListChannelsRes{Items: items}, nil
}
