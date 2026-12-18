package app

import (
	"github.com/ayflying/fndeck/server/api/app"
	svcApp "github.com/ayflying/fndeck/server/internal/service/app"
)

type ControllerV1 struct {
	appSvc *svcApp.Service
}

func NewV1() app.IAppV1 {
	return &ControllerV1{
		appSvc: svcApp.New(),
	}
}
