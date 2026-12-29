package autoupdate

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
)

// GatewayUpgradeHooks 描述边缘网关在线/自动更新前的自动排空（含前置 LB 摘流与活跃长连接等待）与恢复钩子。
// 通过启动装配阶段注入，避免 autoupdate 与 gatewaymgr 服务层产生循环依赖。
type GatewayUpgradeHooks struct {
	// PrepareGateway 在向边缘网关下发自更新指令前执行：
	//   - 若网关已处于手动排空态，跳过自动排空并返回 autoDrained=false；
	//   - 若存在其他在线非排空边缘网关：先下发 draining=true（/health 秒变 503）→ 等待前置 LB 摘流窗 → 轮询等待活跃长连接归零（上限 cfg.LongConnDrainTimeoutSec），返回 autoDrained=true；
	//   - 若为唯一在线边缘网关且为后台自动更新、开启单副本保护且存在活跃长连接，返回 deferred=true 延后本次更新。
	PrepareGateway func(ctx context.Context, gatewayID int64, gatewayUID, gatewayName, reason string, cfg Config) (autoDrained bool, deferred bool, summary string, err error)
	// RestoreGateway 在网关自更新重连成功、超时回滚或触发中止后解除自动排空。
	RestoreGateway func(ctx context.Context, gatewayID int64, gatewayUID, gatewayName, reason string) error
}

// ValidateMaintenanceWindow 校验可选维护时间窗字符串（格式 HH:MM-HH:MM，如 03:00-06:00 或跨午夜 23:00-04:00；留空表示全天允许）。
func ValidateMaintenanceWindow(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if _, _, ok := parseMaintenanceWindow(trimmed); !ok {
		return gerror.NewCode(gcode.CodeValidationFailed, "维护时间窗格式无效，请使用 HH:MM-HH:MM（例如 03:00-06:00），或留空表示不限制")
	}
	return nil
}

// NormalizeMaintenanceWindow 规整维护时间窗为标准零填充格式（无效输入自动回退为空字符串）。
func NormalizeMaintenanceWindow(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	startMin, endMin, ok := parseMaintenanceWindow(trimmed)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%02d:%02d-%02d:%02d", startMin/60, startMin%60, endMin/60, endMin%60)
}

// IsWithinMaintenanceWindow 判断给定时刻是否落在维护时间窗内（窗口为空或起止相同时始终返回 true）。
func IsWithinMaintenanceWindow(window string, now time.Time) bool {
	trimmed := strings.TrimSpace(window)
	if trimmed == "" {
		return true
	}
	startMin, endMin, ok := parseMaintenanceWindow(trimmed)
	if !ok || startMin == endMin {
		return true
	}
	curMin := now.Hour()*60 + now.Minute()
	if startMin < endMin {
		return curMin >= startMin && curMin < endMin
	}
	// 跨午夜时间窗（如 23:00-04:00）
	return curMin >= startMin || curMin < endMin
}

func parseMaintenanceWindow(raw string) (startMin, endMin int, ok bool) {
	parts := strings.Split(raw, "-")
	if len(parts) != 2 {
		return 0, 0, false
	}
	s, ok1 := parseHHMM(strings.TrimSpace(parts[0]))
	e, ok2 := parseHHMM(strings.TrimSpace(parts[1]))
	if !ok1 || !ok2 {
		return 0, 0, false
	}
	return s, e, true
}

func parseHHMM(s string) (int, bool) {
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	m, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}
