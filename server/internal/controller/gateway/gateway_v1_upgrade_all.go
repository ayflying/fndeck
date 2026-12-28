package gateway

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/gateway/v1"
	"github.com/ayflying/fndeck/server/internal/service/autoupdate"
)

func (c *ControllerV1) UpgradeAll(ctx context.Context, req *v1.UpgradeAllReq) (res *v1.UpgradeAllRes, err error) {
	out, err := autoupdate.UpgradeAllGateways(ctx, req.ForceRestart)
	if err != nil {
		return nil, err
	}
	return &v1.UpgradeAllRes{
		Started:     out.Started,
		Total:       out.Total,
		GatewayUids: out.UIDs,
		Skipped:     out.Skipped,
		Message:     out.Message,
	}, nil
}
