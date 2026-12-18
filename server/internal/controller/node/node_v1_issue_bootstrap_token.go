package node

import (
	"context"

	"github.com/ayflying/fndeck/server/api/node/v1"
)

func (c *ControllerV1) IssueBootstrapToken(ctx context.Context, req *v1.IssueBootstrapTokenReq) (res *v1.IssueBootstrapTokenRes, err error) {
	return c.nodeSvc.IssueBootstrapToken(ctx, req)
}
