package data

import (
	"context"

	"github.com/ayflying/fndeck/server/api/data/v1"
	"github.com/ayflying/fndeck/server/internal/service/appdata"
)

func (c *ControllerV1) KVList(ctx context.Context, req *v1.KVListReq) (res *v1.KVListRes, err error) {
	appID, err := appdata.MustDataAppID(ctx)
	if err != nil {
		return nil, err
	}
	items, err := c.dataSvc.KVListByApp(ctx, appID, req.Prefix, req.Limit)
	if err != nil {
		return nil, err
	}
	return &v1.KVListRes{Items: items}, nil
}
