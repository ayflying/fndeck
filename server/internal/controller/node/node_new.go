package node

import (
	"github.com/ayflying/fndeck/server/api/node"
	svcNode "github.com/ayflying/fndeck/server/internal/service/node"
)

type ControllerV1 struct {
	nodeSvc *svcNode.Service
}

func NewV1() node.INodeV1 {
	return &ControllerV1{
		nodeSvc: svcNode.New(),
	}
}
