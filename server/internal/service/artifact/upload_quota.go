package artifact

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

const uploadPartTrackerTTL = 2 * time.Hour

type memUploadPartTracker struct {
	parts     map[int]int64
	expiresAt time.Time
}

var (
	uploadTrackerMu sync.Mutex
	uploadTrackers  = make(map[string]*memUploadPartTracker)
)

func uploadTrackerKey(uploadID string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(uploadID)))
	return "fnd:upl:parts:" + hex.EncodeToString(sum[:8])
}

// CheckUploadPartBudget 在单个分片实际写入对象存储/磁盘前，预判本次分片写入后的累计上传字节数是否超出 maxTotalBytes。
// 集群模式下使用 Redis Hash 跨多副本精确统计；无 Redis 时降级进程内内存表，防止分片过程持续超传占用存储碎片。
func CheckUploadPartBudget(ctx context.Context, uploadID string, part int, partBytes, maxTotalBytes int64) (int64, error) {
	if maxTotalBytes <= 0 {
		return partBytes, nil
	}
	if partBytes > maxTotalBytes {
		return partBytes, gerror.NewCodef(gcode.CodeValidationFailed, "本次上传体积已超出允许上限（当前上限 %s）", FormatUploadBytes(maxTotalBytes))
	}
	key := uploadTrackerKey(uploadID)
	parts := loadTrackedParts(ctx, key)
	var projected int64
	for p, sz := range parts {
		if p == part {
			continue
		}
		projected += sz
	}
	projected += partBytes
	if projected > maxTotalBytes {
		return projected, gerror.NewCodef(gcode.CodeValidationFailed, "分片累计上传体积（%s）已超出允许上限（%s），请清理旧文件或减小文件体积后重试", FormatUploadBytes(projected), FormatUploadBytes(maxTotalBytes))
	}
	return projected, nil
}

// RecordUploadPartSize 在分片成功写入底层存储后记录该分片的真实字节数（同分片号重传幂等覆盖）。
func RecordUploadPartSize(ctx context.Context, uploadID string, part int, partBytes int64) {
	if strings.TrimSpace(uploadID) == "" || part < 1 || partBytes < 0 {
		return
	}
	key := uploadTrackerKey(uploadID)
	if rdb := redisclient.Default(); rdb != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		pipe := rdb.Pipeline()
		pipe.HSet(ctx, key, strconv.Itoa(part), strconv.FormatInt(partBytes, 10))
		pipe.Expire(ctx, key, uploadPartTrackerTTL)
		_, _ = pipe.Exec(ctx)
		return
	}
	now := time.Now()
	uploadTrackerMu.Lock()
	defer uploadTrackerMu.Unlock()
	pruneExpiredUploadTrackersLocked(now)
	rec, ok := uploadTrackers[key]
	if !ok {
		rec = &memUploadPartTracker{parts: make(map[int]int64)}
		uploadTrackers[key] = rec
	}
	rec.parts[part] = partBytes
	rec.expiresAt = now.Add(uploadPartTrackerTTL)
}

// ClearUploadPartTracker 在分片上传完成或取消后清理对应的分片体积追踪记录。
func ClearUploadPartTracker(ctx context.Context, uploadID string) {
	if strings.TrimSpace(uploadID) == "" {
		return
	}
	key := uploadTrackerKey(uploadID)
	if rdb := redisclient.Default(); rdb != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		_ = rdb.Del(ctx, key).Err()
		return
	}
	uploadTrackerMu.Lock()
	delete(uploadTrackers, key)
	uploadTrackerMu.Unlock()
}

func loadTrackedParts(ctx context.Context, key string) map[int]int64 {
	if rdb := redisclient.Default(); rdb != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		rawMap, err := rdb.HGetAll(ctx, key).Result()
		if err != nil || len(rawMap) == 0 {
			return nil
		}
		out := make(map[int]int64, len(rawMap))
		for k, v := range rawMap {
			p, pErr := strconv.Atoi(k)
			sz, sErr := strconv.ParseInt(v, 10, 64)
			if pErr == nil && sErr == nil && p > 0 && sz >= 0 {
				out[p] = sz
			}
		}
		return out
	}
	now := time.Now()
	uploadTrackerMu.Lock()
	defer uploadTrackerMu.Unlock()
	rec, ok := uploadTrackers[key]
	if !ok || now.After(rec.expiresAt) {
		delete(uploadTrackers, key)
		return nil
	}
	out := make(map[int]int64, len(rec.parts))
	for p, sz := range rec.parts {
		out[p] = sz
	}
	return out
}

func pruneExpiredUploadTrackersLocked(now time.Time) {
	if len(uploadTrackers) < 128 {
		return
	}
	for k, rec := range uploadTrackers {
		if now.After(rec.expiresAt) {
			delete(uploadTrackers, k)
		}
	}
}

// FormatUploadBytes 将字节数格式化为面向用户提示的可读体积字符串（B / KB / MB / GB）。
func FormatUploadBytes(b int64) string {
	const (
		kb = int64(1024)
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case b >= gb:
		if b%gb == 0 {
			return fmt.Sprintf("%d GB", b/gb)
		}
		return fmt.Sprintf("%.2f GB", float64(b)/float64(gb))
	case b >= mb:
		if b%mb == 0 {
			return fmt.Sprintf("%d MB", b/mb)
		}
		return fmt.Sprintf("%.2f MB", float64(b)/float64(mb))
	case b >= kb:
		return fmt.Sprintf("%.1f KB", float64(b)/float64(kb))
	default:
		return fmt.Sprintf("%d B", b)
	}
}
