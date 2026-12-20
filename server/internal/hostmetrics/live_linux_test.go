package hostmetrics

import (
	"os"
	"testing"
	"time"
)

// 仅在已配置真实根设备及出口网卡的节点上显式执行，不要求普通 CI 具有宿主机权限。
func TestLiveLinux(t *testing.T) {
	if os.Getenv("FNDECK_TEST_HOST_METRICS") != "1" {
		t.Skip("未启用真实主机采样测试")
	}
	s := New()
	first := s.Sample()
	time.Sleep(time.Second)
	next := s.Sample()
	t.Logf("首次：%v，第二次：%v", first, next)
	if len(first) != 10 || len(next) != 15 {
		t.Fatalf("预期首轮 10 项、再采样 15 项，实际 %d / %d", len(first), len(next))
	}
}
