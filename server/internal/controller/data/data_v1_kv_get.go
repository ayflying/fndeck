package data

import (
	"context"

	"github.com/ayflying/fndeck/server/api/data/v1"
	"github.com/ayflying/fndeck/server/internal/service/appdata"
)

func (c *ControllerV1) KVGet(ctx context.Context, req *v1.KVGetReq) (res *v1.KVGetRes, err error) {
	appID, err := appdata.MustDataAppID(ctx)
	if err != nil {
		return nil, err
	}
	item, err := c.dataSvc.KVGetByApp(ctx, appID, req.Key)
	if err != nil {
		return nil, err
	}
	return &v1.KVGetRes{Item: *item}, nil
}
