package auth

import (
	"github.com/ayflying/fndeck/server/api/auth"
	svcAuth "github.com/ayflying/fndeck/server/internal/service/auth"
)

type ControllerV1 struct {
	authSvc *svcAuth.Service
}

func NewV1() auth.IAuthV1 {
	return &ControllerV1{
		authSvc: svcAuth.New(),
	}
}
