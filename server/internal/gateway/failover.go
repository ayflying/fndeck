package gateway

import (
	"context"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/model/entity"
)

// AppReconciler 定义网关按需触发应用自愈与同池故障转移的薄接口，避免 gateway 与 service/app 循环依赖。
type AppReconciler interface {
	EnsureAppReady(ctx context.Context, ws *entity.Workspaces, appRec *entity.Apps, preferFailover bool) (*entity.Nodes, error)
}

// SetReconciler 注入应用对账与自动故障转移服务。
func (g *Gateway) SetReconciler(r AppReconciler) {
	g.reconciler = r
}

// tryFailoverOnOffline 在目标节点离线时尝试触发同池自动故障转移（受宽限期与 singleflight 保护）。
func (g *Gateway) tryFailoverOnOffline(ctx context.Context, ws *entity.Workspaces, appRec *entity.Apps) (*entity.Nodes, error) {
	if g.reconciler == nil || appRec == nil || appRec.ActiveReleaseId <= 0 {
		return nil, nil
	}
	return g.reconciler.EnsureAppReady(ctx, ws, appRec, true)
}

// ensureDockerNodeHosted 在目标 Docker 节点刚断电重启上线、内存尚未托管该应用时触发首包自动重下发自愈。
func (g *Gateway) ensureDockerNodeHosted(ctx context.Context, ws *entity.Workspaces, appRec *entity.Apps, targetNode *entity.Nodes) error {
	if g.reconciler == nil || targetNode == nil || appRec == nil || appRec.ActiveReleaseId <= 0 {
		return nil
	}
	if targetNode.DriverType != consts.DriverDocker {
		return nil
	}
	if g.hub.IsAppHostedOnNode(targetNode.NodeUid, appRec.Id) {
		return nil
	}
	_, err := g.reconciler.EnsureAppReady(ctx, ws, appRec, false)
	return err
}
