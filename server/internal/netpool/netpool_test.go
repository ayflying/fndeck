package netpool

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestNormalizeAndBuildHostEndpoints(t *testing.T) {
	got := NormalizeURLs([]string{
		"http://10.7.122.184:18000, https://fn.example.com",
		"ws://10.7.122.184:18000/agent/connect",
		"http://hub:8000",
		"http://127.0.0.1:18000",
	}, SchemeWS, "/agent/connect", true)

	want := []string{
		"ws://10.7.122.184:18000/agent/connect",
		"wss://fn.example.com/agent/connect",
	}
	if len(got) != len(want) {
		t.Fatalf("NormalizeURLs len=%d want %d (%v)", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("NormalizeURLs[%d]=%q want %q", i, got[i], want[i])
		}
	}

	built := BuildHostEndpoints("http", []string{"192.168.50.140", "10.7.122.184", "127.0.0.1", "43.136.124.167"}, 18000, "")
	if len(built) != 3 {
		t.Fatalf("BuildHostEndpoints len=%d want 3 (%v)", len(built), built)
	}
	if built[0] != "http://10.7.122.184:18000" || built[1] != "http://192.168.50.140:18000" || built[2] != "http://43.136.124.167:18000" {
		t.Fatalf("BuildHostEndpoints order mismatch: %v", built)
	}
}

func TestRaceFastestAndCooldownSelection(t *testing.T) {
	// 启动两个真实本地 TCP 监听器，然后关闭其中一个模拟坏地址
	lnBad, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	badAddr := lnBad.Addr().String()
	_ = lnBad.Close()

	lnGood, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer lnGood.Close()
	go func() {
		for {
			c, aErr := lnGood.Accept()
			if aErr != nil {
				return
			}
			_ = c.Close()
		}
	}()

	badURL := "http://" + badAddr
	goodURL := "http://" + lnGood.Addr().String()

	win, _, ok := RaceFastest(context.Background(), []string{badURL, goodURL}, time.Second)
	if !ok || win != goodURL {
		t.Fatalf("RaceFastest 应跳过不可达地址选中 %s，实际 ok=%v win=%q", goodURL, ok, win)
	}

	// 启动第二个可用监听器并验证冷却机制会跳过刚失败的地址
	lnGood2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer lnGood2.Close()
	go func() {
		for {
			c, aErr := lnGood2.Accept()
			if aErr != nil {
				return
			}
			_ = c.Close()
		}
	}()
	goodURL2 := "http://" + lnGood2.Addr().String()

	pool := NewEndpointPool(goodURL+","+goodURL2, SchemeHTTP, "")
	pool.SetFailureCooldown(5 * time.Second)
	fast, next, total := pool.MarkFailure(goodURL)
	if !fast || total != 2 || next != goodURL2 {
		t.Fatalf("MarkFailure 异常: fast=%v next=%q total=%d", fast, next, total)
	}
	picked, _ := pool.PickFastest(context.Background())
	if picked != goodURL2 {
		t.Fatalf("冷却期间 PickFastest 应避开刚失败的 %s，实际选中 %q", goodURL, picked)
	}
}
