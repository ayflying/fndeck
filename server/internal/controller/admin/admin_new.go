package admin

import (
	"github.com/ayflying/fndeck/server/api/admin"
	svcAdmin "github.com/ayflying/fndeck/server/internal/service/admin"
)

type ControllerV1 struct {
	svc *svcAdmin.Service
}

func NewV1() admin.IAdminV1 {
	return &ControllerV1{
		svc: svcAdmin.New(),
	}
}
