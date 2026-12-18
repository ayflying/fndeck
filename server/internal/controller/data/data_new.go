package data

import (
	"github.com/ayflying/fndeck/server/api/data"
	"github.com/ayflying/fndeck/server/internal/service/appdata"
)

type ControllerV1 struct {
	dataSvc *appdata.Service
}

func NewV1() data.IDataV1 {
	return &ControllerV1{
		dataSvc: appdata.New(),
	}
}
