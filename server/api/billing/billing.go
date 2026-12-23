// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package billing

import (
	"context"

	"github.com/ayflying/fndeck/server/api/billing/v1"
)

type IBillingV1 interface {
	GetAccount(ctx context.Context, req *v1.GetAccountReq) (res *v1.GetAccountRes, err error)
	GetUsage(ctx context.Context, req *v1.GetUsageReq) (res *v1.GetUsageRes, err error)
	ListLedger(ctx context.Context, req *v1.ListLedgerReq) (res *v1.ListLedgerRes, err error)
	ListLimits(ctx context.Context, req *v1.ListLimitsReq) (res *v1.ListLimitsRes, err error)
	SaveLimit(ctx context.Context, req *v1.SaveLimitReq) (res *v1.SaveLimitRes, err error)
	GetPlans(ctx context.Context, req *v1.GetPlansReq) (res *v1.GetPlansRes, err error)
	SubscribeAppPlan(ctx context.Context, req *v1.SubscribeAppPlanReq) (res *v1.SubscribeAppPlanRes, err error)
	UpdateAppSubscription(ctx context.Context, req *v1.UpdateAppSubscriptionReq) (res *v1.UpdateAppSubscriptionRes, err error)
	DowngradeAppSubscription(ctx context.Context, req *v1.DowngradeAppSubscriptionReq) (res *v1.DowngradeAppSubscriptionRes, err error)
	AdminGetConfig(ctx context.Context, req *v1.AdminGetConfigReq) (res *v1.AdminGetConfigRes, err error)
	AdminSaveConfig(ctx context.Context, req *v1.AdminSaveConfigReq) (res *v1.AdminSaveConfigRes, err error)
	AdminOverview(ctx context.Context, req *v1.AdminOverviewReq) (res *v1.AdminOverviewRes, err error)
	AdminListAccounts(ctx context.Context, req *v1.AdminListAccountsReq) (res *v1.AdminListAccountsRes, err error)
	AdminAdjustAccount(ctx context.Context, req *v1.AdminAdjustAccountReq) (res *v1.AdminAdjustAccountRes, err error)
	AdminSettleNow(ctx context.Context, req *v1.AdminSettleNowReq) (res *v1.AdminSettleNowRes, err error)
	AdminListPlans(ctx context.Context, req *v1.AdminListPlansReq) (res *v1.AdminListPlansRes, err error)
	AdminSavePlan(ctx context.Context, req *v1.AdminSavePlanReq) (res *v1.AdminSavePlanRes, err error)
	AdminListAppSubscriptions(ctx context.Context, req *v1.AdminListAppSubscriptionsReq) (res *v1.AdminListAppSubscriptionsRes, err error)
	AdminAssignAppSubscription(ctx context.Context, req *v1.AdminAssignAppSubscriptionReq) (res *v1.AdminAssignAppSubscriptionRes, err error)
}
