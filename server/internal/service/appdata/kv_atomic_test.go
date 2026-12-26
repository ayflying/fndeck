package appdata

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/redis/go-redis/v9"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

func TestDataTokenCacheAndInvalidate(t *testing.T) {
	InvalidateDataTokenCacheLocal(0)
	t.Cleanup(func() { InvalidateDataTokenCacheLocal(0) })

	setCachedDataTokenAppID("hash-a", 101)
	setCachedDataTokenAppID("hash-b", 102)

	if id, ok := getCachedDataTokenAppID("hash-a"); !ok || id != 101 {
		t.Fatalf("应命中 app 101 缓存，实际 id=%d ok=%v", id, ok)
	}

	// 仅驱逐 app 101，不得误伤 app 102
	HandleDataTokenInvalidateEvent(context.Background(), "101")
	if _, ok := getCachedDataTokenAppID("hash-a"); ok {
		t.Fatalf("app 101 令牌缓存应已被驱逐")
	}
	if id, ok := getCachedDataTokenAppID("hash-b"); !ok || id != 102 {
		t.Fatalf("app 102 令牌缓存不应受影响，实际 id=%d ok=%v", id, ok)
	}
}

func TestRedisKVMetaKeySharesClusterSlotWithoutPollutingListPrefix(t *testing.T) {
	dataKey := redisKVKey(77, "room:1")
	metaKey := redisKVBytesMetaKey(77)
	if !strings.Contains(dataKey, "{app:77}") || !strings.Contains(metaKey, "{app:77}") {
		t.Fatalf("数据键与容量元键必须携带相同 Hash Tag 保证 Cluster 同槽位: data=%q meta=%q", dataKey, metaKey)
	}
	if strings.HasPrefix(metaKey, redisKVPrefix(77)) {
		t.Fatalf("容量元键不得落入数据列表前缀，否则会污染 List 结果: meta=%q prefix=%q", metaKey, redisKVPrefix(77))
	}
}

func TestDecodeRedisKVItemVersionBackwardCompat(t *testing.T) {
	// 兼容未包含 ver 字段的旧版信封数据：默认版本号应为 1
	oldItem := decodeRedisKVItem("k1", []byte(`{"v":{"a":1},"u":"2026-12-27T00:00:00Z"}`), 0)
	if oldItem.Version != 1 {
		t.Fatalf("旧版无 ver 字段信封应兼容默认 version=1，实际=%d", oldItem.Version)
	}
	// 新版信封应正确还原版本号
	newItem := decodeRedisKVItem("k2", []byte(`{"v":{"a":2},"u":"2026-12-27T00:00:00Z","ver":7}`), 5*time.Second)
	if newItem.Version != 7 || newItem.ExpiresAt == "" {
		t.Fatalf("新版信封解析异常: %+v", newItem)
	}
}

// TestRedisKVAtomicLuaEndToEnd 在提供 FNDECK_TEST_REDIS_ADDR 或 FNDECK_REDIS_URL 时对真实 Redis 跑通 O(1) Lua 全流程：
// 覆盖 NX 租约锁、CAS 乐观锁、Patch 局部字段合并与删除、Incr 原子增减、安全解锁及按字节容量限额与 TTL 过期校准。
func TestRedisKVAtomicLuaEndToEnd(t *testing.T) {
	var rc redis.UniversalClient
	if addr := strings.TrimSpace(os.Getenv("FNDECK_TEST_REDIS_ADDR")); addr != "" {
		rc = redis.NewClient(&redis.Options{
			Addr:     addr,
			Password: strings.TrimSpace(os.Getenv("FNDECK_TEST_REDIS_PASS")),
		})
	} else if opts, enabled, err := redisclient.BuildUniversalOptionsFromEnv(); err == nil && enabled {
		rc = redis.NewUniversalClient(opts)
	} else {
		t.Skip("未设置 FNDECK_TEST_REDIS_ADDR 或 FNDECK_REDIS_URL，跳过真实 Redis Lua 集成测试")
	}
	ctx := context.Background()
	if err := rc.Ping(ctx).Err(); err != nil {
		t.Fatalf("连接测试 Redis 失败: %v", err)
	}
	t.Cleanup(func() { _ = rc.Close() })

	const appID int64 = 999887
	store := newRedisKVStore(rc)
	store.(*redisKVStore).skipDataPool = true
	_ = store.PurgeApp(ctx, appID)
	t.Cleanup(func() { _ = store.PurgeApp(ctx, appID) })

	// 1. NX 租约锁：首次写入成功（version=1），重复 NX 写入报 409 冲突
	lockItem, err := store.PutWithOpts(ctx, appID, "lock:room1", json.RawMessage(`{"owner":"node-1"}`), KVPutOptions{
		TTLSeconds: 30,
		Nx:         true,
	})
	if err != nil || lockItem.Version != 1 {
		t.Fatalf("首次 NX 写入应成功且 version=1: item=%+v err=%v", lockItem, err)
	}
	if _, err = store.PutWithOpts(ctx, appID, "lock:room1", json.RawMessage(`{"owner":"node-2"}`), KVPutOptions{
		TTLSeconds: 30,
		Nx:         true,
	}); err == nil || gerror.Code(err).Code() != CodeKVConflict.Code() {
		t.Fatalf("重复 NX 写入必须返回 409 冲突，实际 err=%v", err)
	}

	// 2. CAS 乐观锁：错版本报 409，正确版本成功并递增到 version=2
	if _, err = store.PutWithOpts(ctx, appID, "lock:room1", json.RawMessage(`{"owner":"node-1","renew":1}`), KVPutOptions{
		ExpectedVersion: 99,
	}); err == nil || gerror.Code(err).Code() != CodeKVConflict.Code() {
		t.Fatalf("错误 expected_version 必须返回 409，实际 err=%v", err)
	}
	renewed, err := store.PutWithOpts(ctx, appID, "lock:room1", json.RawMessage(`{"owner":"node-1","renew":1}`), KVPutOptions{
		TTLSeconds:      30,
		ExpectedVersion: 1,
	})
	if err != nil || renewed.Version != 2 {
		t.Fatalf("匹配版本 CAS 写入应递增为 version=2: item=%+v err=%v", renewed, err)
	}

	// 3. 安全解锁：版本不对拒绝删，版本匹配成功删
	if _, err = store.DeleteWithOpts(ctx, appID, "lock:room1", KVDeleteOptions{ExpectedVersion: 1}); err == nil || gerror.Code(err).Code() != CodeKVConflict.Code() {
		t.Fatalf("安全解锁版本不匹配应返回 409，实际 err=%v", err)
	}
	deleted, err := store.DeleteWithOpts(ctx, appID, "lock:room1", KVDeleteOptions{ExpectedVersion: 2})
	if err != nil || !deleted {
		t.Fatalf("安全解锁版本匹配应删除成功: deleted=%v err=%v", deleted, err)
	}

	// 4. Patch 原子局部字段合并与删除
	p1, err := store.Patch(ctx, appID, "room:42", KVPatchOptions{
		Fields:     map[string]any{"host": "alice", "players": 1, "temp": "x"},
		TTLSeconds: 60,
	})
	if err != nil || p1.Version != 1 {
		t.Fatalf("首次 Patch 应自动创建对象且 version=1: item=%+v err=%v", p1, err)
	}
	p2, err := store.Patch(ctx, appID, "room:42", KVPatchOptions{
		Fields:          map[string]any{"players": 2, "state": "playing"},
		RemoveFields:    []string{"temp"},
		ExpectedVersion: 1,
	})
	if err != nil || p2.Version != 2 {
		t.Fatalf("第二次 Patch 合并失败: item=%+v err=%v", p2, err)
	}
	var merged map[string]any
	if err = json.Unmarshal(p2.Value, &merged); err != nil {
		t.Fatalf("反序列化 Patch 结果失败: %v raw=%s", err, string(p2.Value))
	}
	if merged["host"] != "alice" || merged["state"] != "playing" || merged["temp"] != nil {
		t.Fatalf("Patch 合并/删除字段不符合预期: %+v", merged)
	}

	// 5. Incr 原子增减
	inc1, v1, err := store.Incr(ctx, appID, "counter:online", KVIncrOptions{Delta: 5, TTLSeconds: 60})
	if err != nil || v1 != 5 || inc1.Version != 1 {
		t.Fatalf("首次 Incr(+5) 异常: v=%d item=%+v err=%v", v1, inc1, err)
	}
	inc2, v2, err := store.Incr(ctx, appID, "counter:online", KVIncrOptions{Delta: -2})
	if err != nil || v2 != 3 || inc2.Version != 2 {
		t.Fatalf("二次 Incr(-2) 异常: v=%d item=%+v err=%v", v2, inc2, err)
	}

	// 6. 按总容量字节上限拦截 + TTL 过期后自动校准释放容量
	t.Setenv("FNDECK_KV_MAX_BYTES_PER_APP", "260")
	_ = store.PurgeApp(ctx, appID)
	bigVal := json.RawMessage(`"` + strings.Repeat("a", 150) + `"`)
	if _, err = store.PutWithOpts(ctx, appID, "cap:1", bigVal, KVPutOptions{TTLSeconds: 1}); err != nil {
		t.Fatalf("首条容量内写入应成功: %v", err)
	}
	if _, err = store.PutWithOpts(ctx, appID, "cap:2", bigVal, KVPutOptions{}); err == nil || !strings.Contains(err.Error(), "容量已达上限") {
		t.Fatalf("超出应用总字节上限时必须拦截，实际 err=%v", err)
	}
	// 等待 cap:1 TTL 过期，重置冷却后写入 cap:2 应自动触发精准校准并成功写入
	time.Sleep(1200 * time.Millisecond)
	store.(*redisKVStore).reconcileMu.Lock()
	delete(store.(*redisKVStore).lastReconcileAt, appID)
	store.(*redisKVStore).reconcileMu.Unlock()
	if _, err = store.PutWithOpts(ctx, appID, "cap:2", bigVal, KVPutOptions{}); err != nil {
		t.Fatalf("旧键 TTL 过期后经校准应释放容量并允许写入: %v", err)
	}
}
