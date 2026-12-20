package hostmetrics

import (
	"regexp"
	"strconv"
	"strings"
)

type counters struct{ in, out uint64 }

// 默认只统计常见有线、无线及移动网卡，排除网桥、虚拟网卡对、隧道和 VLAN。
// 自定义命名或聚合网卡环境由管理员明确指定单层接口列表。
var uplink = regexp.MustCompile(`^(eth[0-9]+|en[a-zA-Z0-9]+|wl[a-zA-Z0-9]+|ww[a-zA-Z0-9]+|ib[0-9]+)$`)

func parseNetwork(raw string, interfaces map[string]bool) map[string]counters {
	result := make(map[string]counters)
	for line := range strings.SplitSeq(raw, "\n") {
		name, data, ok := strings.Cut(line, ":")
		name = strings.TrimSpace(name)
		if !ok || name == "lo" {
			continue
		}
		if len(interfaces) > 0 && !interfaces[name] || len(interfaces) == 0 && !uplink.MatchString(name) {
			continue
		}
		fields := strings.Fields(data)
		if len(fields) < 16 {
			return nil
		}
		rx, rxErr := strconv.ParseUint(fields[0], 10, 64)
		tx, txErr := strconv.ParseUint(fields[8], 10, 64)
		if rxErr != nil || txErr != nil {
			return nil
		}
		result[name] = counters{rx, tx}
	}
	if len(interfaces) > 0 && len(interfaces) != len(result) {
		return nil
	}
	return result
}

func parseDisk(raw, device string) map[string]counters {
	for line := range strings.SplitSeq(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 14 || fields[0]+":"+fields[1] != device {
			continue
		}
		// diskstats 计数单位固定为 512 字节扇区，不依赖设备的逻辑块大小。
		read, readErr := strconv.ParseUint(fields[5], 10, 55)
		write, writeErr := strconv.ParseUint(fields[9], 10, 55)
		if readErr == nil && writeErr == nil {
			return map[string]counters{device: {read * 512, write * 512}}
		}
	}
	return nil
}

func (cur snapshot) rates(prev snapshot, out map[string]any) {
	seconds := cur.at.Sub(prev.at).Seconds()
	if prev.at.IsZero() || seconds <= 0 {
		return
	}
	if prev.cpu.total > 0 && cur.cpu.total > prev.cpu.total && cur.cpu.idle >= prev.cpu.idle {
		total, idle := cur.cpu.total-prev.cpu.total, cur.cpu.idle-prev.cpu.idle
		if idle <= total {
			out["cpu_percent"] = float64(total-idle) * 100 / float64(total)
		}
	}
	writeRates(cur.net, prev.net, seconds, "rx_bps", "tx_bps", out)
	writeRates(cur.disk, prev.disk, seconds, "read_bps", "write_bps", out)
}

// 两次采样必须覆盖同一组设备。设备热插拔或计数器回退时只重建基线，不产生尖峰或假零。
func writeRates(cur, prev map[string]counters, seconds float64, inKey, outKey string, out map[string]any) {
	if len(cur) == 0 || len(cur) != len(prev) {
		return
	}
	var received, sent float64
	for name, now := range cur {
		last, ok := prev[name]
		if !ok || now.in < last.in || now.out < last.out {
			return
		}
		received += float64(now.in - last.in)
		sent += float64(now.out - last.out)
	}
	out[inKey], out[outKey] = received/seconds, sent/seconds
}
