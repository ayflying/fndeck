package datapool

import "testing"

func TestPickOptimalAgentHost(t *testing.T) {
	t.Run("优先采用非回环隧道来源 IP", func(t *testing.T) {
		got := pickOptimalAgentHost("10.7.107.102", []string{"192.168.50.140", "10.7.107.102"}, []string{"10.7.122.184"})
		if got != "10.7.107.102" {
			t.Fatalf("got %q, want 10.7.107.102", got)
		}
	})

	t.Run("同机回环连接自动跳过 127.0.0.1 并匹配 Hub 同网段组网 IP", func(t *testing.T) {
		got := pickOptimalAgentHost("127.0.0.1", []string{"192.168.31.227", "10.222.222.1", "10.7.122.184"}, []string{"10.7.122.184"})
		if got != "10.7.122.184" {
			t.Fatalf("got %q, want 10.7.122.184", got)
		}
	})

	t.Run("无 Hub 参考时优先虚拟组网再局域网", func(t *testing.T) {
		got := pickOptimalAgentHost("", []string{"127.0.0.1", "192.168.50.243", "10.7.166.87"}, nil)
		if got != "10.7.166.87" {
			t.Fatalf("got %q, want 10.7.166.87", got)
		}
	})

	t.Run("仅局域网时返回有效局域网 IP", func(t *testing.T) {
		got := pickOptimalAgentHost("", []string{"127.0.0.1", "192.168.50.243"}, nil)
		if got != "192.168.50.243" {
			t.Fatalf("got %q, want 192.168.50.243", got)
		}
	})
}

func TestFindSharedLanPrimaryIP(t *testing.T) {
	got := findSharedLanPrimaryIP(
		[]string{"10.7.107.102", "192.168.50.140"},
		[]string{"10.7.166.87", "192.168.50.243"},
	)
	if got != "192.168.50.140" {
		t.Fatalf("同局域网主从应自动优选 192.168.50.140，实际 %q", got)
	}

	cross := findSharedLanPrimaryIP(
		[]string{"10.7.107.102", "192.168.50.140"},
		[]string{"10.7.122.184", "192.168.31.227"},
	)
	if cross != "" {
		t.Fatalf("跨机房不同局域网段不应误匹配，实际 %q", cross)
	}
}
