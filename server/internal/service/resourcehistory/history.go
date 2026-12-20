// Package resourcehistory 保存最近一天的节点资源快照，按 Hub 接收时间每分钟取最后一帧。
package resourcehistory

import (
	"context"
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"time"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

const day = 24 * 60

// Point 对外使用分钟起始时间，内部保留原始接收秒数以隔离重建前的节点数据。
type Point struct {
	Time    int64              `json:"time"`
	Metrics map[string]float64 `json:"metrics"`
}

var names = [...]string{
	"cpu_percent", "cpu_cores", "mem_percent", "mem_used", "mem_total", "disk_percent", "disk_used", "disk_total",
	"load1", "load5", "load15", "rx_bps", "tx_bps", "read_bps", "write_bps",
}

// Clean 只接收约定的非负数值；缺测不补零，也不将任意心跳附加字段带入历史。
func Clean(raw map[string]any) map[string]float64 {
	out := make(map[string]float64)
	for _, name := range names {
		v := reflect.ValueOf(raw[name])
		var n float64
		switch v.Kind() {
		case reflect.Float32, reflect.Float64:
			n = v.Float()
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			n = float64(v.Int())
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			n = float64(v.Uint())
		default:
			num, ok := raw[name].(json.Number)
			if !ok {
				continue
			}
			value, err := num.Float64()
			if err != nil {
				continue
			}
			n = value
		}
		if n >= 0 && !math.IsInf(n, 0) && (!strings.HasSuffix(name, "_percent") || n <= 100) {
			out[name] = n
		}
	}
	return out
}

// ReadManySince 批量读取已授权节点的稀疏分钟序列，调用方先聚合各节点，再降采样。
// since 是各节点创建时间（Unix 秒），避免 UID 复用后看到上一代节点的历史。
func ReadManySince(ctx context.Context, since map[string]int64, minutes int) map[string][]Point {
	return read(ctx, redisclient.Default(), since, minutes, time.Now().Unix()/60)
}

// Read 返回升序时间轴。长窗口按各指标实际有值的分钟取均值，空桶保留空对象。
func Read(ctx context.Context, uid string, minutes int) []Point {
	end := time.Now().Unix() / 60
	minutes = min(minutes, day)
	points := read(ctx, redisclient.Default(), map[string]int64{uid: 0}, minutes, end)[uid]
	if len(points) == 0 {
		return []Point{}
	}
	return downsample(points, end, minutes)
}

func downsample(points []Point, end int64, minutes int) []Point {
	step := int64((minutes + 179) / 180)
	var out []Point
	for start := end - int64(minutes) + 1; start <= end; start += step {
		last := min(start+step-1, end) * 60
		values := make(map[string]float64)
		counts := make(map[string]int)
		for len(points) > 0 && points[0].Time <= last {
			for k, n := range points[0].Metrics {
				counts[k]++
				values[k] += (n - values[k]) / float64(counts[k])
			}
			points = points[1:]
		}
		out = append(out, Point{Time: last, Metrics: values})
	}
	return out
}
