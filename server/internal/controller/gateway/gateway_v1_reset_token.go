package gateway

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/gateway/v1"
)

func (c *ControllerV1) ResetToken(ctx context.Context, req *v1.ResetTokenReq) (res *v1.ResetTokenRes, err error) {
	uid, token, err := c.svc.RegenerateToken(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	return &v1.ResetTokenRes{
		GatewayUid:   uid,
		GatewayToken: token,
		ConnectPath:  "/gateway/connect",
	}, nil
}
