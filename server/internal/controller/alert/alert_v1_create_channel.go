package alert

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/alert/v1"
	svcAlert "github.com/ayflying/fndeck/server/internal/service/alert"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func (c *ControllerV1) CreateChannel(ctx context.Context, req *v1.CreateChannelReq) (res *v1.CreateChannelRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	targetUID := u.UserId
	if req.IsGlobal && u.IsSuperAdmin() {
		targetUID = 0
	}
	ch, err := c.svc.CreateChannel(ctx, svcAlert.SaveChannelInput{
		UserID:          targetUID,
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
	return &v1.CreateChannelRes{Channel: *ch}, nil
}
