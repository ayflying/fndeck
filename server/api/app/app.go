// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package app

import (
	"context"

	"github.com/ayflying/fndeck/server/api/app/v1"
)

type IAppV1 interface {
	Create(ctx context.Context, req *v1.CreateReq) (res *v1.CreateRes, err error)
	List(ctx context.Context, req *v1.ListReq) (res *v1.ListRes, err error)
	Detail(ctx context.Context, req *v1.DetailReq) (res *v1.DetailRes, err error)
	Update(ctx context.Context, req *v1.UpdateReq) (res *v1.UpdateRes, err error)
	Delete(ctx context.Context, req *v1.DeleteReq) (res *v1.DeleteRes, err error)
	DeployCode(ctx context.Context, req *v1.DeployCodeReq) (res *v1.DeployCodeRes, err error)
	DeployImage(ctx context.Context, req *v1.DeployImageReq) (res *v1.DeployImageRes, err error)
	Rollback(ctx context.Context, req *v1.RollbackReq) (res *v1.RollbackRes, err error)
	SetEnv(ctx context.Context, req *v1.SetEnvReq) (res *v1.SetEnvRes, err error)
	Logs(ctx context.Context, req *v1.LogsReq) (res *v1.LogsRes, err error)
	AppKVList(ctx context.Context, req *v1.AppKVListReq) (res *v1.AppKVListRes, err error)
	AppKVPut(ctx context.Context, req *v1.AppKVPutReq) (res *v1.AppKVPutRes, err error)
	AppKVDelete(ctx context.Context, req *v1.AppKVDeleteReq) (res *v1.AppKVDeleteRes, err error)
	AppSQLQuery(ctx context.Context, req *v1.AppSQLQueryReq) (res *v1.AppSQLQueryRes, err error)
}
