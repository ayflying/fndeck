package redisclient

import (
	"context"
	"sync"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/redis/go-redis/v9"
)

const (
	defaultScanBatchCount       = 100
	defaultScanMaxRoundsPerNode = 200
)

// ScanKeys 兼容单机、哨兵与 Redis Cluster 的增量键扫描工具。
// 设计原因：go-redis 的 ClusterClient.Scan 直接调用时只会随机路由到单个主节点，
// 在多分片集群中会漏掉其他主节点上的键；此处统一识别 *redis.ClusterClient 并通过 ForEachMaster 遍历全部主分片，
// 避免各调用方重复编写集群适配逻辑。
// 参数说明：
//   - maxKeys <= 0 表示扫描完匹配键不设上限；
//   - maxRoundsPerNode <= 0 默认每节点最多扫描 200 轮防止长尾慢请求。
func ScanKeys(ctx context.Context, rc redis.UniversalClient, pattern string, maxKeys, maxRoundsPerNode int) ([]string, error) {
	if rc == nil {
		return nil, nil
	}
	if maxRoundsPerNode <= 0 {
		maxRoundsPerNode = defaultScanMaxRoundsPerNode
	}

	if cc, ok := rc.(*redis.ClusterClient); ok {
		var (
			mu          sync.Mutex
			seen        = make(map[string]struct{})
			matched     []string
			masterCount int
		)
		err := cc.ForEachMaster(ctx, func(mCtx context.Context, master *redis.Client) error {
			mu.Lock()
			masterCount++
			mu.Unlock()
			keys, scanErr := scanSingleNode(mCtx, master, pattern, maxKeys, maxRoundsPerNode)
			if scanErr != nil {
				return scanErr
			}
			mu.Lock()
			for _, k := range keys {
				if _, dup := seen[k]; dup {
					continue
				}
				seen[k] = struct{}{}
				matched = append(matched, k)
				if maxKeys > 0 && len(matched) >= maxKeys {
					break
				}
			}
			mu.Unlock()
			return nil
		})
		if err != nil {
			return nil, err
		}
		// 集群尚未完成分槽或全部主节点不可达时 ForEachMaster 不会遍历任何节点且返回 nil，
		// 显式报错避免 list 假装返回空数组而 set/get 报 cluster has no nodes 的矛盾行为。
		if masterCount == 0 {
			return nil, gerror.New("redis: cluster has no nodes（集群尚未分配哈希槽或所有主节点不可达）")
		}
		return matched, nil
	}

	return scanSingleNode(ctx, rc, pattern, maxKeys, maxRoundsPerNode)
}

// ScanAllKeys 完整遍历单机、哨兵或 Redis Cluster 全部主分片上的匹配键直至游标归零，
// 仅供数据迁移与清理等要求零遗漏的场景使用（受 ctx 超时控制，严禁静默截断）。
func ScanAllKeys(ctx context.Context, rc redis.UniversalClient, pattern string) ([]string, error) {
	if rc == nil {
		return nil, nil
	}
	const migrationScanCount int64 = 500
	scanAllOnNode := func(mCtx context.Context, node redis.Cmdable) ([]string, error) {
		var (
			cursor  uint64
			matched []string
			seen    = make(map[string]struct{})
		)
		for {
			if err := mCtx.Err(); err != nil {
				return nil, err
			}
			keys, nextCursor, err := node.Scan(mCtx, cursor, pattern, migrationScanCount).Result()
			if err != nil {
				return nil, err
			}
			for _, k := range keys {
				if _, dup := seen[k]; dup {
					continue
				}
				seen[k] = struct{}{}
				matched = append(matched, k)
			}
			cursor = nextCursor
			if cursor == 0 {
				break
			}
		}
		return matched, nil
	}

	if cc, ok := rc.(*redis.ClusterClient); ok {
		var (
			mu          sync.Mutex
			seen        = make(map[string]struct{})
			matched     []string
			masterCount int
		)
		err := cc.ForEachMaster(ctx, func(mCtx context.Context, master *redis.Client) error {
			mu.Lock()
			masterCount++
			mu.Unlock()
			keys, scanErr := scanAllOnNode(mCtx, master)
			if scanErr != nil {
				return scanErr
			}
			mu.Lock()
			for _, k := range keys {
				if _, dup := seen[k]; dup {
					continue
				}
				seen[k] = struct{}{}
				matched = append(matched, k)
			}
			mu.Unlock()
			return nil
		})
		if err != nil {
			return nil, err
		}
		if masterCount == 0 {
			return nil, gerror.New("redis: cluster has no nodes（集群尚未分配哈希槽或所有主节点不可达）")
		}
		return matched, nil
	}

	return scanAllOnNode(ctx, rc)
}

func scanSingleNode(ctx context.Context, rc redis.Cmdable, pattern string, maxKeys, maxRounds int) ([]string, error) {
	var (
		cursor  uint64
		matched []string
	)
	for round := 0; round < maxRounds; round++ {
		keys, nextCursor, err := rc.Scan(ctx, cursor, pattern, defaultScanBatchCount).Result()
		if err != nil {
			return nil, err
		}
		matched = append(matched, keys...)
		cursor = nextCursor
		if cursor == 0 || (maxKeys > 0 && len(matched) >= maxKeys) {
			break
		}
	}
	if maxKeys > 0 && len(matched) > maxKeys {
		matched = matched[:maxKeys]
	}
	return matched, nil
}
