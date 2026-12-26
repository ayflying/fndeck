package tunnel

import (
	"net/http"
	"testing"
)

func TestResolveEffectiveGatewayMetaPriority(t *testing.T) {
	t.Run("控制台手动覆盖最高优先级", func(t *testing.T) {
		eff, src := ResolveEffectiveGatewayMeta(
			AssignedGateway{
				GatewayUID: "gw-1",
				AgentWSURL: "wss://manual.example.com",
				PeerURL:    "https://peer-manual.example.com/",
			},
			GatewayAdvertisedEndpoint{
				PublicURL:  "https://reported.example.com",
				AgentWSURL: "wss://reported-ws.example.com/agent/connect",
				ListenPort: 18080,
				HostIPs:    []string{"203.0.113.9"},
			},
			"198.51.100.8",
		)
		if src != GatewaySourceManual {
			t.Fatalf("期望来源为 manual，实际 %q", src)
		}
		if eff.AgentWSURL != "wss://manual.example.com/agent/connect" {
			t.Fatalf("期望手动覆盖规范化后地址，实际 %q", eff.AgentWSURL)
		}
		if eff.PeerURL != "https://peer-manual.example.com" {
			t.Fatalf("期望手动 PeerURL 优先，实际 %q", eff.PeerURL)
		}
	})

	t.Run("容器编排显式 AGENT_WS_URL 优先于 PUBLIC_URL", func(t *testing.T) {
		eff, src := ResolveEffectiveGatewayMeta(
			AssignedGateway{GatewayUID: "gw-2"},
			GatewayAdvertisedEndpoint{
				PublicURL:  "https://gw2.example.com",
				AgentWSURL: "ws://10.10.0.2:18080/agent/connect",
				ListenPort: 18080,
				HostIPs:    []string{"203.0.113.2"},
			},
			"198.51.100.2",
		)
		if src != GatewaySourceReported {
			t.Fatalf("期望来源为 reported，实际 %q", src)
		}
		if eff.AgentWSURL != "ws://10.10.0.2:18080/agent/connect" {
			t.Fatalf("期望优先采用编排 FNDECK_AGENT_WS_URL，实际 %q", eff.AgentWSURL)
		}
		if eff.PeerURL != "https://gw2.example.com" {
			t.Fatalf("期望 PeerURL 采用编排 FNDECK_PUBLIC_URL，实际 %q", eff.PeerURL)
		}
	})

	t.Run("容器编排 FNDECK_PUBLIC_URL 自动推导 wss 与 PeerURL", func(t *testing.T) {
		eff, src := ResolveEffectiveGatewayMeta(
			AssignedGateway{GatewayUID: "gw-3"},
			GatewayAdvertisedEndpoint{
				PublicURL:  "https://gw3.example.com/",
				ListenPort: 8000,
			},
			"127.0.0.1",
		)
		if src != GatewaySourceReported {
			t.Fatalf("期望来源为 reported，实际 %q", src)
		}
		if eff.AgentWSURL != "wss://gw3.example.com/agent/connect" {
			t.Fatalf("期望推导 wss 地址，实际 %q", eff.AgentWSURL)
		}
		if eff.PeerURL != "https://gw3.example.com" {
			t.Fatalf("期望推导 https PeerURL，实际 %q", eff.PeerURL)
		}
	})

	t.Run("未配编排地址时自动优选公网 IP > 组网 10/100.64 > 192.168 > 172", func(t *testing.T) {
		eff, src := ResolveEffectiveGatewayMeta(
			AssignedGateway{GatewayUID: "gw-4"},
			GatewayAdvertisedEndpoint{
				ListenPort: 18080,
				HostIPs:    []string{"172.18.0.2", "192.168.50.10", "10.0.0.8", "100.64.0.5", "203.0.113.55"},
			},
			"192.168.50.1",
		)
		if src != GatewaySourceAuto {
			t.Fatalf("期望来源为 auto，实际 %q", src)
		}
		if eff.AgentWSURL != "ws://203.0.113.55:18080/agent/connect" {
			t.Fatalf("期望优先选择公网 IP，实际 %q", eff.AgentWSURL)
		}
		if eff.PeerURL != "http://203.0.113.55:18080" {
			t.Fatalf("期望自动反推 PeerURL，实际 %q", eff.PeerURL)
		}

		// 仅内网环境时优选 10.x / 100.64.x，避开 172.16-31 容器网桥段
		effLAN, _ := ResolveEffectiveGatewayMeta(
			AssignedGateway{GatewayUID: "gw-5"},
			GatewayAdvertisedEndpoint{
				ListenPort: 18080,
				HostIPs:    []string{"172.17.0.3", "192.168.1.99", "100.64.1.2"},
			},
			"",
		)
		if effLAN.AgentWSURL != "ws://100.64.1.2:18080/agent/connect" {
			t.Fatalf("期望内网优选组网 100.64 段，实际 %q", effLAN.AgentWSURL)
		}
	})

	t.Run("无 HostIPs 时兜底采用非回环 clientIP", func(t *testing.T) {
		eff, src := ResolveEffectiveGatewayMeta(
			AssignedGateway{GatewayUID: "gw-6"},
			GatewayAdvertisedEndpoint{ListenPort: 8000},
			"198.51.100.42",
		)
		if src != GatewaySourceAuto || eff.AgentWSURL != "ws://198.51.100.42:8000/agent/connect" {
			t.Fatalf("期望兜底采用非回环 clientIP，实际 src=%q url=%q", src, eff.AgentWSURL)
		}

		// 回环地址不得被误用为远端 Agent 连接地址
		effLoop, srcLoop := ResolveEffectiveGatewayMeta(
			AssignedGateway{GatewayUID: "gw-7"},
			GatewayAdvertisedEndpoint{ListenPort: 8000},
			"127.0.0.1",
		)
		if srcLoop != "" || effLoop.AgentWSURL != "" {
			t.Fatalf("回环 clientIP 不应生成自动发现地址，实际 src=%q url=%q", srcLoop, effLoop.AgentWSURL)
		}
	})
}

func TestParseGatewayAdvertisedHeaders(t *testing.T) {
	h := http.Header{}
	h.Set(HeaderGwPublicURL, "https://edge.example.com/")
	h.Set(HeaderGwAgentWSURL, "wss://edge.example.com/agent/connect")
	h.Set(HeaderGwPeerURL, "https://peer.example.com/")
	h.Set(HeaderGwListenPort, "18080")
	h.Set(HeaderGwHostIPs, "192.168.1.10, 203.0.113.7 ")

	adv := ParseGatewayAdvertisedHeaders(h)
	if adv.PublicURL != "https://edge.example.com" || adv.PeerURL != "https://peer.example.com" || adv.ListenPort != 18080 || len(adv.HostIPs) != 2 {
		t.Fatalf("解析握手头异常: %+v", adv)
	}
}
