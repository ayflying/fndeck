package docker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/ayflying/fndeck/server/internal/tunnel"
)

func TestSelectOrScaleReplicaStickyAndExplicitInstance(t *testing.T) {
	drv := New(Config{NodeUID: "node-test-01"})
	r0 := &managedReplica{instanceID: "r0", running: true}
	r1 := &managedReplica{instanceID: "r1", running: true}
	r2 := &managedReplica{instanceID: "r2", running: true}
	r0.activeConns.Store(50)
	r1.activeConns.Store(5)
	r2.activeConns.Store(20)

	drv.apps[77] = &managedApp{
		spec: tunnel.ReleaseSpec{
			AppID:       77,
			MinScale:    3,
			MaxScale:    3, // 锁定固定 3 副本
			Concurrency: 1000,
		},
		// 故意乱序存放，验证内部按序号排序保证一致性哈希确定性
		replicas: []*managedReplica{r2, r0, r1},
	}

	// 1. 显式指定 InstanceID 必须精确命中
	got, err := drv.selectOrScaleReplica(context.Background(), 77, "r0", "room-abc")
	if err != nil || got.instanceID != "r0" {
		t.Fatalf("显式实例定向失败: err=%v got=%+v", err, got)
	}

	// 2. 相同 StickyKey 多次选择必须 100% 稳定落入同一个副本（不受连接数波动影响）
	first, err := drv.selectOrScaleReplica(context.Background(), 77, "", "room-9527")
	if err != nil {
		t.Fatalf("粘性副本选择失败: %v", err)
	}
	for i := 0; i < 20; i++ {
		again, err := drv.selectOrScaleReplica(context.Background(), 77, "", "room-9527")
		if err != nil || again.instanceID != first.instanceID {
			t.Fatalf("第 %d 次粘性副本漂移: first=%s again=%v err=%v", i, first.instanceID, again, err)
		}
	}

	// 3. 无 StickyKey 且无 InstanceID 时按最少连接选 r1
	lc, err := drv.selectOrScaleReplica(context.Background(), 77, "", "")
	if err != nil || lc.instanceID != "r1" {
		t.Fatalf("最少连接副本选择失败: err=%v got=%+v", err, lc)
	}
}

func TestNotifyReplicaDrainWebhook(t *testing.T) {
	received := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/__drain" || r.Method != http.MethodPost || r.Header.Get("X-Fndeck-Drain") != "1" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		received <- payload
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	drv := New(Config{NodeUID: "node-game-01"})
	rep := &managedReplica{instanceID: "r2", hostPort: port, running: true}
	drv.notifyReplicaDrain(88, rep, 90)

	select {
	case got := <-received:
		if got["node_uid"] != "node-game-01" || got["instance_id"] != "r2" || got["grace_sec"] != float64(90) {
			t.Fatalf("/__drain 载荷不符合预期: %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("未收到预期 /__drain 通知")
	}
}

func TestCalcContainerPidsLimitAndCustomEgressAllowlist(t *testing.T) {
	if calcContainerPidsLimit(256, 0.5) != 256 {
		t.Fatalf("默认档位 PidsLimit 应为 256")
	}
	if calcContainerPidsLimit(1024, 1.0) != 512 {
		t.Fatalf("1G 档位 PidsLimit 应为 512")
	}
	if calcContainerPidsLimit(2048, 2.0) != 1024 {
		t.Fatalf("2G 档位 PidsLimit 应为 1024")
	}
	if calcContainerPidsLimit(4096, 4.0) != 2048 {
		t.Fatalf("4G 档位 PidsLimit 应为 2048")
	}

	drv := New(Config{})
	drv.registerAllowedHostPorts("10.88.1.9:6379", "10.88.1.10:5432")
	egressMu.Lock()
	_, okRedis := egressAllowMap["10.88.1.9:6379"]
	_, okPG := egressAllowMap["10.88.1.10:5432"]
	delete(egressAllowMap, "10.88.1.9:6379")
	delete(egressAllowMap, "10.88.1.10:5432")
	egressMu.Unlock()
	if !okRedis || !okPG {
		t.Fatalf("自定义内网白名单解析失败: redis=%v pg=%v", okRedis, okPG)
	}
}
