package gateway

import (
	"github.com/ayflying/fndeck/server/api/gateway"
	v1 "github.com/ayflying/fndeck/server/api/gateway/v1"
	"github.com/ayflying/fndeck/server/internal/service/gatewaymgr"
)

type ControllerV1 struct {
	svc *gatewaymgr.Service
}

func NewV1() gateway.IGatewayV1 {
	return &ControllerV1{
		svc: gatewaymgr.Default(),
	}
}

func toEdgeGatewayItem(v gatewaymgr.GatewayView) v1.EdgeGatewayItem {
	return v1.EdgeGatewayItem{
		Id:                v.Id,
		GatewayUid:        v.GatewayUid,
		Name:              v.Name,
		Region:            v.Region,
		PublicUrl:         v.PublicUrl,
		AgentWsUrl:        v.AgentWsUrl,
		PeerUrl:           v.PeerUrl,
		Weight:            v.Weight,
		MaxAgents:         v.MaxAgents,
		Status:            v.Status,
		Draining:          v.Draining,
		ConnectedAgents:   v.ConnectedAgents,
		ActiveConns:       v.ActiveConns,
		BlockedIpsCount:   v.BlockedIpsCount,
		Version:           v.Version,
		BuildCommit:       v.BuildCommit,
		RunningImage:      v.RunningImage,
		SelfUpdateCapable: v.SelfUpdateCapable,
		SelfUpdateMethod:  v.SelfUpdateMethod,
		SelfUpdateHint:    v.SelfUpdateHint,
		UpdateAvailable:   v.UpdateAvailable,
		UpdateStatus:      v.UpdateStatus,
		UpdateMessage:     v.UpdateMessage,
		Arch:              v.Arch,
		Metrics:           v.Metrics,
		LastHeartbeatAt:   v.LastHeartbeatAt,
	}
}
