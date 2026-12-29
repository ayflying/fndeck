package node

import (
	"github.com/ayflying/fndeck/server/api/node"
	svcApp "github.com/ayflying/fndeck/server/internal/service/app"
	svcNode "github.com/ayflying/fndeck/server/internal/service/node"
)

type ControllerV1 struct {
	nodeSvc *svcNode.Service
	appSvc  *svcApp.Service
}

func NewV1() node.INodeV1 {
	return &ControllerV1{
		nodeSvc: svcNode.New(),
		appSvc:  svcApp.New(),
	}
}
