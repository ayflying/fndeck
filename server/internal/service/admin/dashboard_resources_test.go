package admin

import (
	"context"
	"testing"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/os/gtime"

	v1 "github.com/ayflying/fndeck/server/api/admin/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/resourcehistory"
)

func TestDashboardResourceVisibility(t *testing.T) {
	pools := []*entity.NodePools{
		{Id: 1, Visibility: consts.PoolVisibilityPublic},
		{Id: 2, Visibility: consts.PoolVisibilityWhitelist, AllowedWorkspaces: `[42]`},
		{Id: 3, Visibility: consts.PoolVisibilityAdminOnly},
		{Id: 4, Visibility: consts.PoolVisibilityAdminOnly},
	}
	nodes := []*entity.Nodes{
		{NodeUid: "public", PoolId: 1}, {NodeUid: "private", PoolId: 2}, {NodeUid: "granted", PoolId: 3}, {NodeUid: "denied", PoolId: 4},
	}
	for _, tc := range []struct {
		uid              string
		ws               int64
		visible, history int
		deny             bool
	}{
		{"", 0, 2, 2, false}, {"", 42, 3, 3, false}, {"granted", 42, 3, 1, false}, {"private", 42, 3, 1, false},
		{"private", 43, 2, 0, true}, {"denied", 42, 3, 0, true}, {"missing", 42, 3, 0, true},
	} {
		res := &v1.DashboardRes{}
		ids := visibleDashboardPools(&bizctx.AuthUser{UserId: 1}, tc.ws, map[int64]bool{3: true}, pools, res)
		since, err := collectResources(res, nodes, tc.uid, 0, nil)
		if tc.deny != (gerror.Code(err) == gcode.CodeNotAuthorized) || len(ids) != tc.visible || len(res.Resources) != tc.visible || len(since) != tc.history {
			t.Fatalf("权限不符: %+v, %v %v %v", tc, ids, since, err)
		}
		for _, n := range res.Resources {
			if n.UID == "denied" || (n.UID == "private" && tc.ws != 42) {
				t.Fatalf("快照越权: %+v", n)
			}
		}
		for uid := range since {
			if uid == "denied" || (tc.uid != "" && uid != tc.uid) {
				t.Fatalf("历史越权: %v", since)
			}
		}
	}
}

func TestDashboardCredentialBounds(t *testing.T) {
	for _, user := range []*bizctx.AuthUser{
		{AuthType: consts.AuthTypePAT},
		{AuthType: consts.AuthTypePAT, PATWorkspaceId: 37, PATScopes: []string{consts.ScopeAll}, SystemRole: consts.SystemRoleSuperAdmin},
	} {
		ctx := bizctx.WithAuthUser(context.Background(), user)
		if _, err := (&Service{}).Dashboard(ctx, &v1.DashboardReq{}); gerror.Code(err) != gcode.CodeNotAuthorized {
			t.Fatalf("未拒绝受限凭证: %v", err)
		}
	}
	if err := (&Service{}).dashboardResources(context.Background(), nil, 0, &v1.DashboardReq{ResourceMinutes: 1000000}, nil); gerror.Code(err) != gcode.CodeInvalidParameter {
		t.Fatal("未阻止非法时间窗")
	}
	// 普通用户无法按 UID 查询节点历史，且不传 UID 时返回空节点与池快照
	normalUser := &bizctx.AuthUser{UserId: 2, SystemRole: consts.SystemRoleUser}
	if err := (&Service{}).dashboardResources(context.Background(), normalUser, 0, &v1.DashboardReq{ResourceUID: "node-1"}, &v1.DashboardRes{}); gerror.Code(err) != gcode.CodeNotAuthorized {
		t.Fatalf("普通用户按 UID 查节点历史应被拒绝，实际=%v", err)
	}
	normalRes := &v1.DashboardRes{}
	if err := (&Service{}).dashboardResources(context.Background(), normalUser, 0, &v1.DashboardReq{}, normalRes); err != nil {
		t.Fatalf("普通用户仪表盘资源兜底不应报错: %v", err)
	}
	if len(normalRes.Pools) != 0 || len(normalRes.Resources) != 0 || len(normalRes.ResourceSeries) != 0 {
		t.Fatalf("普通用户仪表盘不应返回节点与池监控数据: %+v", normalRes)
	}
}

func TestDashboardSnapshots(t *testing.T) {
	now := int64(1800000000)
	n := &entity.Nodes{LastHeartbeatAt: gtime.NewFromTimeStamp(now), MetricsJson: `{"cpu_percent":0,"mem_percent":48,"secret":12}`}
	snap := resourceSnapshot(n, "pool", true, now)
	if cpu, ok := snap.Metrics["cpu_percent"]; !ok || cpu != 0 || len(snap.Metrics) != 2 || snap.Metrics["mem_percent"] != 48 {
		t.Fatalf("零值或白名单不符: %+v", snap)
	}
	for _, out := range []v1.DashboardResource{resourceSnapshot(n, "pool", false, now), resourceSnapshot(n, "pool", true, now+61)} {
		if out.Time != now || out.Metrics == nil || len(out.Metrics) != 0 {
			t.Fatalf("离线或过期快照未置空: %+v", out)
		}
	}
}

func TestDashboardResourceSeries(t *testing.T) {
	const now = 1800000000
	history := map[string][]resourcehistory.Point{
		"a": {{Time: now - 60, Metrics: map[string]float64{"cpu_percent": 0, "rx_bps": 10}}, {Time: now, Metrics: map[string]float64{"cpu_percent": 80, "rx_bps": 50}}},
		"b": {{Time: now - 60, Metrics: map[string]float64{"cpu_percent": 40, "rx_bps": 20, "load1": 1}}},
	}
	for minutes, length := range map[int]int{15: 15, 60: 60, 360: 180, 1440: 180} {
		series := aggregateResources(history, minutes, now)
		if len(series) != length || series[length-1].Time != now || series[0].Metrics == nil || len(series[0].Metrics) != 0 {
			t.Errorf("时间窗错误: %d", minutes)
			continue
		}
		if minutes <= 60 {
			if m := series[length-2].Metrics; m["cpu_percent"] != 20 || m["rx_bps"] != 30 || m["load1"] != 1 {
				t.Fatalf("分钟聚合错误: %v", m)
			}
		} else if m := series[length-1].Metrics; m["cpu_percent"] != 50 || m["rx_bps"] != 40 || m["load1"] != 1 {
			t.Fatalf("降采样错误: %v", m)
		}
	}
}
