package hostmetrics

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestTwoSamples(t *testing.T) {
	out := make(map[string]any)
	parseMemory("MemTotal: 2048 kB\nMemFree: 205 kB\nMemAvailable: 512 kB\n", out)
	parseLoad("0.5 0.8 1.5 2/40 201", out)
	capacity("disk", 1024, 512, 512, out)
	prev := snapshot{
		at:   time.Unix(123, 0),
		cpu:  parseCPU("cpu 50 10 10 20 5 0 0 5 20 10\ncpu0 50 10 10 20", out),
		net:  parseNetwork("eth0: 100 0 0 0 0 0 0 0 200 0 0 0 0 0 0 0\nlo: 999 0 0 0 0 0 0 0 999 0 0 0 0 0 0 0", nil),
		disk: parseDisk("252 9 dm-9 1 2 4 0 1 2 1 0 0 0 0", "252:9"),
	}
	prev.rates(snapshot{}, out)
	if len(out) != 10 {
		t.Fatalf("首个样本不应含差分指标：%v", out)
	}
	cur := snapshot{
		at:   prev.at.Add(10 * time.Second),
		cpu:  parseCPU("cpu 70 10 10 90 15 0 0 5 40 10\ncpu0 70 10 10 90", out),
		net:  parseNetwork("eth0: 120 0 0 0 0 0 0 0 300 0 0 0 0 0 0 0\nveth1: 999 0 0 0 0 0 0 0 999 0 0 0 0 0 0 0", nil),
		disk: parseDisk("8 0 sda 1 2 200 0 1 2 100 0 0 0 0\n252 9 dm-9 1 2 14 0 1 2 21 0 0 0 0", "252:9"),
	}
	cur.rates(prev, out)
	want := map[string]any{
		"cpu_cores": 1, "cpu_percent": 20.0, "load1": 0.5, "load5": 0.8, "load15": 1.5,
		"mem_total": uint64(2097152), "mem_used": uint64(1572864), "mem_percent": 75.0,
		"disk_total": uint64(1024), "disk_used": uint64(512), "disk_percent": 50.0,
		"rx_bps": 2.0, "tx_bps": 10.0, "read_bps": 512.0, "write_bps": 1024.0,
	}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("采样值错误：%v", out)
	}
}

func TestDiskReservedBlocks(t *testing.T) {
	out := make(map[string]any)
	capacity("disk", 1060, 110, 50, out)
	if out["disk_percent"] != 95.0 || out["disk_used"] != uint64(950) || out["disk_total"] != uint64(1060) {
		t.Fatalf("保留块不应算入已用或可用空间：%v", out)
	}
}

func TestInvalidOrReset(t *testing.T) {
	out := make(map[string]any)
	for _, raw := range []string{"MemTotal: 100 kB", "MemTotal: 100 kB\nMemAvailable: 200 kB", "MemTotal: 100 kB\nMemAvailable: invalid kB"} {
		parseMemory(raw, out)
	}
	parseLoad("NaN +Inf -1", out)
	prev := snapshot{at: time.Unix(123, 0), cpu: cpuTimes{300, 90}, net: map[string]counters{"eth0": {100, 200}}}
	cur := snapshot{at: prev.at.Add(time.Second), cpu: cpuTimes{200, 80}, net: map[string]counters{"eth0": {50, 230}}}
	cur.rates(prev, out)
	if len(out) != 0 {
		t.Fatalf("缺失或回退时不应补零：%v", out)
	}
	if _, err := json.Marshal(out); err != nil {
		t.Fatal(err)
	}
}

func TestNetworkSelection(t *testing.T) {
	const raw = "bond0: 10 0 0 0 0 0 0 0 20 0 0 0 0 0 0 0\neth0: 30 0 0 0 0 0 0 0 90 0 0 0 0 0 0 0"
	selected := parseNetwork(raw, map[string]bool{"bond0": true})
	if len(selected) != 1 || selected["bond0"].in != 10 {
		t.Fatalf("只应计入指定网卡：%v", selected)
	}
	if parseNetwork(raw, map[string]bool{"missing": true}) != nil {
		t.Fatal("指定网卡不存在，不应回退到其他接口")
	}
}
