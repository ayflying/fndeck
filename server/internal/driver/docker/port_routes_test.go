package docker

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

func TestCreateContainerWithMultiPortBindings(t *testing.T) {
	ctx := context.Background()
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/containers/create") {
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &captured)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"cid-multi"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	drv := &Driver{
		httpClient: srv.Client(),
		apiBase:    srv.URL,
	}
	spec := tunnel.ReleaseSpec{
		AppID:         101,
		Mode:          consts.AppModeImage,
		ImageRef:      "example/multi:latest",
		ContainerPort: 3000,
		PortRoutes: []tunnel.PortRoute{
			{Path: "/api", Port: 8081},
			{Path: "/ws", Port: 8082},
		},
	}
	primaryHost, portMap, err := allocateLocalPorts(spec.ContainerPort, spec.PortRoutes)
	if err != nil {
		t.Fatalf("allocateLocalPorts failed: %v", err)
	}
	if primaryHost <= 0 || len(portMap) != 3 {
		t.Fatalf("expected 3 unique local ports, primary=%d map=%v", primaryHost, portMap)
	}
	if portMap[3000] == portMap[8081] || portMap[8081] == portMap[8082] || portMap[3000] == portMap[8082] {
		t.Fatalf("allocated host ports must be distinct: %v", portMap)
	}

	if err := drv.createContainerWithPorts(ctx, "c-multi", "r0", spec.ImageRef, spec, "", "", portMap); err != nil {
		t.Fatalf("createContainerWithPorts failed: %v", err)
	}
	exposed := captured["ExposedPorts"].(map[string]any)
	bindings := captured["HostConfig"].(map[string]any)["PortBindings"].(map[string]any)
	for _, cPort := range []int{3000, 8081, 8082} {
		key := fmt.Sprintf("%d/tcp", cPort)
		if _, ok := exposed[key]; !ok {
			t.Fatalf("missing ExposedPorts[%s]: %v", key, exposed)
		}
		arr, ok := bindings[key].([]any)
		if !ok || len(arr) != 1 {
			t.Fatalf("missing PortBindings[%s]: %v", key, bindings)
		}
		entry := arr[0].(map[string]any)
		if entry["HostIp"] != "127.0.0.1" {
			t.Fatalf("PortBindings[%s] must bind loopback 127.0.0.1 only, got %v", key, entry["HostIp"])
		}
		if entry["HostPort"] != fmt.Sprintf("%d", portMap[cPort]) {
			t.Fatalf("PortBindings[%s] hostPort=%v, want %d", key, entry["HostPort"], portMap[cPort])
		}
	}
}

func TestHandleProxyStreamRoutesByTargetPort(t *testing.T) {
	startHTTPUpstream := func(tag string) (int, func()) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		srv := &http.Server{
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = fmt.Fprintf(w, "%s:%s", tag, r.URL.Path)
			}),
		}
		go func() { _ = srv.Serve(ln) }()
		return ln.Addr().(*net.TCPAddr).Port, func() { _ = srv.Close() }
	}

	hpPrimary, closePrimary := startHTTPUpstream("port-3000")
	defer closePrimary()
	hpAPI, closeAPI := startHTTPUpstream("port-8081")
	defer closeAPI()

	drv := &Driver{
		apps: map[int64]*managedApp{
			55: {
				spec: tunnel.ReleaseSpec{
					AppID:         55,
					Mode:          consts.AppModeImage,
					ContainerPort: 3000,
					MaxScale:      1,
				},
				replicas: []*managedReplica{
					{
						instanceID:    "r0",
						containerName: "c-55-r0",
						hostPort:      hpPrimary,
						portMap: map[int]int{
							3000: hpPrimary,
							8081: hpAPI,
						},
						running:      true,
						lastActiveAt: time.Now(),
					},
				},
			},
		},
	}

	callStream := func(targetPort int, reqPath string) string {
		c1, c2 := net.Pipe()
		defer c1.Close()
		defer c2.Close()

		done := make(chan error, 1)
		go func() {
			done <- drv.HandleProxyStream(context.Background(), tunnel.ProxyHeader{
				AppID:      55,
				TargetPort: targetPort,
			}, c2, c2)
		}()

		rawReq := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: test.local\r\nConnection: close\r\n\r\n", reqPath)
		if _, err := io.WriteString(c1, rawReq); err != nil {
			t.Fatalf("write request failed: %v", err)
		}
		resp, err := http.ReadResponse(bufio.NewReader(c1), nil)
		if err != nil {
			t.Fatalf("read response failed: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		_ = c1.Close()
		<-done
		return string(body)
	}

	if got := callStream(0, "/home"); got != "port-3000:/home" {
		t.Fatalf("default targetPort=0 got %q, want port-3000:/home", got)
	}
	if got := callStream(8081, "/api/ping"); got != "port-8081:/api/ping" {
		t.Fatalf("targetPort=8081 got %q, want port-8081:/api/ping", got)
	}
	if got := callStream(9999, "/fallback"); got != "port-3000:/fallback" {
		t.Fatalf("unmapped targetPort should fallback to primary port-3000, got %q", got)
	}
}
