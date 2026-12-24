package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
	"github.com/ayflying/fndeck/server/internal/service/audit"
)

func (c *ControllerV1) AdminSaveConfig(ctx context.Context, req *v1.AdminSaveConfigReq) (res *v1.AdminSaveConfigRes, err error) {
	u, err := requireSuperAdmin(ctx)
	if err != nil {
		return nil, err
	}
	saved, err := c.cfgSvc.SaveBillingConfig(ctx, u.UserId, req.Config)
	if err != nil {
		return nil, err
	}
	audit.Record(ctx, "billing.config.save", "settings", "billing", map[string]any{
		"enabled":                saved.Enabled,
		"enforce_mode":           saved.EnforceMode,
		"min_hourly_gbs":              saved.MinHourlyGBs,
		"fn_vcpu_sec_price_yuan":      saved.FnVCPUSecPriceYuan,
		"fn_idle_vcpu_sec_price_yuan": saved.FnIdleVCPUSecPriceYuan,
		"fn_gbs_price_yuan":           saved.FnGBsPriceYuan,
		"fn_idle_gbs_price_yuan":      saved.FnIdleGBsPriceYuan,
		"fn_invoc_price_per_10k": saved.FnInvocPricePer10kYuan,
		"fn_egress_price_per_gb": saved.FnEgressPricePerGBYuan,
		"db_storage_price_gb_d":  saved.DBStoragePriceGBDay,
		"db_ru_price_per_10k":    saved.DBRUPricePer10kYuan,
		"db_wu_price_per_10k":    saved.DBWUPricePer10kYuan,
	})
	return &v1.AdminSaveConfigRes{Config: saved}, nil
}
