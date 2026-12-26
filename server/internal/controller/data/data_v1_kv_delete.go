package data

import (
	"context"

	"github.com/ayflying/fndeck/server/api/data/v1"
	"github.com/ayflying/fndeck/server/internal/service/appdata"
)

func (c *ControllerV1) KVDelete(ctx context.Context, req *v1.KVDeleteReq) (res *v1.KVDeleteRes, err error) {
	appID, err := appdata.MustDataAppID(ctx)
	if err != nil {
		return nil, err
	}
	deleted, err := c.dataSvc.KVDeleteWithOptsByApp(ctx, appID, req.Key, appdata.KVDeleteOptions{
		ExpectedVersion: req.ExpectedVersion,
	})
	if err != nil {
		return nil, err
	}
	return &v1.KVDeleteRes{Deleted: deleted}, nil
}
