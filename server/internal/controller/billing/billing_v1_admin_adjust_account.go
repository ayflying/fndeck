package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
	svcBilling "github.com/ayflying/fndeck/server/internal/service/billing"
)

func (c *ControllerV1) AdminAdjustAccount(ctx context.Context, req *v1.AdminAdjustAccountReq) (res *v1.AdminAdjustAccountRes, err error) {
	u, err := requireSuperAdmin(ctx)
	if err != nil {
		return nil, err
	}
	acct, err := c.svc.AdminAdjustAccount(ctx, req.UserId, svcBilling.AdjustInput{
		EntryType:        req.EntryType,
		AmountMicro:      req.AmountMicro,
		Status:           req.Status,
		Remark:           req.Remark,
		OperatorUserID:   u.UserId,
		OperatorUsername: u.Username,
	})
	if err != nil {
		return nil, err
	}
	return &v1.AdminAdjustAccountRes{Account: *acct}, nil
}
