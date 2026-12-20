package alert

import (
	"github.com/ayflying/fndeck/server/api/alert"
	svcAlert "github.com/ayflying/fndeck/server/internal/service/alert"
)

type ControllerV1 struct {
	svc *svcAlert.Service
}

func NewV1() alert.IAlertV1 {
	return &ControllerV1{
		svc: svcAlert.New(),
	}
}
