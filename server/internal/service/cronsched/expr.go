// Package cronsched 实现标准 5 段 Cron 表达式解析、多副本 Redis 分布式防重调度与函数唤醒触发。
package cronsched

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
)

// Expr 表示解析后的标准 5 段 Cron 计划（分 时 日 月 周）。
type Expr struct {
	minutes map[int]bool // 0-59
	hours   map[int]bool // 0-23
	dom     map[int]bool // 1-31
	months  map[int]bool // 1-12
	dow     map[int]bool // 0-6（0 与 7 均代表周日）
	domWild bool
	dowWild bool
}

// ParseExpr 解析并校验标准 5 段 Cron 表达式或常用预设别名（@hourly/@daily/@weekly/@monthly）。
func ParseExpr(raw string) (*Expr, error) {
	s := strings.TrimSpace(raw)
	switch strings.ToLower(s) {
	case "@yearly", "@annually":
		s = "0 0 1 1 *"
	case "@monthly":
		s = "0 0 1 * *"
	case "@weekly":
		s = "0 0 * * 0"
	case "@daily", "@midnight":
		s = "0 0 * * *"
	case "@hourly":
		s = "0 * * * *"
	}

	fields := strings.Fields(s)
	if len(fields) != 5 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "Cron 表达式必须为标准 5 段格式（分 时 日 月 周），例如 */5 * * * *")
	}

	mins, _, err := parseField(fields[0], 0, 59, false)
	if err != nil {
		return nil, gerror.NewCodef(gcode.CodeValidationFailed, "Cron 分钟段不合法：%v", err)
	}
	hrs, _, err := parseField(fields[1], 0, 23, false)
	if err != nil {
		return nil, gerror.NewCodef(gcode.CodeValidationFailed, "Cron 小时段不合法：%v", err)
	}
	dom, domWild, err := parseField(fields[2], 1, 31, false)
	if err != nil {
		return nil, gerror.NewCodef(gcode.CodeValidationFailed, "Cron 日期段不合法：%v", err)
	}
	months, _, err := parseField(fields[3], 1, 12, false)
	if err != nil {
		return nil, gerror.NewCodef(gcode.CodeValidationFailed, "Cron 月份段不合法：%v", err)
	}
	dow, dowWild, err := parseField(fields[4], 0, 7, true)
	if err != nil {
		return nil, gerror.NewCodef(gcode.CodeValidationFailed, "Cron 星期段不合法：%v", err)
	}

	return &Expr{
		minutes: mins,
		hours:   hrs,
		dom:     dom,
		months:  months,
		dow:     dow,
		domWild: domWild,
		dowWild: dowWild,
	}, nil
}

// Matches 判断给定时刻（精确到分钟）是否命中该 Cron 计划。
// 遵循标准 Vixie Cron 语义：若日期段与星期段均非通配符，则满足任一即可触发。
func (e *Expr) Matches(t time.Time) bool {
	if e == nil {
		return false
	}
	if !e.minutes[t.Minute()] || !e.hours[t.Hour()] || !e.months[int(t.Month())] {
		return false
	}
	domOK := e.dom[t.Day()]
	dowOK := e.dow[int(t.Weekday())]
	if !e.domWild && !e.dowWild {
		return domOK || dowOK
	}
	return domOK && dowOK
}

func parseField(field string, minVal, maxVal int, wrapSunday bool) (map[int]bool, bool, error) {
	res := make(map[int]bool)
	field = strings.TrimSpace(field)
	if field == "" {
		return nil, false, fmt.Errorf("字段不能为空")
	}
	isWild := field == "*"

	parts := strings.Split(field, ",")
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, false, fmt.Errorf("存在空列表项")
		}
		step := 1
		rangePart := part
		if strings.Contains(part, "/") {
			seg := strings.Split(part, "/")
			if len(seg) != 2 {
				return nil, false, fmt.Errorf("步长语法错误: %s", part)
			}
			rangePart = seg[0]
			sVal, err := strconv.Atoi(seg[1])
			if err != nil || sVal <= 0 {
				return nil, false, fmt.Errorf("步长必须为正整数: %s", part)
			}
			step = sVal
		}

		var start, end int
		switch {
		case rangePart == "*":
			start = minVal
			end = maxVal
			if wrapSunday && end == 7 {
				end = 6
			}
		case strings.Contains(rangePart, "-"):
			seg := strings.Split(rangePart, "-")
			if len(seg) != 2 {
				return nil, false, fmt.Errorf("范围语法错误: %s", part)
			}
			var err1, err2 error
			start, err1 = strconv.Atoi(seg[0])
			end, err2 = strconv.Atoi(seg[1])
			if err1 != nil || err2 != nil || start > end {
				return nil, false, fmt.Errorf("范围起止不合法: %s", part)
			}
		default:
			v, err := strconv.Atoi(rangePart)
			if err != nil {
				return nil, false, fmt.Errorf("非数字值: %s", part)
			}
			start = v
			if strings.Contains(part, "/") {
				end = maxVal
			} else {
				end = v
			}
		}

		if start < minVal || end > maxVal {
			return nil, false, fmt.Errorf("数值超出允许范围 [%d,%d]: %s", minVal, maxVal, part)
		}
		for v := start; v <= end; v += step {
			nv := v
			if wrapSunday && nv == 7 {
				nv = 0
			}
			res[nv] = true
		}
	}
	return res, isWild, nil
}
