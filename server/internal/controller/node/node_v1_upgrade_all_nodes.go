package node

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
	"github.com/ayflying/fndeck/server/internal/service/autoupdate"
)

func (c *ControllerV1) UpgradeAllNodes(ctx context.Context, req *v1.UpgradeAllNodesReq) (res *v1.UpgradeAllNodesRes, err error) {
	out, err := autoupdate.UpgradeAllNodes(ctx, req.ForceRestart)
	if err != nil {
		return nil, err
	}
	return &v1.UpgradeAllNodesRes{
		Started:  out.Started,
		Total:    out.Total,
		NodeUids: out.UIDs,
		Skipped:  out.Skipped,
		Message:  out.Message,
	}, nil
}
