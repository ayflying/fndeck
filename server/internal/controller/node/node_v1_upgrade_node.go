package node

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
	"github.com/ayflying/fndeck/server/internal/service/autoupdate"
)

func (c *ControllerV1) UpgradeNode(ctx context.Context, req *v1.UpgradeNodeReq) (res *v1.UpgradeNodeRes, err error) {
	out, err := autoupdate.UpgradeNode(ctx, req.Id, req.TargetImage, req.ForceRestart)
	if err != nil {
		return nil, err
	}
	return &v1.UpgradeNodeRes{
		Status:      out.Status,
		Method:      out.Method,
		Message:     out.Message,
		TargetImage: out.TargetImage,
	}, nil
}
