package data

import (
	"context"

	"github.com/ayflying/fndeck/server/api/data/v1"
	"github.com/ayflying/fndeck/server/internal/service/appdata"
)

func (c *ControllerV1) KVPut(ctx context.Context, req *v1.KVPutReq) (res *v1.KVPutRes, err error) {
	appID, err := appdata.MustDataAppID(ctx)
	if err != nil {
		return nil, err
	}
	item, err := c.dataSvc.KVPutWithOptsByApp(ctx, appID, req.Key, req.Value, appdata.KVPutOptions{
		TTLSeconds:      req.TTLSeconds,
		Nx:              req.Nx,
		ExpectedVersion: req.ExpectedVersion,
	})
	if err != nil {
		return nil, err
	}
	return &v1.KVPutRes{Item: *item}, nil
}
