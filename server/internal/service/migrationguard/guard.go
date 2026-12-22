// Package migrationguard 提供轻量、无循环依赖的应用跨池迁移锁与数据写入冻结状态查询。
// 供网关、内置数据 API 中间件、Cron 调度器与控制面统一复用，支持多副本 Hub 经由 clusterbus 秒级同步失效。
package migrationguard

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
)

const (
	// MsgAppMigrating 控制面拒绝写操作时返回给前端/API 的标准中文提示。
	MsgAppMigrating = "应用正在跨节点池迁移中，期间禁止操作，请等待迁移完成后重试"
	// MsgDataFrozen 数据面（网关/内置数据接口/定时任务）处于数据搬迁冻结窗口时返回的 503 中文提示。
	MsgDataFrozen = "应用正在跨节点池迁移数据，为保证数据完整性暂时停止服务，请稍候重试"

	freezeCacheTTL = 2 * time.Second
)

type freezeCacheEntry struct {
	frozen    bool
	expiresAt time.Time
}

var (
	cacheMu     sync.RWMutex
	freezeCache = make(map[int64]freezeCacheEntry)
)

// ErrAppMigrating 构造标准的迁移锁业务错误。
func ErrAppMigrating() error {
	return gerror.NewCode(gcode.CodeBusinessValidationFailed, MsgAppMigrating)
}

// IsAppMigratingStatus 判断应用状态是否正处于跨池迁移锁定中。
func IsAppMigratingStatus(status string) bool {
	return status == consts.AppStatusMigrating
}

// IsAppDataFrozen 判断指定应用当前是否处于数据搬迁冻结窗口（仅在涉及 PG/Redis 跨实例搬迁时为 true；
// 纯算力节点切换时保持 false，可实现不停机平滑迁移）。
func IsAppDataFrozen(ctx context.Context, appID int64) bool {
	if appID <= 0 {
		return false
	}
	now := time.Now()
	cacheMu.RLock()
	if ent, ok := freezeCache[appID]; ok && now.Before(ent.expiresAt) {
		cacheMu.RUnlock()
		return ent.frozen
	}
	cacheMu.RUnlock()

	cnt, err := dao.AppMigrations.Ctx(ctx).Where(do.AppMigrations{
		AppId:      appID,
		Status:     consts.MigrationStatusRunning,
		DataFrozen: true,
	}).Count()
	frozen := err == nil && cnt > 0

	cacheMu.Lock()
	if len(freezeCache) > 4096 {
		freezeCache = make(map[int64]freezeCacheEntry)
	}
	freezeCache[appID] = freezeCacheEntry{
		frozen:    frozen,
		expiresAt: now.Add(freezeCacheTTL),
	}
	cacheMu.Unlock()
	return frozen
}

// SetAppDataFrozen 立即更新本地冻结状态缓存并向多副本 Hub 广播失效事件。
func SetAppDataFrozen(ctx context.Context, appID int64, frozen bool) {
	if appID <= 0 {
		return
	}
	cacheMu.Lock()
	freezeCache[appID] = freezeCacheEntry{
		frozen:    frozen,
		expiresAt: time.Now().Add(freezeCacheTTL),
	}
	cacheMu.Unlock()
	clusterbus.Publish(ctx, clusterbus.TopicMigrationInvalidate, strconv.FormatInt(appID, 10))
}

// InvalidateLocal 清理本副本的迁移冻结缓存（供 clusterbus 跨副本广播回调使用）。
func InvalidateLocal(appID int64) {
	cacheMu.Lock()
	if appID <= 0 {
		freezeCache = make(map[int64]freezeCacheEntry)
	} else {
		delete(freezeCache, appID)
	}
	cacheMu.Unlock()
}
