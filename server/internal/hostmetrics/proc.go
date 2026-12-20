package hostmetrics

import (
	"math"
	"strconv"
	"strings"
)

type cpuTimes struct {
	total, idle uint64
}

func parseCPU(raw string, out map[string]any) cpuTimes {
	var (
		cpu   cpuTimes
		cores int
	)
	for line := range strings.SplitSeq(raw, "\n") {
		if !strings.HasPrefix(line, "cpu") {
			break
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		if fields[0] != "cpu" {
			if _, err := strconv.ParseUint(fields[0][3:], 10, 32); err == nil {
				cores++
			}
			continue
		}
		// guest 和 guest_nice 已包含在 user 和 nice 中。空闲时间包括等待 I/O。
		for i, field := range fields[1:min(9, len(fields))] {
			v, err := strconv.ParseUint(field, 10, 64)
			if err != nil {
				return cpuTimes{}
			}
			cpu.total += v
			if i == 3 || i == 4 {
				cpu.idle += v
			}
		}
	}
	if cores > 0 {
		out["cpu_cores"] = cores
	}
	return cpu
}

func parseMemory(raw string, out map[string]any) {
	var total, available uint64
	var found bool
	for line := range strings.SplitSeq(raw, "\n") {
		if !strings.HasPrefix(line, "MemTotal:") && !strings.HasPrefix(line, "MemAvailable:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[2] != "kB" {
			return
		}
		kb, err := strconv.ParseUint(fields[1], 10, 54)
		if err != nil {
			return
		}
		if fields[0] == "MemTotal:" {
			total = kb * 1024
		} else {
			available, found = kb*1024, true
		}
	}
	if found {
		capacity("mem", total, available, available, out)
	}
}

func parseLoad(raw string, out map[string]any) {
	fields := strings.Fields(raw)
	for i, key := range []string{"load1", "load5", "load15"} {
		if i >= len(fields) {
			return
		}
		v, err := strconv.ParseFloat(fields[i], 64)
		if err == nil && v >= 0 && !math.IsInf(v, 0) {
			out[key] = v
		}
	}
}
