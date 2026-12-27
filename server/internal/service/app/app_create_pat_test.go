package app

import (
	"testing"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/model/entity"
)

func TestValidateCreatePlanForPAT(t *testing.T) {
	freePlan := &entity.BillingPlans{Id: 1, Code: "free", PriceMonthMicro: 0, IsEnabled: true, IsPublic: true}
	paidPlan := &entity.BillingPlans{Id: 2, Code: "pro", PriceMonthMicro: 29_000_000, IsEnabled: true, IsPublic: true}

	if err := validateCreatePlanForPAT(freePlan, false); err != nil {
		t.Fatalf("免费套餐且关闭超额按量应允许通过 PAT 创建，实际 err=%v", err)
	}
	if err := validateCreatePlanForPAT(freePlan, true); err == nil {
		t.Fatalf("PAT 创建应用开启超额按量计费时必须拒绝")
	}
	if err := validateCreatePlanForPAT(paidPlan, false); err == nil {
		t.Fatalf("PAT 创建付费套餐应用时必须拒绝")
	}
	if err := validateCreatePlanForPAT(nil, false); err == nil {
		t.Fatalf("未解析到有效套餐时必须拒绝")
	}
}

func TestValidateCreateBaseParams(t *testing.T) {
	if err := validateCreateBaseParams("score-board", consts.AppModeCode, consts.RuntimeBun, consts.AppAuthPublic); err != nil {
		t.Fatalf("合法 code 参数应通过，实际 err=%v", err)
	}
	if err := validateCreateBaseParams("my-img-01", consts.AppModeImage, "", consts.AppAuthToken); err != nil {
		t.Fatalf("合法 image 参数应通过，实际 err=%v", err)
	}
	if err := validateCreateBaseParams("a", consts.AppModeCode, consts.RuntimeNode, ""); err == nil {
		t.Fatalf("过短 slug 应被拦截")
	}
	if err := validateCreateBaseParams("-bad", consts.AppModeCode, consts.RuntimeNode, ""); err == nil {
		t.Fatalf("非法首字符 slug 应被拦截")
	}
	if err := validateCreateBaseParams("ok-app", consts.AppModeCode, "ruby", ""); err == nil {
		t.Fatalf("不支持的 runtime 应被拦截")
	}
	if err := validateCreateBaseParams("ok-app", "unknown", "", ""); err == nil {
		t.Fatalf("不支持的 mode 应被拦截")
	}
	if err := validateCreateBaseParams("ok-app", consts.AppModeCode, consts.RuntimePython, "basic"); err == nil {
		t.Fatalf("不支持的 auth_mode 应被拦截")
	}
}
