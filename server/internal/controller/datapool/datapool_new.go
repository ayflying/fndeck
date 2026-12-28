package datapool

import (
	"github.com/ayflying/fndeck/server/api/datapool"
	svcApp "github.com/ayflying/fndeck/server/internal/service/app"
	svcDataPool "github.com/ayflying/fndeck/server/internal/service/datapool"
)

type ControllerV1 struct {
	svc    *svcDataPool.Service
	appSvc *svcApp.Service
}

func NewV1() datapool.IDatapoolV1 {
	return &ControllerV1{
		svc:    svcDataPool.New(),
		appSvc: svcApp.New(),
	}
}
