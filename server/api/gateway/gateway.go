// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package gateway

import (
	"context"

	"github.com/ayflying/fndeck/server/api/gateway/v1"
)

type IGatewayV1 interface {
	List(ctx context.Context, req *v1.ListReq) (res *v1.ListRes, err error)
	Detail(ctx context.Context, req *v1.DetailReq) (res *v1.DetailRes, err error)
	Create(ctx context.Context, req *v1.CreateReq) (res *v1.CreateRes, err error)
	Update(ctx context.Context, req *v1.UpdateReq) (res *v1.UpdateRes, err error)
	SetDraining(ctx context.Context, req *v1.SetDrainingReq) (res *v1.SetDrainingRes, err error)
	ResetToken(ctx context.Context, req *v1.ResetTokenReq) (res *v1.ResetTokenRes, err error)
	Delete(ctx context.Context, req *v1.DeleteReq) (res *v1.DeleteRes, err error)
	Upgrade(ctx context.Context, req *v1.UpgradeReq) (res *v1.UpgradeRes, err error)
	UpgradeAll(ctx context.Context, req *v1.UpgradeAllReq) (res *v1.UpgradeAllRes, err error)
}
