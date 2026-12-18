package workspace

import (
	"github.com/ayflying/fndeck/server/api/workspace"
	svcWorkspace "github.com/ayflying/fndeck/server/internal/service/workspace"
)

type ControllerV1 struct {
	wsSvc *svcWorkspace.Service
}

func NewV1() workspace.IWorkspaceV1 {
	return &ControllerV1{
		wsSvc: svcWorkspace.New(),
	}
}
