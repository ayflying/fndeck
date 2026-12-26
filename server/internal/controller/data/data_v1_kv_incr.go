package data

import (
	"context"

	"github.com/ayflying/fndeck/server/api/data/v1"
	"github.com/ayflying/fndeck/server/internal/service/appdata"
)

func (c *ControllerV1) KVIncr(ctx context.Context, req *v1.KVIncrReq) (res *v1.KVIncrRes, err error) {
	appID, err := appdata.MustDataAppID(ctx)
	if err != nil {
		return nil, err
	}
	item, val, err := c.dataSvc.KVIncrByApp(ctx, appID, req.Key, appdata.KVIncrOptions{
		Delta:      req.Delta,
		TTLSeconds: req.TTLSeconds,
	})
	if err != nil {
		return nil, err
	}
	return &v1.KVIncrRes{Item: *item, Value: val}, nil
}
