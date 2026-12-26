package docker

import (
	"context"
	"testing"
	"time"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

func TestDockerReplicaSelectionAndIdleReapMinScale(t *testing.T) {
	drv := &Driver{
		apps: make(map[int64]*managedApp),
	}

	r0 := &managedReplica{
		instanceID:    "r0",
		containerName: "fndeck-app-88-v1-r0",
		hostPort:      21000,
		l4HostPorts:   map[string]int{"udp:7777": 41000, "tcp:9001": 41001},
		running:       true,
		lastActiveAt:  time.Now().Add(-20 * time.Minute),
	}
	r0.activeConns.Store(10)

	r1 := &managedReplica{
		instanceID:    "r1",
		containerName: "fndeck-app-88-v1-r1",
		hostPort:      21001,
		l4HostPorts:   map[string]int{"udp:7777": 41002, "tcp:9001": 41003},
		running:       true,
		lastActiveAt:  time.Now().Add(-20 * time.Minute),
	}
	r1.activeConns.Store(2)

	drv.apps[88] = &managedApp{
		spec: tunnel.ReleaseSpec{
			AppID:          88,
			MinScale:       1,
			MaxScale:       4,
			Concurrency:    20,
			IdleTimeoutSec: 60,
			L4Ports: []tunnel.AppL4PortSpec{
				{Protocol: consts.ProtocolUDP, ContainerPort: 7777, PublicPort: 30001},
			},
		},
		replicas: []*managedReplica{r0, r1},
		nextSeq:  2,
	}

	// 1. selectOrScaleReplica 应优先选活跃连接最少的 r1
	picked, err := drv.selectOrScaleReplica(context.Background(), 88, "", "")
	if err != nil || picked.instanceID != "r1" {
		t.Fatalf("应选中连接最少的副本 r1，实际 err=%v picked=%+v", err, picked)
	}

	// 2. ResolveLocalUDPTarget 应返回选中副本映射的本地 UDP 地址
	udpTarget, err := drv.ResolveLocalUDPTarget(context.Background(), 88, 7777)
	if err != nil || udpTarget != "127.0.0.1:41002" {
		t.Fatalf("UDP 本地目标端口解析异常: err=%v target=%q", err, udpTarget)
	}

	// 3. 心跳应汇总总副本数=2、总连接数=12 及逐实例明细
	hb := drv.CollectHeartbeat(context.Background())
	if hb.AppReplicas[88] != 2 || hb.AppActiveConns[88] != 12 || len(hb.AppInstances[88]) != 2 {
		t.Fatalf("多副本心跳统计异常: replicas=%v conns=%v instances=%v", hb.AppReplicas, hb.AppActiveConns, hb.AppInstances)
	}
}
