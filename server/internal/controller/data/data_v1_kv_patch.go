package data

import (
	"context"

	"github.com/ayflying/fndeck/server/api/data/v1"
	"github.com/ayflying/fndeck/server/internal/service/appdata"
)

func (c *ControllerV1) KVPatch(ctx context.Context, req *v1.KVPatchReq) (res *v1.KVPatchRes, err error) {
	appID, err := appdata.MustDataAppID(ctx)
	if err != nil {
		return nil, err
	}
	item, err := c.dataSvc.KVPatchByApp(ctx, appID, req.Key, appdata.KVPatchOptions{
		Fields:          req.Fields,
		RemoveFields:    req.RemoveFields,
		TTLSeconds:      req.TTLSeconds,
		ExpectedVersion: req.ExpectedVersion,
	})
	if err != nil {
		return nil, err
	}
	return &v1.KVPatchRes{Item: *item}, nil
}
