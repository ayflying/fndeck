// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package alert

import (
	"context"

	"github.com/ayflying/fndeck/server/api/alert/v1"
)

type IAlertV1 interface {
	ListChannels(ctx context.Context, req *v1.ListChannelsReq) (res *v1.ListChannelsRes, err error)
	CreateChannel(ctx context.Context, req *v1.CreateChannelReq) (res *v1.CreateChannelRes, err error)
	UpdateChannel(ctx context.Context, req *v1.UpdateChannelReq) (res *v1.UpdateChannelRes, err error)
	DeleteChannel(ctx context.Context, req *v1.DeleteChannelReq) (res *v1.DeleteChannelRes, err error)
	TestChannel(ctx context.Context, req *v1.TestChannelReq) (res *v1.TestChannelRes, err error)
	ListEvents(ctx context.Context, req *v1.ListEventsReq) (res *v1.ListEventsRes, err error)
}
