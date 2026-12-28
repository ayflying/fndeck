package autoupdate

import (
	"testing"
	"time"
)

func TestNormalizeConfigAndApply(t *testing.T) {
	cfg := NormalizeConfig(Config{
		AutoUpdateAgent:      true,
		AutoUpdateGateway:    false,
		CheckIntervalMin:     1,
		CanaryWaitSec:        5,
		AgentImageOverride:   "  ghcr.nju.edu.cn/ayflying/fndeck-agent:latest  ",
		GatewayImageOverride: " ghcr.nju.edu.cn/ayflying/fndeck-gateway:latest ",
	})
	if cfg.CheckIntervalMin != 2 {
		t.Fatalf("期望最小巡检间隔收敛到 2 分钟，实际 %d", cfg.CheckIntervalMin)
	}
	if cfg.CanaryWaitSec != 20 {
		t.Fatalf("期望最小金丝雀等待收敛到 20 秒，实际 %d", cfg.CanaryWaitSec)
	}
	if cfg.AgentImageOverride != "ghcr.nju.edu.cn/ayflying/fndeck-agent:latest" {
		t.Fatalf("Agent 镜像覆盖未去空格: %q", cfg.AgentImageOverride)
	}
	ApplyConfig(cfg)
	got := CurrentConfig()
	if got.AutoUpdateGateway || !got.AutoUpdateAgent || got.CheckIntervalMin != 2 {
		t.Fatalf("热配置生效异常: %+v", got)
	}
	// 恢复默认避免影响同进程其他用例
	ApplyConfig(DefaultConfig())
}

func TestParseMetaFromJSONAndCooldown(t *testing.T) {
	raw := `{"cpu_percent":12.5,"_agent_version":"0.5.1","_build_commit":"a1b2c3d","_running_image":"ghcr.nju.edu.cn/ayflying/fndeck-agent:latest","_self_update_capable":true,"_self_update_method":"docker"}`
	meta := ParseMetaFromJSON(raw)
	if meta.Version != "0.5.1" || meta.BuildCommit != "a1b2c3d" || !meta.SelfUpdateCapable || meta.SelfUpdateMethod != "docker" {
		t.Fatalf("解析持久化自更新元数据异常: %+v", meta)
	}

	uid := "node-test-cooldown"
	setNodeState(uid, TargetStatus{
		Status:        "up_to_date",
		Message:       "已是最新",
		at:            time.Now(),
		cooldownUntil: time.Now().Add(5 * time.Minute),
	})
	if !isNodeInCooldown(uid, time.Now()) {
		t.Fatalf("期望节点处于冷却窗口内")
	}
	if isNodeInCooldown(uid, time.Now().Add(6*time.Minute)) {
		t.Fatalf("期望冷却时间过后自动解除")
	}
}
