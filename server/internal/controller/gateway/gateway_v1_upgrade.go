package gateway

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/gateway/v1"
	"github.com/ayflying/fndeck/server/internal/service/autoupdate"
)

func (c *ControllerV1) Upgrade(ctx context.Context, req *v1.UpgradeReq) (res *v1.UpgradeRes, err error) {
	out, err := autoupdate.UpgradeGateway(ctx, req.Id, req.TargetImage, req.ForceRestart)
	if err != nil {
		return nil, err
	}
	return &v1.UpgradeRes{
		Status:      out.Status,
		Method:      out.Method,
		Message:     out.Message,
		TargetImage: out.TargetImage,
	}, nil
}
