package admin

import (
	v1 "github.com/ayflying/fndeck/server/api/admin/v1"
	"github.com/ayflying/fndeck/server/internal/service/resourcehistory"
)

// 各指标独立计数，例如仅有内存样本时，CPU 不参与分母，真实零值则参与。
type metricTotals struct {
	sum   map[string]float64
	count map[string]int
}

func (m *metricTotals) add(values map[string]float64) {
	if len(values) == 0 {
		return
	}
	if m.sum == nil {
		m.sum = make(map[string]float64, len(values))
		m.count = make(map[string]int, len(values))
	}
	for key, value := range values {
		m.sum[key] += value
		m.count[key]++
	}
}
func (m metricTotals) mean(key string) float64 {
	if m.count[key] == 0 {
		return 0
	}
	return m.sum[key] / float64(m.count[key])
}

// 先对同一分钟的节点聚合，容量、速率相加，百分比和负载取算术平均；
// 再按时间桶对有值的分钟取平均，避免节点数量变化时虚增流量或改变时间权重。
func aggregateResources(history map[string][]resourcehistory.Point, minutes int, now int64) []v1.DashboardResourcePoint {
	var (
		first   = now/60 - int64(minutes) + 1
		samples = make([]metricTotals, minutes)
		step    = 1
	)
	switch minutes {
	case 360:
		step = 2
	case 1440:
		step = 8
	}
	for _, points := range history {
		for _, point := range points {
			i := point.Time/60 - first
			if i >= 0 && i < int64(minutes) {
				samples[i].add(point.Metrics)
			}
		}
	}
	result := make([]v1.DashboardResourcePoint, 0, minutes/step)
	for end := step; end <= minutes; end += step {
		var bucket metricTotals
		for _, sample := range samples[end-step : end] {
			for k := range sample.sum {
				switch k {
				case "cpu_percent", "mem_percent", "disk_percent", "load1", "load5", "load15":
					sample.sum[k] = sample.mean(k)
				}
			}
			bucket.add(sample.sum)
		}
		values := make(map[string]float64, len(bucket.sum))
		for k := range bucket.sum {
			values[k] = bucket.mean(k)
		}
		result = append(result, v1.DashboardResourcePoint{Time: (first + int64(end) - 1) * 60, Metrics: values})
	}
	return result
}
