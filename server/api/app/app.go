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
	DetailById(ctx context.Context, req *v1.DetailByIdReq) (res *v1.DetailByIdRes, err error)
	UsageOverview(ctx context.Context, req *v1.UsageOverviewReq) (res *v1.UsageOverviewRes, err error)
	Update(ctx context.Context, req *v1.UpdateReq) (res *v1.UpdateRes, err error)
	Delete(ctx context.Context, req *v1.DeleteReq) (res *v1.DeleteRes, err error)
	DeployCode(ctx context.Context, req *v1.DeployCodeReq) (res *v1.DeployCodeRes, err error)
	DeployImage(ctx context.Context, req *v1.DeployImageReq) (res *v1.DeployImageRes, err error)
	ReleaseFiles(ctx context.Context, req *v1.ReleaseFilesReq) (res *v1.ReleaseFilesRes, err error)
	Rollback(ctx context.Context, req *v1.RollbackReq) (res *v1.RollbackRes, err error)
	SetEnv(ctx context.Context, req *v1.SetEnvReq) (res *v1.SetEnvRes, err error)
	Logs(ctx context.Context, req *v1.LogsReq) (res *v1.LogsRes, err error)
	AccessStats(ctx context.Context, req *v1.AccessStatsReq) (res *v1.AccessStatsRes, err error)
	AccessLogs(ctx context.Context, req *v1.AccessLogsReq) (res *v1.AccessLogsRes, err error)
	AppKVList(ctx context.Context, req *v1.AppKVListReq) (res *v1.AppKVListRes, err error)
	AppKVPut(ctx context.Context, req *v1.AppKVPutReq) (res *v1.AppKVPutRes, err error)
	AppKVDelete(ctx context.Context, req *v1.AppKVDeleteReq) (res *v1.AppKVDeleteRes, err error)
	AppSQLQuery(ctx context.Context, req *v1.AppSQLQueryReq) (res *v1.AppSQLQueryRes, err error)
	ListDomains(ctx context.Context, req *v1.ListDomainsReq) (res *v1.ListDomainsRes, err error)
	CreateDomain(ctx context.Context, req *v1.CreateDomainReq) (res *v1.CreateDomainRes, err error)
	UpdateDomain(ctx context.Context, req *v1.UpdateDomainReq) (res *v1.UpdateDomainRes, err error)
	DeleteDomain(ctx context.Context, req *v1.DeleteDomainReq) (res *v1.DeleteDomainRes, err error)
	ListCrons(ctx context.Context, req *v1.ListCronsReq) (res *v1.ListCronsRes, err error)
	CreateCron(ctx context.Context, req *v1.CreateCronReq) (res *v1.CreateCronRes, err error)
	UpdateCron(ctx context.Context, req *v1.UpdateCronReq) (res *v1.UpdateCronRes, err error)
	DeleteCron(ctx context.Context, req *v1.DeleteCronReq) (res *v1.DeleteCronRes, err error)
	RunCron(ctx context.Context, req *v1.RunCronReq) (res *v1.RunCronRes, err error)
	Migrate(ctx context.Context, req *v1.MigrateReq) (res *v1.MigrateRes, err error)
	ListMigrations(ctx context.Context, req *v1.ListMigrationsReq) (res *v1.ListMigrationsRes, err error)
	ListEndpoints(ctx context.Context, req *v1.ListEndpointsReq) (res *v1.ListEndpointsRes, err error)
	CreatePort(ctx context.Context, req *v1.CreatePortReq) (res *v1.CreatePortRes, err error)
	DeletePort(ctx context.Context, req *v1.DeletePortReq) (res *v1.DeletePortRes, err error)
	ListMembers(ctx context.Context, req *v1.ListMembersReq) (res *v1.ListMembersRes, err error)
	UpsertMember(ctx context.Context, req *v1.UpsertMemberReq) (res *v1.UpsertMemberRes, err error)
	RemoveMember(ctx context.Context, req *v1.RemoveMemberReq) (res *v1.RemoveMemberRes, err error)
}
