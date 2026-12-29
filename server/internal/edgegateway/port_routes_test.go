package edgegateway

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/hashicorp/yamux"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

func TestMatchStaticEntryPriorityWithPortRoutes(t *testing.T) {
	site := &tunnel.EdgeStaticSite{
		SiteID:      1,
		VersionNo:   1,
		SPAFallback: true,
		Entries: map[string]tunnel.EdgeStaticEntry{
			"index.html":       {Path: "index.html", ContentType: "text/html", StorageKey: "k-index"},
			"admin/logo.png":   {Path: "admin/logo.png", ContentType: "image/png", StorageKey: "k-logo"},
			"assets/main.js":   {Path: "assets/main.js", ContentType: "application/javascript", StorageKey: "k-js"},
		},
	}
	routes := []tunnel.PortRoute{
		{Path: "/admin", Port: 9090},
		{Path: "/ws", Port: 8081},
		{Path: "/", Port: 3000},
	}

	// 1. 精确命中的静态页面/文件永远最高优先，即便路径落在 /admin 前缀内
	if ent, hit := MatchStaticEntry(site, true, "/admin/logo.png", routes...); !hit || ent.StorageKey != "k-logo" {
		t.Fatalf("exact static file under /admin should win, got hit=%v ent=%+v", hit, ent)
	}
	if ent, hit := MatchStaticEntry(site, true, "/", routes...); !hit || ent.StorageKey != "k-index" {
		t.Fatalf("root index.html should win, got hit=%v ent=%+v", hit, ent)
	}
	// 2. SPA 普通前端页面路径（未命中非根 port_routes）继续正常回退 index.html
	if ent, hit := MatchStaticEntry(site, true, "/settings/profile", routes...); !hit || ent.StorageKey != "k-index" {
		t.Fatalf("SPA frontend route should fallback to index.html, got hit=%v ent=%+v", hit, ent)
	}
	// 3. 命中非根自定义端口路由但无真实静态文件时，跳过 SPA 兜底放行给发版程序
	if ent, hit := MatchStaticEntry(site, true, "/admin/users", routes...); hit {
		t.Fatalf("custom port route /admin/users must not be swallowed by SPA fallback, got ent=%+v", ent)
	}
	if ent, hit := MatchStaticEntry(site, true, "/ws/chat", routes...); hit {
		t.Fatalf("custom port route /ws/chat must not be swallowed by SPA fallback, got ent=%+v", ent)
	}
}

type targetPortEchoDriver struct{}

func (d *targetPortEchoDriver) HandleApplyRelease(context.Context, tunnel.ReleaseSpec) (*tunnel.ApplyReleaseResult, error) {
	return &tunnel.ApplyReleaseResult{Status: "running", Replicas: 1}, nil
}
func (d *targetPortEchoDriver) HandleDeleteApp(context.Context, tunnel.DeleteAppRequest) error {
	return nil
}
func (d *targetPortEchoDriver) HandleGetLogs(context.Context, tunnel.GetLogsRequest) (*tunnel.GetLogsResult, error) {
	return &tunnel.GetLogsResult{}, nil
}
func (d *targetPortEchoDriver) CollectHeartbeat(context.Context) tunnel.HeartbeatPayload {
	return tunnel.HeartbeatPayload{Arch: "amd64", ActiveApps: 1}
}
func (d *targetPortEchoDriver) HandleProxyStream(_ context.Context, hdr tunnel.ProxyHeader, stream net.Conn, buffered io.Reader) error {
	br := bufio.NewReader(buffered)
	req, err := http.ReadRequest(br)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, req.Body)
	_ = req.Body.Close()
	body := fmt.Sprintf("port=%d path=%s", hdr.TargetPort, req.URL.Path)
	resp := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
	_, err = io.WriteString(stream, resp)
	return err
}

func TestEdgeGatewayMultiPortRoutingIsolation(t *testing.T) {
	store := NewStore("", "", 16)
	store.ApplySnapshot(&tunnel.EdgeSnapshot{
		Version:    1,
		BaseDomain: "fn.test.local",
		Apps: []tunnel.EdgeAppRoute{
			{
				AppID:           77,
				WorkspaceID:     1,
				OwnerUserID:     1,
				WorkspaceSlug:   "ws",
				AppSlug:         "multi",
				AssignedNodeID:  1,
				AssignedNodeUID: "node-docker-1",
				ActiveReleaseID: 10,
				AuthMode:        consts.AppAuthPublic,
				Status:          consts.AppStatusRunning,
				PortRoutes: []tunnel.PortRoute{
					{Path: "/api/v2", Port: 8082},
					{Path: "/api", Port: 8081},
					{Path: "/admin", Port: 9090},
				},
				StaticSite: &tunnel.EdgeStaticSite{
					SiteID:      1,
					VersionNo:   1,
					SPAFallback: true,
					Entries: map[string]tunnel.EdgeStaticEntry{
						"index.html": {Path: "index.html", ContentType: "text/html", StorageKey: "k-index"},
					},
				},
			},
		},
		Nodes: map[string]tunnel.EdgeNodeInfo{
			"node-docker-1": {
				NodeID:     1,
				NodeUID:    "node-docker-1",
				DriverType: consts.DriverDocker,
				Status:     consts.NodeStatusOnline,
			},
		},
	})
	store.PutStaticBlob("77:k-index", []byte("<html>frontend</html>"))

	agentHub := tunnel.NewHub()
	srv := NewServer("gw-test", store, agentHub, nil, nil)

	// 建立本地回环 yamux 隧道，将 targetPortEchoDriver 挂到 node-docker-1
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		sess, err := yamux.Client(tunnel.WrapWebSocketConn(ws), tunnel.NewYamuxConfig())
		if err != nil {
			return
		}
		agentHub.AttachExternalSession("node-docker-1", "127.0.0.1", sess)
	}))
	defer wsSrv.Close()

	wsURL := "ws" + wsSrv.URL[len("http"):]
	wsConn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial ws failed: %v", err)
	}
	defer wsConn.Close()

	agentSess, err := yamux.Server(tunnel.WrapWebSocketConn(wsConn), tunnel.NewYamuxConfig())
	if err != nil {
		t.Fatalf("yamux server failed: %v", err)
	}
	defer agentSess.Close()

	driver := &targetPortEchoDriver{}
	go func() {
		for {
			stream, aErr := agentSess.Accept()
			if aErr != nil {
				return
			}
			go func(st net.Conn) {
				defer st.Close()
				br := bufio.NewReader(st)
				typ, rErr := br.ReadByte()
				if rErr != nil || typ != tunnel.StreamTypeProxy {
					return
				}
				line, rErr := br.ReadBytes('\n')
				if rErr != nil {
					return
				}
				var hdr tunnel.ProxyHeader
				if json.Unmarshal(line, &hdr) != nil {
					return
				}
				_ = driver.HandleProxyStream(context.Background(), hdr, st, br)
			}(stream)
		}
	}()

	edgeHTTP := httptest.NewServer(srv)
	defer edgeHTTP.Close()

	doGet := func(reqPath string) string {
		req, _ := http.NewRequest(http.MethodGet, edgeHTTP.URL+reqPath, nil)
		req.Host = "multi-ws.fn.test.local"
		resp, reqErr := edgeHTTP.Client().Do(req)
		if reqErr != nil {
			t.Fatalf("GET %s failed: %v", reqPath, reqErr)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", reqPath, resp.StatusCode, string(b))
		}
		return string(b)
	}

	// 1. 前端静态页面优先命中
	if got := doGet("/"); got != "<html>frontend</html>" {
		t.Fatalf("GET / should hit static frontend, got %q", got)
	}
	// 2. 命中不同路径前缀，分别转发到对应容器端口（同时验证连接池隔离不串端口）
	if got := doGet("/api/items"); got != "port=8081 path=/api/items" {
		t.Fatalf("GET /api/items got %q", got)
	}
	if got := doGet("/api/v2/items"); got != "port=8082 path=/api/v2/items" {
		t.Fatalf("GET /api/v2/items got %q", got)
	}
	if got := doGet("/admin/panel"); got != "port=9090 path=/admin/panel" {
		t.Fatalf("GET /admin/panel got %q", got)
	}
	// 3. POST /anything 不命中静态页面，回落容器主端口（TargetPort=0）
	postReq, _ := http.NewRequest(http.MethodPost, edgeHTTP.URL+"/submit", nil)
	postReq.Host = "multi-ws.fn.test.local"
	postResp, err := edgeHTTP.Client().Do(postReq)
	if err != nil {
		t.Fatalf("POST /submit failed: %v", err)
	}
	postBody, _ := io.ReadAll(postResp.Body)
	_ = postResp.Body.Close()
	if string(postBody) != "port=0 path=/submit" {
		t.Fatalf("POST /submit should fallback to primary port (0), got %q", string(postBody))
	}
}
