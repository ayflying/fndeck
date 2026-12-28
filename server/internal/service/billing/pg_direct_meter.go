package billing

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/frame/g"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/pgschema"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
)

const (
	// PG 原生统计视图增量折算 RU / WU 比例：
	//   - 每 100 行表/索引读取（seq_tup_read + idx_tup_fetch）折算 1 RU（非零向上取整至少 1 RU），
	//     贴合常规业务表每 4KB 约 40~100 行的读取量级；
	//   - 每 10 行写变更（n_tup_ins + n_tup_upd + n_tup_del）折算 1 WU（非零向上取整至少 1 WU）。
	pgDirectReadTuplesPerRU  int64 = 100
	pgDirectWriteTuplesPerWU int64 = 10

	pgStatBaselineTTL = 24 * time.Hour
	httpSQLOffsetTTL  = 2 * time.Hour
)

// PGStatCounters 记录应用独立 PostgreSQL Schema 累计读取行数与写入行数快照。
type PGStatCounters struct {
	ReadTups  int64
	WriteTups int64
}

var (
	pgStatMemMu     sync.Mutex
	pgStatBaselines = make(map[int64]PGStatCounters) // 无 Redis 时的进程内基线缓存

	httpSQLOffsetMu  sync.Mutex
	httpSQLOffsetMem = make(map[int64][2]int64) // appID -> [ru, wu]
)

// CalcPGDirectUnits 将 PG 原生表统计的读/写行增量折算为计费 RU / WU。
func CalcPGDirectUnits(deltaRead, deltaWrite int64) (ru, wu int64) {
	if deltaRead > 0 {
		ru = (deltaRead + pgDirectReadTuplesPerRU - 1) / pgDirectReadTuplesPerRU
	}
	if deltaWrite > 0 {
		wu = (deltaWrite + pgDirectWriteTuplesPerWU - 1) / pgDirectWriteTuplesPerWU
	}
	return ru, wu
}

// ComputePGStatDelta 根据上一次采样基线计算本周期真实增量。
// 首次采样（hasPrev=false）仅建立基线不补计历史存量；若 PG 重启或执行过 pg_stat_reset() 导致计数器回退，则按重启后当前值计量。
func ComputePGStatDelta(prev, cur PGStatCounters, hasPrev bool) (deltaRead, deltaWrite int64) {
	if !hasPrev {
		return 0, 0
	}
	if cur.ReadTups >= prev.ReadTups {
		deltaRead = cur.ReadTups - prev.ReadTups
	} else if cur.ReadTups > 0 {
		deltaRead = cur.ReadTups
	}
	if cur.WriteTups >= prev.WriteTups {
		deltaWrite = cur.WriteTups - prev.WriteTups
	} else if cur.WriteTups > 0 {
		deltaWrite = cur.WriteTups
	}
	return deltaRead, deltaWrite
}

// SubtractHTTPSQLOffset 扣除同一采样窗口内已由 Hub /data/v1/sql HTTP 代理计过的 RU/WU，
// 确保走 HTTP SQL 代理的请求不会被 PG 原生统计视图二次重复计费。
func SubtractHTTPSQLOffset(rawRU, rawWU, httpRU, httpWU int64) (directRU, directWU int64) {
	if rawRU > httpRU {
		directRU = rawRU - httpRU
	}
	if rawWU > httpWU {
		directWU = rawWU - httpWU
	}
	return directRU, directWU
}

// RecordHTTPSQLUsage 记录应用经由 Hub /data/v1/sql* HTTP 代理已计费的 RU/WU，
// 供分钟级 PG 原生增量采样器做去重抵扣，防止双算。
func (m *Meter) RecordHTTPSQLUsage(ctx context.Context, appID, ru, wu int64) {
	if appID <= 0 || (ru <= 0 && wu <= 0) {
		return
	}
	if rdb := redisclient.Default(); rdb != nil {
		key := fmt.Sprintf("fnd:bill:httpsql:%d", appID)
		pipe := rdb.Pipeline()
		if ru > 0 {
			pipe.HIncrBy(ctx, key, "ru", ru)
		}
		if wu > 0 {
			pipe.HIncrBy(ctx, key, "wu", wu)
		}
		pipe.Expire(ctx, key, httpSQLOffsetTTL)
		if _, err := pipe.Exec(ctx); err == nil {
			return
		}
	}
	httpSQLOffsetMu.Lock()
	cur := httpSQLOffsetMem[appID]
	cur[0] += ru
	cur[1] += wu
	httpSQLOffsetMem[appID] = cur
	httpSQLOffsetMu.Unlock()
}

// consumeHTTPSQLUsage 原子读取并清零指定应用在本采样周期累计的 HTTP SQL 抵扣量。
func (m *Meter) consumeHTTPSQLUsage(ctx context.Context, appID int64) (ru, wu int64) {
	if appID <= 0 {
		return 0, 0
	}
	if rdb := redisclient.Default(); rdb != nil {
		key := fmt.Sprintf("fnd:bill:httpsql:%d", appID)
		// 使用事务管道一次性读出并清零，在分钟级分布式锁内保证无并发竞争
		pipe := rdb.TxPipeline()
		getCmd := pipe.HGetAll(ctx, key)
		pipe.Del(ctx, key)
		if _, err := pipe.Exec(ctx); err == nil {
			vals := getCmd.Val()
			ru = parseInt64(vals["ru"])
			wu = parseInt64(vals["wu"])
			return ru, wu
		}
	}
	httpSQLOffsetMu.Lock()
	cur := httpSQLOffsetMem[appID]
	delete(httpSQLOffsetMem, appID)
	httpSQLOffsetMu.Unlock()
	return cur[0], cur[1]
}

func loadPGStatBaseline(ctx context.Context, appID int64) (PGStatCounters, bool) {
	if rdb := redisclient.Default(); rdb != nil {
		key := fmt.Sprintf("fnd:bill:pgstat:%d", appID)
		vals, err := rdb.HGetAll(ctx, key).Result()
		if err == nil && len(vals) > 0 {
			return PGStatCounters{
				ReadTups:  parseInt64(vals["r"]),
				WriteTups: parseInt64(vals["w"]),
			}, true
		}
	}
	pgStatMemMu.Lock()
	prev, ok := pgStatBaselines[appID]
	pgStatMemMu.Unlock()
	return prev, ok
}

func savePGStatBaseline(ctx context.Context, appID int64, cur PGStatCounters) {
	if rdb := redisclient.Default(); rdb != nil {
		key := fmt.Sprintf("fnd:bill:pgstat:%d", appID)
		pipe := rdb.Pipeline()
		pipe.HSet(ctx, key, map[string]any{
			"r": strconv.FormatInt(cur.ReadTups, 10),
			"w": strconv.FormatInt(cur.WriteTups, 10),
		})
		pipe.Expire(ctx, key, pgStatBaselineTTL)
		_, _ = pipe.Exec(ctx)
	}
	pgStatMemMu.Lock()
	pgStatBaselines[appID] = cur
	pgStatMemMu.Unlock()
}

// querySchemaPGStat 从目标 PG 连接的原生统计视图 pg_stat_user_tables 汇总指定 Schema 的累计读写行数。
func querySchemaPGStat(ctx context.Context, db *sql.DB, schemaName string) (PGStatCounters, error) {
	var c PGStatCounters
	if db == nil || strings.TrimSpace(schemaName) == "" {
		return c, nil
	}
	qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	err := db.QueryRowContext(qCtx, `
		SELECT
			COALESCE(SUM(COALESCE(seq_tup_read, 0) + COALESCE(idx_tup_fetch, 0)), 0),
			COALESCE(SUM(COALESCE(n_tup_ins, 0) + COALESCE(n_tup_upd, 0) + COALESCE(n_tup_del, 0)), 0)
		FROM pg_stat_user_tables
		WHERE schemaname = $1
	`, schemaName).Scan(&c.ReadTups, &c.WriteTups)
	return c, err
}

// queryAppPGStatCounters 采样应用独立 PG Schema 的最新累计读写行数（若配置了独立只读从库则一并累加从库读行数）。
func queryAppPGStatCounters(ctx context.Context, a *entity.Apps) (PGStatCounters, bool) {
	if a == nil || !a.EnablePostgres || strings.TrimSpace(a.PgSchemaName) == "" {
		return PGStatCounters{}, false
	}
	masterDB, _, err := pgschema.ResolveExecPoolWithNodeID(ctx, a.PgNodeId, a.PgDsnCipher, false)
	if err != nil || masterDB == nil {
		return PGStatCounters{}, false
	}
	cur, err := querySchemaPGStat(ctx, masterDB, a.PgSchemaName)
	if err != nil {
		return PGStatCounters{}, false
	}
	// 若绑定或全局配置了独立只读从库，把从库侧的读取行数也并入统计
	if repDB, isRep, repErr := pgschema.ResolveExecPoolWithNodeID(ctx, a.PgNodeId, a.PgDsnCipher, true); repErr == nil && isRep && repDB != nil && repDB != masterDB {
		if repStat, sErr := querySchemaPGStat(ctx, repDB, a.PgSchemaName); sErr == nil {
			cur.ReadTups += repStat.ReadTups
		}
	}
	return cur, true
}

// SampleAllAppPGDirectUsage 按分钟轮询所有已开通独立 PostgreSQL Schema 的应用，
// 通过 PG 原生统计视图 pg_stat_user_tables 采集增量读写并扣除 /data/v1/sql 已计费量，
// 将通过 DATABASE_URL 直连产生的真实 RU/WU 纳入按量账单、套餐额度与 OTLP 费用明细。
func (s *Service) SampleAllAppPGDirectUsage(ctx context.Context) {
	if !CurrentConfig().Enabled && !CurrentAntiAbuseConfig().Enabled {
		return
	}
	var pgApps []*entity.Apps
	if err := dao.Apps.Ctx(ctx).Where(do.Apps{EnablePostgres: true}).Scan(&pgApps); err != nil || len(pgApps) == 0 {
		return
	}

	for _, a := range pgApps {
		if strings.TrimSpace(a.PgSchemaName) == "" {
			continue
		}
		cur, ok := queryAppPGStatCounters(ctx, a)
		if !ok {
			continue
		}
		prev, hasPrev := loadPGStatBaseline(ctx, a.Id)
		savePGStatBaseline(ctx, a.Id, cur)

		// 无论是否首次采样，均清空本周期的 HTTP SQL 抵扣桶，防止滞留到下一分钟造成少计
		httpRU, httpWU := s.meter.consumeHTTPSQLUsage(ctx, a.Id)
		if !hasPrev {
			continue
		}

		deltaRead, deltaWrite := ComputePGStatDelta(prev, cur, true)
		if deltaRead <= 0 && deltaWrite <= 0 {
			continue
		}

		rawRU, rawWU := CalcPGDirectUnits(deltaRead, deltaWrite)
		directRU, directWU := SubtractHTTPSQLOffset(rawRU, rawWU, httpRU, httpWU)
		if directRU <= 0 && directWU <= 0 {
			continue
		}

		s.meter.RecordDataUsage(ctx, a.Id, directRU, directWU)
		if meta, mErr := s.meter.ResolveAppOwnerMeta(ctx, a.Id); mErr == nil && meta != nil {
			telemetry.Default().RecordUsageEvent(telemetry.UsageEventRecord{
				UserID:      meta.OwnerUserID,
				WorkspaceID: meta.WorkspaceID,
				AppID:       a.Id,
				Workspace:   meta.WorkspaceSlug,
				App:         meta.AppSlug,
				Category:    telemetry.CategoryData,
				Operation:   "pg_direct_sync",
				Target:      fmt.Sprintf("pg_direct:%s (read_rows=%d, write_rows=%d)", a.PgSchemaName, deltaRead, deltaWrite),
				Method:      "PG",
				Path:        "/pg/direct",
				Status:      200,
				LatencyMs:   0,
				DBRU:        directRU,
				DBWU:        directWU,
			})
		}
	}
	g.Log().Debugf(ctx, "PG 直连原生增量计量巡检完成，共扫描 %d 个独立 PG 应用", len(pgApps))
}
