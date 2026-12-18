package token

import (
	"github.com/ayflying/fndeck/server/api/token"
	svcToken "github.com/ayflying/fndeck/server/internal/service/token"
)

type ControllerV1 struct {
	tokenSvc *svcToken.Service
}

func NewV1() token.ITokenV1 {
	return &ControllerV1{
		tokenSvc: svcToken.New(),
	}
}
