package resourcehistory

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"testing"
	"time"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

func TestClean(t *testing.T) {
	got := Clean(map[string]any{
		"cpu_percent": 0.0, "cpu_cores": 4, "mem_total": uint64(1 << 35), "load1": json.Number("0.7"),
		"disk_percent": 101, "mem_percent": -1, "load5": math.Inf(1), "load15": math.NaN(),
		"read_bps": "0", "rx_bps": nil, "tx_bps": true, "unknown": 7,
	})
	if !maps.Equal(got, map[string]float64{"cpu_percent": 0, "cpu_cores": 4, "mem_total": 1 << 35, "load1": 0.7}) {
		t.Fatal(got)
	}
}

func frame(uid string, at int64, cpu float64) sample {
	return sample{uid, Point{Time: at, Metrics: map[string]float64{"cpu_percent": cpu}}}
}

func TestRingWindowAndIsolation(t *testing.T) {
	ctx := context.Background()
	const end = 123456
	uid := t.Name()
	local.put(frame(uid, (end-day-1)*60, 99))
	local.put(frame(uid, (end-2)*60, 20))
	local.put(frame(uid, end*60+15, 35))
	local.put(frame(uid, end*60+10, 30))
	before := map[string]int64{uid: 0}
	points := read(ctx, nil, before, day+1, end)[uid]
	if len(points) != 2 || points[0].Time != (end-2)*60 || points[1].Time != end*60 || points[1].Metrics["cpu_percent"] != 35 {
		t.Fatal(points)
	}
	points[1].Metrics["cpu_percent"] = 90
	if got := read(ctx, nil, map[string]int64{uid: end*60 + 15}, 3, end)[uid]; len(got) != 1 || got[0].Metrics["cpu_percent"] != 35 {
		t.Fatal(got)
	}
	if got := read(ctx, nil, map[string]int64{uid: end*60 + 16}, 3, end); len(got) != 0 {
		t.Fatal(got)
	}
	if got := read(ctx, nil, before, 0, end); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestBoundedCache(t *testing.T) {
	c := &cache{nodes: make(map[string]*ring)}
	for i := 0; i <= maxNodes; i++ {
		c.put(frame(fmt.Sprint(i), int64(i), 0))
	}
	if len(c.nodes) != maxNodes || c.nodes["0"] != nil {
		t.Fatal("未淘汰最早节点")
	}
}

func TestWindowGapsAndAverages(t *testing.T) {
	const end = 2000
	points := []Point{frame("a", (end-1)*60, 0).point, frame("a", end*60, 10).point}
	points[1].Metrics["load1"] = 2
	for _, minutes := range []int{15, 60, 360, 1440} {
		got := downsample(points, end, minutes)
		last := got[len(got)-1]
		if len(got) != min(180, minutes) || last.Time != end*60 || last.Metrics["load1"] != 2 || len(got[0].Metrics) != 0 {
			t.Fatal(minutes, last)
		}
		if minutes > 60 && last.Metrics["cpu_percent"] != 5 {
			t.Fatal(last)
		}
	}
}

func TestRedisHistory(t *testing.T) {
	opts, enabled, err := redisclient.BuildUniversalOptionsFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if !enabled || opts == nil {
		t.Skip("未配置 Redis，集成测试由 CI 运行")
	}
	client := redisclient.Default()
	if client == nil {
		t.Fatal("Redis 未连接")
	}
	ctx := context.Background()
	uid := fmt.Sprintf("test-%d", time.Now().UnixNano())
	defer client.Del(ctx, key(uid))
	end := time.Now().Unix() / 60
	for _, s := range []sample{frame(uid, (end-day)*60, 1), frame(uid, end*60+15, 2), frame(uid, end*60+10, 3)} {
		if err := saveRedis(ctx, client, s); err != nil {
			t.Fatal(err)
		}
	}
	if ttl := client.TTL(ctx, key(uid)).Val(); ttl < 23*time.Hour || ttl > 24*time.Hour {
		t.Fatal(ttl)
	}
	if size := client.HLen(ctx, key(uid)).Val(); size != 1 {
		t.Fatal(size)
	}
	got := read(ctx, client, map[string]int64{uid: 0}, 15, end)[uid]
	if len(got) != 1 || got[0].Metrics["cpu_percent"] != 2 {
		t.Fatal(got)
	}
}
