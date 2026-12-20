package resourcehistory

import (
	"context"
	"encoding/json"
	"maps"
	"strconv"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

type sample struct {
	uid   string
	point Point
}

var (
	start sync.Once
	queue = make(chan sample, 1024)
	local = &cache{nodes: make(map[string]*ring)}
)

// Record 只复制白名单数值并尝试入队。共享存储不可用且队列已满时丢弃历史点，
// 不能让历史写入阻塞隧道心跳或无限制地创建协程；最新值由主库独立保存。
func Record(uid string, at int64, raw map[string]any) {
	metrics := Clean(raw)
	if uid == "" || at < 0 || len(metrics) == 0 {
		return
	}
	start.Do(func() { go drain() })
	select {
	case queue <- sample{uid, Point{at, metrics}}:
	default:
	}
}

func drain() {
	for s := range queue {
		if client := redisclient.Default(); client != nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			err := saveRedis(ctx, client, s)
			cancel()
			if err == nil {
				continue
			}
		}
		local.put(s)
	}
}

func key(uid string) string    { return "fndeck:resourcehistory:v1:" + uid }
func slot(minute int64) string { return strconv.FormatInt(minute%day, 10) }

// 每节点固定 1440 个分钟槽。比较真实时间戳，防止多 Hub 切换时延迟写覆盖新帧。
var writeSlot = redis.NewScript(`
local old = redis.call('HGET', KEYS[1], ARGV[1])
if old and cjson.decode(old).time > tonumber(ARGV[2]) then return 0 end
redis.call('HSET', KEYS[1], ARGV[1], ARGV[3])
redis.call('EXPIRE', KEYS[1], 86400)
return 1`)

func saveRedis(ctx context.Context, client redis.UniversalClient, s sample) error {
	data, err := json.Marshal(s.point)
	if err != nil {
		return err
	}
	return writeSlot.Run(ctx, client, []string{key(s.uid)}, slot(s.point.Time/60), s.point.Time, data).Err()
}

// read 只取窗口包含的槽位；流水线按节点分批，避免大集群一次性缓存所有原始响应。
func read(ctx context.Context, client redis.UniversalClient, since map[string]int64, minutes int, end int64) map[string][]Point {
	out := make(map[string][]Point)
	if minutes < 1 || len(since) == 0 {
		return out
	}
	minutes = min(minutes, day)
	first := end - int64(minutes) + 1
	fields := make([]string, minutes)
	for i := range fields {
		fields[i] = slot(first + int64(i))
	}
	uids := make([]string, 0, len(since))
	for uid := range since {
		if uid != "" {
			uids = append(uids, uid)
		}
	}
	for len(uids) > 0 && ctx.Err() == nil {
		batch := uids[:min(16, len(uids))]
		uids = uids[len(batch):]
		cmds := make(map[string]*redis.SliceCmd)
		if client != nil {
			pipe := client.Pipeline()
			for _, uid := range batch {
				cmds[uid] = pipe.HMGet(ctx, key(uid), fields...)
			}
			// 单个节点读取失败不丢弃其他结果，仍可读取本机降级写入的分钟。
			_, _ = pipe.Exec(ctx)
		}
		for _, uid := range batch {
			var shared []any
			if cmd := cmds[uid]; cmd != nil && cmd.Err() == nil {
				shared = cmd.Val()
			}
			fallback := local.snapshot(uid, first, minutes)
			for i := range fields {
				minute := first + int64(i)
				var p Point
				if i < len(shared) {
					if data, ok := shared[i].(string); ok && json.Unmarshal([]byte(data), &p) != nil {
						p = Point{}
					}
				}
				if fallback != nil && fallback[i].Time > p.Time {
					p = fallback[i]
					p.Metrics = maps.Clone(p.Metrics)
				}
				if p.Time/60 != minute || p.Time < since[uid] || len(p.Metrics) == 0 {
					continue
				}
				p.Time = minute * 60
				out[uid] = append(out[uid], p)
			}
		}
	}
	return out
}
