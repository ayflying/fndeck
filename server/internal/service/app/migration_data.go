package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/redis/go-redis/v9"

	"github.com/ayflying/fndeck/server/internal/service/appdata"
	svcDataPool "github.com/ayflying/fndeck/server/internal/service/datapool"
	"github.com/ayflying/fndeck/server/internal/service/pgschema"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

func appRedisKVPrefix(appID int64) string {
	return fmt.Sprintf("fnd:kv:{app:%d}:", appID)
}

func appRedisNativePrefix(appID int64) string {
	return fmt.Sprintf("fnd:r:{app:%d}:", appID)
}

func appRedisKVBytesMetaKey(appID int64) string {
	return fmt.Sprintf("fnd:kvmeta:{app:%d}:bytes", appID)
}

// resolvePGAdminDSNByNodeID 返回指定 PG 数据节点的管理写连接串；nodeID==0 时回落到应用主库/多实例环境 DSN。
func resolvePGAdminDSNByNodeID(ctx context.Context, appID, pgNodeID int64) (string, error) {
	if pgNodeID > 0 {
		writeDSN, _, ok := svcDataPool.ResolvePGNodeDSNs(ctx, pgNodeID)
		if !ok || strings.TrimSpace(writeDSN) == "" {
			return "", gerror.Newf("无法解密 PG 数据节点(id=%d)连接串", pgNodeID)
		}
		return writeDSN, nil
	}
	return pgschema.SelectAdminDSNForApp(appID)
}

// resolveRedisClientByEffectiveNodeID 返回指定 Redis 数据节点对应的客户端；nodeID==0 时回落到平台默认池或系统 Redis。
func resolveRedisClientByEffectiveNodeID(ctx context.Context, redisNodeID int64) redis.UniversalClient {
	if redisNodeID > 0 {
		return svcDataPool.ResolveRedisClientByNodeID(ctx, redisNodeID)
	}
	if defID := svcDataPool.ResolveDefaultRedisNodeID(ctx); defID > 0 {
		if rc := svcDataPool.ResolveRedisClientByNodeID(ctx, defID); rc != nil {
			return rc
		}
	}
	return redisclient.Default()
}

// shouldMigrateRedisKV 判断本次迁移是否需要跨实例搬迁 Redis KV 数据。
// 若平台当前 KV 后端为 PostgreSQL（app_kv 表在 Hub 主库），或源/目标指向同一 Redis 实例，则无需搬迁。
func shouldMigrateRedisKV(ctx context.Context, srcNodeID, dstNodeID int64) (bool, int64, int64) {
	if appdata.DefaultKVStore().Backend() != appdata.KVBackendRedis {
		return false, srcNodeID, dstNodeID
	}
	effSrc := srcNodeID
	if effSrc <= 0 {
		effSrc = svcDataPool.ResolveDefaultRedisNodeID(ctx)
	}
	effDst := dstNodeID
	if effDst <= 0 {
		effDst = svcDataPool.ResolveDefaultRedisNodeID(ctx)
	}
	if effSrc == effDst {
		return false, effSrc, effDst
	}
	// 若两个节点记录实际指向相同 Redis Endpoint 也跳过搬迁，避免误删自身键
	srcEP := svcDataPool.ResolveRedisEndpointKey(ctx, effSrc)
	dstEP := svcDataPool.ResolveRedisEndpointKey(ctx, effDst)
	if srcEP != "" && dstEP != "" && srcEP == dstEP {
		return false, effSrc, effDst
	}
	return true, effSrc, effDst
}

// copyRedisAppKV 将指定应用在源 Redis 中的全部 KV 键（含精确剩余 PTTL 与容量元键）完整搬迁至目标 Redis，并校验目标键数一致性。
func copyRedisAppKV(ctx context.Context, srcRDB, dstRDB redis.UniversalClient, appID int64, onProgress func(string)) (int, error) {
	if srcRDB == nil || dstRDB == nil {
		return 0, gerror.New("源或目标 Redis 客户端未初始化，无法执行 KV 搬迁")
	}
	pattern := appRedisKVPrefix(appID) + "*"
	keys, err := redisclient.ScanAllKeys(ctx, srcRDB, pattern)
	if err != nil {
		return 0, gerror.Wrap(err, "扫描源 Redis KV 键列表失败")
	}
	if len(keys) == 0 {
		if onProgress != nil {
			onProgress("源 Redis 中该应用无 KV 键，跳过搬迁")
		}
		return 0, nil
	}
	if onProgress != nil {
		onProgress(fmt.Sprintf("源 Redis 共扫描到 %d 个 KV 键，开始批量搬迁与 TTL 同步", len(keys)))
	}

	const batchSize = 100
	copied := 0
	expectedStable := 0
	var totalBytes int64
	for i := 0; i < len(keys); i += batchSize {
		end := i + batchSize
		if end > len(keys) {
			end = len(keys)
		}
		batch := keys[i:end]

		readPipe := srcRDB.Pipeline()
		getCmds := make([]*redis.StringCmd, len(batch))
		ttlCmds := make([]*redis.DurationCmd, len(batch))
		for j, k := range batch {
			getCmds[j] = readPipe.Get(ctx, k)
			ttlCmds[j] = readPipe.PTTL(ctx, k)
		}
		if _, err = readPipe.Exec(ctx); err != nil && err != redis.Nil {
			return copied, gerror.Wrap(err, "批量读取源 Redis KV 失败")
		}

		writePipe := dstRDB.Pipeline()
		batchWrites := 0
		batchStable := 0
		var batchBytes int64
		for j, k := range batch {
			raw, gErr := getCmds[j].Bytes()
			if gErr == redis.Nil {
				// 扫描期间已自然过期的键安全跳过
				continue
			}
			if gErr != nil {
				return copied, gerror.Wrapf(gErr, "读取源 Redis 键 %s 失败", k)
			}
			pttl := ttlCmds[j].Val()
			// go-redis 对 PTTL 的负数返回不乘以毫秒单位：-2(-2ns) 表示键已过期消失，-1(-1ns) 表示永不过期，>0 为剩余有效期
			if pttl == -2 || pttl == -2*time.Millisecond {
				continue
			}
			var exp time.Duration
			if pttl > 0 {
				exp = pttl
			}
			writePipe.Set(ctx, k, raw, exp)
			batchWrites++
			// 仅将永不过期（pttl == -1）或剩余 TTL > 30s 的键计入严格校验下限，防止毫秒/秒级短 TTL 键在拷贝期间自然过期引发误报
			if pttl == -1 || pttl == -1*time.Millisecond || pttl > 30*time.Second {
				batchStable++
			}
			batchBytes += int64(len(raw))
		}
		if batchWrites > 0 {
			if _, err = writePipe.Exec(ctx); err != nil {
				return copied, gerror.Wrap(err, "批量写入目标 Redis KV 失败")
			}
			copied += batchWrites
			expectedStable += batchStable
			totalBytes += batchBytes
		}
	}

	// 同步写入同槽位字节容量计数元键，确保目标 Redis 侧 Lua 配额计数从切流起即精确一致
	if copied > 0 {
		if err = dstRDB.Set(ctx, appRedisKVBytesMetaKey(appID), totalBytes, 0).Err(); err != nil {
			return copied, gerror.Wrap(err, "同步目标 Redis KV 容量计数元键失败")
		}
	}

	// 严格核验目标 Redis 键数量是否覆盖全部稳定键（不因超短 TTL 自然过期误伤）
	dstKeys, err := redisclient.ScanAllKeys(ctx, dstRDB, pattern)
	if err != nil {
		return copied, gerror.Wrap(err, "校验目标 Redis KV 键数量失败")
	}
	if len(dstKeys) < expectedStable {
		return copied, gerror.Newf("目标 Redis KV 键数校验不足：预期至少 %d 个稳定键，实际 %d 个", expectedStable, len(dstKeys))
	}
	if onProgress != nil {
		onProgress(fmt.Sprintf("Redis KV 搬迁与一致性校验通过（共 %d 个键，总计 %d 字节）", copied, totalBytes))
	}

	// 同步搬迁原生 Redis 线协议代理键空间（fnd:r:{app:<id>}:*，支持 String/Hash/List/Set/ZSet/Stream 任意类型与精确 TTL）
	nativeCopied, nativeErr := copyRedisAppNativeKeys(ctx, srcRDB, dstRDB, appID, onProgress)
	if nativeErr != nil {
		return copied, nativeErr
	}
	return copied + nativeCopied, nil
}

// copyRedisAppNativeKeys 通过 DUMP + RESTORE REPLACE 搬迁应用在原生 Redis 协议代理下写入的任意数据结构键与剩余 TTL。
func copyRedisAppNativeKeys(ctx context.Context, srcRDB, dstRDB redis.UniversalClient, appID int64, onProgress func(string)) (int, error) {
	pattern := appRedisNativePrefix(appID) + "*"
	keys, err := redisclient.ScanAllKeys(ctx, srcRDB, pattern)
	if err != nil {
		return 0, gerror.Wrap(err, "扫描源 Redis 原生代理键列表失败")
	}
	if len(keys) == 0 {
		return 0, nil
	}
	if onProgress != nil {
		onProgress(fmt.Sprintf("源 Redis 扫描到 %d 个原生协议键，开始 DUMP/RESTORE 搬迁", len(keys)))
	}
	copied := 0
	for _, k := range keys {
		dumpVal, dErr := srcRDB.Dump(ctx, k).Result()
		if dErr == redis.Nil {
			continue
		}
		if dErr != nil {
			return copied, gerror.Wrapf(dErr, "导出源 Redis 原生键 %s 失败", k)
		}
		pttl, tErr := srcRDB.PTTL(ctx, k).Result()
		if tErr != nil {
			return copied, gerror.Wrapf(tErr, "读取源 Redis 原生键 %s TTL 失败", k)
		}
		if pttl == -2 || pttl == -2*time.Millisecond {
			continue
		}
		var ttl time.Duration
		if pttl > 0 {
			ttl = pttl
		}
		if rErr := dstRDB.RestoreReplace(ctx, k, ttl, dumpVal).Err(); rErr != nil {
			return copied, gerror.Wrapf(rErr, "恢复目标 Redis 原生键 %s 失败", k)
		}
		copied++
	}
	if onProgress != nil {
		onProgress(fmt.Sprintf("Redis 原生协议键搬迁完成（共 %d 个键）", copied))
	}
	return copied, nil
}

// purgeRedisAppKVOnClient 清理指定 Redis 实例上某应用的全部 KV 数据键、原生代理键与容量元键。
func purgeRedisAppKVOnClient(ctx context.Context, rdb redis.UniversalClient, appID int64) error {
	if rdb == nil || appID <= 0 {
		return nil
	}
	for _, pattern := range []string{appRedisKVPrefix(appID) + "*", appRedisNativePrefix(appID) + "*"} {
		keys, err := redisclient.ScanAllKeys(ctx, rdb, pattern)
		if err != nil {
			return gerror.Wrap(err, "扫描待清理 Redis 键失败")
		}
		const batchSize = 200
		for i := 0; i < len(keys); i += batchSize {
			end := i + batchSize
			if end > len(keys) {
				end = len(keys)
			}
			if err = rdb.Unlink(ctx, keys[i:end]...).Err(); err != nil {
				return gerror.Wrap(err, "批量移除 Redis 键失败")
			}
		}
	}
	// 同步清理同槽位容量计数元键，避免残留脏配额记录
	_ = rdb.Unlink(ctx, appRedisKVBytesMetaKey(appID)).Err()
	return nil
}
