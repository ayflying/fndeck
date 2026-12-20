// Package hostmetrics 按心跳采样 Linux 节点资源，不启动常驻采样协程。
package hostmetrics

import (
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
)

type Sampler struct {
	mu                sync.Mutex
	previous          snapshot
	netPath, diskPath string
	interfaces        map[string]bool
}

type snapshot struct {
	at        time.Time
	cpu       cpuTimes
	net, disk map[string]counters
}

func New() *Sampler {
	s := &Sampler{netPath: os.Getenv("FNDECK_NET_DEV_PATH"), diskPath: os.Getenv("FNDECK_DISK_PATH")}
	if s.diskPath == "" {
		s.diskPath = "/"
	}
	if s.netPath == "" {
		s.netPath = "/host/proc/net/dev"
		// 容器的默认网络命名空间只反映 Agent 自身流量，不可作宿主机流量。
		if !exists(s.netPath) && !exists("/.dockerenv") && !exists("/run/.containerenv") && os.Getenv("KUBERNETES_SERVICE_HOST") == "" {
			s.netPath = "/proc/net/dev"
		}
	}
	for _, name := range strings.Split(os.Getenv("FNDECK_NET_INTERFACES"), ",") {
		if name = strings.TrimSpace(name); name != "" {
			if s.interfaces == nil {
				s.interfaces = make(map[string]bool)
			}
			s.interfaces[name] = true
		}
	}
	return s
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func read(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

// LXC 内嵌 Docker 时，容器默认的 proc 可能暴露外层物理机数据。优先读取只读绑定的宿主文件。
func proc(name string) string {
	if exists("/host/proc/" + name) {
		return read("/host/proc/" + name)
	}
	return read("/proc/" + name)
}

// Sample 在重连期间也串行更新基线，任何单项缺失都不影响心跳及其余指标。
func (s *Sampler) Sample() map[string]any {
	if runtime.GOOS != "linux" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]any)
	cur := snapshot{at: time.Now()}
	cur.cpu = parseCPU(proc("stat"), out)
	cur.net = parseNetwork(read(s.netPath), s.interfaces)
	if device := filesystem(s.diskPath, out); device != "" {
		cur.disk = parseDisk(proc("diskstats"), device)
	}
	cur.rates(s.previous, out)
	s.previous = cur
	parseMemory(proc("meminfo"), out)
	parseLoad(proc("loadavg"), out)
	return out
}

// 与 df 一致：百分比只按普通用户可用容量计算，字节数仍为真实总量和已用量。
func capacity(prefix string, total, free, available uint64, out map[string]any) {
	if total == 0 || free > total || available > free {
		return
	}
	used := total - free
	out[prefix+"_total"], out[prefix+"_used"] = total, used
	if used+available > 0 {
		out[prefix+"_percent"] = float64(used) * 100 / float64(used+available)
	}
}
