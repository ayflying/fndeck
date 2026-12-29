package tunnel

import "testing"

func TestNormalizeAndMatchPortRoutes(t *testing.T) {
	routes, err := NormalizePortRoutes([]PortRoute{
		{Path: "/api/", Port: 8081},
		{Path: "/api/v2", Port: 8082},
		{Path: "/ws", Port: 9000},
		{Path: "/", Port: 3000},
	})
	if err != nil {
		t.Fatalf("NormalizePortRoutes failed: %v", err)
	}
	if len(routes) != 4 {
		t.Fatalf("expected 4 routes, got %d", len(routes))
	}
	// 最长前缀排在最前
	if routes[0].Path != "/api/v2" || routes[0].Port != 8082 {
		t.Fatalf("expected longest prefix /api/v2 first, got %+v", routes[0])
	}
	if routes[1].Path != "/api" || routes[1].Port != 8081 {
		t.Fatalf("expected normalized /api second, got %+v", routes[1])
	}

	cases := []struct {
		reqPath  string
		wantPort int
		wantHit  bool
	}{
		{"/api/v2/users", 8082, true},
		{"/api/v2", 8082, true},
		{"/api/v1/items", 8081, true},
		{"/api", 8081, true},
		{"/apiv2", 3000, true}, // 边界校验：/api 不能误匹配 /apiv2，应落入 /
		{"/ws/room/1", 9000, true},
		{"/dashboard", 3000, true},
	}
	for _, tc := range cases {
		got, ok := MatchPortRoute(routes, tc.reqPath)
		if ok != tc.wantHit || got != tc.wantPort {
			t.Fatalf("MatchPortRoute(%q) = (%d, %v), want (%d, %v)", tc.reqPath, got, ok, tc.wantPort, tc.wantHit)
		}
	}

	// SPA 兜底放行判断：非根前缀返回 true，根路径 / 不拦截 SPA 兜底
	if !MatchesCustomPortRoutePrefix(routes, "/ws/chat") {
		t.Fatal("expected /ws/chat to match custom non-root port route prefix")
	}
	if MatchesCustomPortRoutePrefix(routes, "/dashboard") {
		t.Fatal("root route / must not block SPA fallback for normal frontend paths")
	}

	// 端口汇总：主端口位于首位，其余去重升序
	ports := CollectUniqueContainerPorts(8080, routes)
	wantPorts := []int{8080, 3000, 8081, 8082, 9000}
	if len(ports) != len(wantPorts) {
		t.Fatalf("CollectUniqueContainerPorts = %v, want %v", ports, wantPorts)
	}
	for i := range wantPorts {
		if ports[i] != wantPorts[i] {
			t.Fatalf("CollectUniqueContainerPorts[%d] = %d, want %d", i, ports[i], wantPorts[i])
		}
	}
}

func TestNormalizePortRoutesValidation(t *testing.T) {
	badCases := [][]PortRoute{
		{{Path: "api", Port: 8080}},                 // 缺少前导 /
		{{Path: "/../etc", Port: 8080}},             // 路径穿越
		{{Path: "/api?x=1", Port: 8080}},            // 含查询串
		{{Path: "/api", Port: 0}},                   // 非法端口
		{{Path: "/api", Port: 70000}},               // 端口越界
		{{Path: "/api", Port: 8080}, {Path: "/api/", Port: 8081}}, // 规范化后重复路径
	}
	for idx, c := range badCases {
		if _, err := NormalizePortRoutes(c); err == nil {
			t.Fatalf("case %d expected validation error, got nil: %+v", idx, c)
		}
	}
}
