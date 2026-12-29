package node

import (
	"context"
	"fmt"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
)

func (c *ControllerV1) DrainNode(ctx context.Context, req *v1.DrainNodeReq) (res *v1.DrainNodeRes, err error) {
	nodeRec, nodeItem, err := c.nodeSvc.SetNodeDraining(ctx, req.Id, req.Draining)
	if err != nil {
		return nil, err
	}

	out := &v1.DrainNodeRes{
		Node:  nodeItem,
		Items: []v1.NodeEvictAppResult{},
	}

	if !req.Draining {
		out.Message = fmt.Sprintf("已取消算力节点「%s」的排空维护状态，恢复正常调度与流量承接", nodeRec.Name)
		return out, nil
	}

	if !req.EvictApps {
		out.Message = fmt.Sprintf("已将算力节点「%s」切换为排空维护（draining），新应用与新发版将自动跳过此节点", nodeRec.Name)
		return out, nil
	}

	evicted, skipped, failed, items, err := c.appSvc.EvictAppsFromNode(ctx, nodeRec, req.TargetNodeId)
	if err != nil {
		return nil, err
	}
	out.EvictedCount = evicted
	out.SkippedCount = skipped
	out.FailedCount = failed
	out.Items = items

	switch {
	case len(items) == 0:
		out.Message = fmt.Sprintf("已将算力节点「%s」设为排空维护；当前无绑定或托管的应用，可直接安全停机维护", nodeRec.Name)
	case failed == 0:
		out.Message = fmt.Sprintf("已排空算力节点「%s」并平滑驱逐 %d 个应用（跳过 %d 个），可安全停机维护", nodeRec.Name, evicted, skipped)
	default:
		out.Message = fmt.Sprintf("已将算力节点「%s」设为排空维护：成功驱逐 %d 个、跳过 %d 个、失败 %d 个（失败应用保留在原位未中断）", nodeRec.Name, evicted, skipped, failed)
	}
	return out, nil
}
