package alert

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/alert/v1"
	svcAlert "github.com/ayflying/fndeck/server/internal/service/alert"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func (c *ControllerV1) UpdateChannel(ctx context.Context, req *v1.UpdateChannelReq) (res *v1.UpdateChannelRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	ch, err := c.svc.UpdateChannel(ctx, req.Id, u.UserId, u.IsSuperAdmin(), svcAlert.SaveChannelInput{
		Name:            req.Name,
		ChannelType:     req.ChannelType,
		WebhookURL:      req.WebhookUrl,
		Headers:         req.Headers,
		Events:          req.Events,
		LowBalanceMicro: req.LowBalanceMicro,
		CooldownMinutes: req.CooldownMinutes,
		Enabled:         req.Enabled,
	})
	if err != nil {
		return nil, err
	}
	return &v1.UpdateChannelRes{Channel: *ch}, nil
}
