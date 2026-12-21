package datapool

import (
	"github.com/ayflying/fndeck/server/api/datapool"
	svcDataPool "github.com/ayflying/fndeck/server/internal/service/datapool"
)

type ControllerV1 struct {
	svc *svcDataPool.Service
}

func NewV1() datapool.IDatapoolV1 {
	return &ControllerV1{
		svc: svcDataPool.New(),
	}
}
