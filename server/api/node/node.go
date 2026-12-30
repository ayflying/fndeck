// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package node

import (
	"context"

	"github.com/ayflying/fndeck/server/api/node/v1"
)

type INodeV1 interface {
	UpsertPool(ctx context.Context, req *v1.UpsertPoolReq) (res *v1.UpsertPoolRes, err error)
	DeletePool(ctx context.Context, req *v1.DeletePoolReq) (res *v1.DeletePoolRes, err error)
	IssueBootstrapToken(ctx context.Context, req *v1.IssueBootstrapTokenReq) (res *v1.IssueBootstrapTokenRes, err error)
	UpdateNode(ctx context.Context, req *v1.UpdateNodeReq) (res *v1.UpdateNodeRes, err error)
	GetBootstrapToken(ctx context.Context, req *v1.GetBootstrapTokenReq) (res *v1.GetBootstrapTokenRes, err error)
	List(ctx context.Context, req *v1.ListReq) (res *v1.ListRes, err error)
	DeleteNode(ctx context.Context, req *v1.DeleteNodeReq) (res *v1.DeleteNodeRes, err error)
	DetailNode(ctx context.Context, req *v1.DetailNodeReq) (res *v1.DetailNodeRes, err error)
	UpgradeNode(ctx context.Context, req *v1.UpgradeNodeReq) (res *v1.UpgradeNodeRes, err error)
	UpgradeAllNodes(ctx context.Context, req *v1.UpgradeAllNodesReq) (res *v1.UpgradeAllNodesRes, err error)
	GetAutoUpdateConfig(ctx context.Context, req *v1.GetAutoUpdateConfigReq) (res *v1.GetAutoUpdateConfigRes, err error)
	GetHubDetail(ctx context.Context, req *v1.GetHubDetailReq) (res *v1.GetHubDetailRes, err error)
	UpdateHub(ctx context.Context, req *v1.UpdateHubReq) (res *v1.UpdateHubRes, err error)
	DrainHub(ctx context.Context, req *v1.DrainHubReq) (res *v1.DrainHubRes, err error)
	DeleteHub(ctx context.Context, req *v1.DeleteHubReq) (res *v1.DeleteHubRes, err error)
	SaveAutoUpdateConfig(ctx context.Context, req *v1.SaveAutoUpdateConfigReq) (res *v1.SaveAutoUpdateConfigRes, err error)
	DrainNode(ctx context.Context, req *v1.DrainNodeReq) (res *v1.DrainNodeRes, err error)
	IssueHubJoinToken(ctx context.Context, req *v1.IssueHubJoinTokenReq) (res *v1.IssueHubJoinTokenRes, err error)
}
