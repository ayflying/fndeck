package billing

import (
	"testing"

	"github.com/ayflying/fndeck/server/internal/model/entity"
)

func TestCountFreeAppsFromSnapshots(t *testing.T) {
	apps := []*entity.Apps{
		{Id: 1}, // 免费版
		{Id: 2}, // 收费版 Pro
		{Id: 3}, // 收费版 Basic
		{Id: 4}, // 无订阅记录（兜底按免费版）
	}
	subs := []*entity.AppSubscriptions{
		{AppId: 1, PlanId: 10, PlanCode: "free"},
		{AppId: 2, PlanId: 20, PlanCode: "pro"},
		{AppId: 3, PlanId: 30, PlanCode: "basic"},
	}
	prices := map[int64]int64{
		10: 0,
		20: 99_000_000,
		30: 19_000_000,
	}

	// 新建场景（excludeAppID=0）：仅统计 app1 与 app4，收费版 app2/app3 不计入
	if got := countFreeAppsFromSnapshots(apps, subs, prices, 0); got != 2 {
		t.Fatalf("期望免费应用数为 2，实际 %d", got)
	}

	// 排除免费版 app1 时仅剩 app4（1 个）
	if got := countFreeAppsFromSnapshots(apps, subs, prices, 1); got != 1 {
		t.Fatalf("排除 app1 后期望免费应用数为 1，实际 %d", got)
	}

	// 排除收费版 app2（打算降级为免费版时）：其余免费应用仍为 2 个
	if got := countFreeAppsFromSnapshots(apps, subs, prices, 2); got != 2 {
		t.Fatalf("排除收费版 app2 后期望免费应用数为 2，实际 %d", got)
	}
}
