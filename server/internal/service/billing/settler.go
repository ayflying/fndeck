package billing

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/alert"
	"github.com/ayflying/fndeck/server/internal/service/datapool"
	"github.com/ayflying/fndeck/server/internal/service/pgschema"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

// SettleResult 描述一次小时结算的执行摘要（供后台定时任务与超管手动触发返回）。
type SettleResult struct {
	HourBucket      string `json:"hour_bucket"`
	SettledApps     int    `json:"settled_apps"`
	SettledUsers    int    `json:"settled_users"`
	TotalCostMicro  int64  `json:"total_cost_micro"`
	OverdueUsers    int    `json:"overdue_users"`
	SkippedAlready  bool   `json:"skipped_already"`
}

var (
	schedulerOnce sync.Once
	localLockMu   sync.Mutex
	localLocks    = make(map[string]time.Time)
)

// Start 启动计费后台调度循环（幂等，单进程仅启动一次）：
//   - 每 1 分钟巡检一次常驻保活实例（min_scale >= 1）并累加 fn_idle_gbs；
//   - 每 10 分钟采样一次各应用内置数据层存储占用字节数；
//   - 每小时整点过后自动结算上一个整点小时账单（多副本通过 Redis 分布式锁防重）。
func Start(ctx context.Context) {
	schedulerOnce.Do(func() {
		go runBackgroundLoop(ctx)
	})
}

func runBackgroundLoop(ctx context.Context) {
	svc := New()
	g.Log().Info(ctx, "fndeck 按量计费调度引擎已启动（每分钟常驻巡检 + 每 10 分钟存储采样 + 每小时自动出账）")

	// 启动后先执行一次轻量存储容量采样，确保控制台立即有数据
	svc.SampleAllAppStorage(ctx)

	minTicker := time.NewTicker(1 * time.Minute)
	defer minTicker.Stop()

	// 每 30 秒将正在运行的长连接/活跃窗口切片写入计费桶，保证实时看板可见且整点边界精确拆分
	activeFlushTicker := time.NewTicker(30 * time.Second)
	defer activeFlushTicker.Stop()

	lastSettledHour := ""
	lastStorageSample := time.Now()

	for {
		select {
		case <-ctx.Done():
			DefaultMeter().FlushActiveApps(context.Background())
			return
		case <-activeFlushTicker.C:
			DefaultMeter().FlushActiveApps(ctx)
		case now := <-minTicker.C:
			DefaultMeter().FlushActiveApps(ctx)
			minSlot := now.Format("200601021504")

			// 0. 每分钟巡检一次独立 PG 原生统计增量计量（防直连绕过 RU/WU）及欠费/超限角色封禁对账
			if (CurrentConfig().Enabled || CurrentAntiAbuseConfig().Enabled) &&
				claimDistLock(ctx, "fnd:bill:pgdirect:lock:"+minSlot, 90*time.Second) {
				svc.SampleAllAppPGDirectUsage(ctx)
				svc.ReconcileAllPGRoleLogins(ctx)
			}

			if !CurrentConfig().Enabled {
				continue
			}

			// 1. 每分钟记录一次常驻保活实例用量（多副本通过分钟级分布式锁防重）
			if claimDistLock(ctx, "fnd:bill:idle:lock:"+minSlot, 90*time.Second) {
				svc.RecordIdleInstancesMinute(ctx)
			}

			// 2. 每 10 分钟刷新一次各应用数据层存储占用
			if time.Since(lastStorageSample) >= 10*time.Minute {
				svc.SampleAllAppStorage(ctx)
				lastStorageSample = time.Now()
			}

			// 3. 每小时整点后 1 分钟自动结算上一个整点小时
			prevHour := now.Truncate(time.Hour).Add(-1 * time.Hour)
			prevKey := formatHourKey(prevHour)
			if now.Minute() >= 1 && prevKey != lastSettledHour {
				if res, err := svc.SettleHour(ctx, prevHour); err != nil {
					g.Log().Warningf(ctx, "小时计费结算失败 hour=%s err=%v", prevKey, err)
				} else {
					lastSettledHour = prevKey
					if res.SettledApps > 0 {
						g.Log().Infof(ctx, "小时计费结算完成 hour=%s apps=%d users=%d total_micro=%d",
							res.HourBucket, res.SettledApps, res.SettledUsers, res.TotalCostMicro)
					}
				}
			}
		}
	}
}

// RecordIdleInstancesMinute 巡检所有启用了常驻保活（min_scale >= 1）的未休眠应用，记录 1 分钟保活 CPU（vCPUs）与内存（GBs）。
func (s *Service) RecordIdleInstancesMinute(ctx context.Context) {
	var apps []*entity.Apps
	if err := dao.Apps.Ctx(ctx).Scan(&apps); err != nil || len(apps) == 0 {
		return
	}
	wsOwners := loadWorkspaceOwnersMap(ctx)
	for _, a := range apps {
		if a.Status == consts.AppStatusSleeping || a.Status == consts.AppStatusCreated {
			continue
		}
		cpuCores, memMB, minScale := ParseAppResources(a.ScaleConfigJson)
		if minScale <= 0 {
			continue
		}
		ownerID := wsOwners[a.WorkspaceId]
		if ownerID <= 0 {
			continue
		}
		idleVCPUSec := float64(minScale) * cpuCores * 60.0
		idleGBs := float64(minScale) * (float64(memMB) / 1024.0) * 60.0
		meta := &AppOwnerMeta{
			AppID:       a.Id,
			WorkspaceID: a.WorkspaceId,
			OwnerUserID: ownerID,
			PoolID:      a.PoolId,
			CPUCores:    cpuCores,
			MemoryMB:    memMB,
			MinScale:    minScale,
		}
		s.meter.RecordFunctionComputeUsage(ctx, meta, 0, 0, idleVCPUSec, 0, idleGBs, 0)
	}
}

// SampleAllAppStorage 采样全部应用的合计存储占用字节数并刷新分域缓存（兼容旧调用方）。
func (s *Service) SampleAllAppStorage(ctx context.Context) map[int64]int64 {
	caps := s.SampleAllAppCapacities(ctx)
	res := make(map[int64]int64, len(caps))
	for appID, c := range caps {
		if total := c.TotalBytes(); total > 0 {
			res[appID] = total
		}
	}
	return res
}

// SampleAllAppCapacities 分别采样全部应用的内置数据库（PG Schema + Collections + KV）、云存储与生效前端静态托管占用字节并刷新缓存。
func (s *Service) SampleAllAppCapacities(ctx context.Context) map[int64]AppCapacitySnapshot {
	result := make(map[int64]AppCapacitySnapshot)

	// 1. 统计 app_collection_items 集合文档占用字节
	type sizeRow struct {
		AppId int64 `json:"app_id"`
		Bytes int64 `json:"bytes"`
	}
	var colRows []sizeRow
	if err := g.DB().Ctx(ctx).Raw(
		"SELECT app_id, COALESCE(SUM(pg_column_size(doc) + 64), 0) AS bytes FROM app_collection_items GROUP BY app_id",
	).Scan(&colRows); err == nil {
		for _, r := range colRows {
			cur := result[r.AppId]
			cur.DBBytes += r.Bytes
			result[r.AppId] = cur
		}
	}

	// 2. 统计 KV 占用（优先按应用所属独立 Redis 数据池采样，使用兼容 Cluster 全主分片的 ScanKeys）
	sysRDB := redisclient.Default()
	hasTenantRedis := len(datapool.ListAllRedisClients(ctx)) > 0
	if sysRDB != nil || hasTenantRedis {
		var allApps []*entity.Apps
		if err := dao.Apps.Ctx(ctx).Scan(&allApps); err == nil {
			for _, a := range allApps {
				if kvBytes := sampleAppRedisKVBytes(ctx, a.Id, sysRDB); kvBytes > 0 {
					cur := result[a.Id]
					cur.DBBytes += kvBytes
					result[a.Id] = cur
				}
			}
		}
	} else {
		var kvRows []sizeRow
		if err := g.DB().Ctx(ctx).Raw(
			"SELECT app_id, COALESCE(SUM(pg_column_size(kv_value) + length(kv_key) + 32), 0) AS bytes FROM app_kv WHERE expires_at IS NULL OR expires_at > NOW() GROUP BY app_id",
		).Scan(&kvRows); err == nil {
			for _, r := range kvRows {
				cur := result[r.AppId]
				cur.DBBytes += r.Bytes
				result[r.AppId] = cur
			}
		}
	}

	// 3. 统计开启独立 PostgreSQL Schema 的应用磁盘体积（通过 pgschema.ResolveExecPool 自动路由至多 PG 租户实例池或只读副本）
	var pgApps []*entity.Apps
	if err := dao.Apps.Ctx(ctx).Where(do.Apps{EnablePostgres: true}).Scan(&pgApps); err == nil {
		for _, a := range pgApps {
			if sz := sampleAppPGSchemaBytes(ctx, a); sz > 0 {
				cur := result[a.Id]
				cur.DBBytes += sz
				result[a.Id] = cur
			}
		}
	}

	// 4. 独立统计应用云存储（app_files）与生效前端静态托管（app_static_sites）占用字节
	var fileRows []sizeRow
	if err := g.DB().Ctx(ctx).Raw(
		"SELECT app_id, COALESCE(SUM(size_bytes), 0) AS bytes FROM app_files WHERE deleted_at IS NULL GROUP BY app_id",
	).Scan(&fileRows); err == nil {
		for _, r := range fileRows {
			cur := result[r.AppId]
			cur.StorageBytes += r.Bytes
			result[r.AppId] = cur
		}
	}
	var staticRows []sizeRow
	if err := g.DB().Ctx(ctx).Raw(
		"SELECT app_id, COALESCE(SUM(total_bytes), 0) AS bytes FROM app_static_sites WHERE is_active = TRUE GROUP BY app_id",
	).Scan(&staticRows); err == nil {
		for _, r := range staticRows {
			cur := result[r.AppId]
			cur.StaticBytes += r.Bytes
			result[r.AppId] = cur
		}
	}

	// 更新全局分域存储缓存（供实时上限校验与应用资源概况展示）
	for appID, capSnap := range result {
		s.meter.SetAppCapacity(appID, capSnap)
	}
	return result
}

func sampleAppRedisKVBytes(ctx context.Context, appID int64, sysRDB interface{}) int64 {
	rdb := datapool.ResolveRedisClientForApp(ctx, appID)
	if rdb == nil {
		rdb = redisclient.Default()
	}
	if rdb == nil {
		return 0
	}
	// 优先走 O(1) 同槽位容量元键 fnd:kvmeta:{app:<id>}:bytes，避免每 10 分钟全键 SCAN 拖慢 Redis
	metaKey := fmt.Sprintf("fnd:kvmeta:{app:%d}:bytes", appID)
	if raw, err := rdb.Get(ctx, metaKey).Result(); err == nil {
		if n := parseInt64(raw); n >= 0 {
			return n
		}
	}
	prefix := fmt.Sprintf("fnd:kv:{app:%d}:*", appID)
	keys, err := redisclient.ScanKeys(ctx, rdb, prefix, 2000, 100)
	if err != nil || len(keys) == 0 {
		return 0
	}
	var totalBytes int64
	for _, k := range keys {
		if n, strErr := rdb.StrLen(ctx, k).Result(); strErr == nil {
			totalBytes += n + int64(len(k)) + 32
		}
	}
	return totalBytes
}

func sampleAppPGSchemaBytes(ctx context.Context, a *entity.Apps) int64 {
	if a == nil || !a.EnablePostgres || a.PgSchemaName == "" {
		return 0
	}
	execDB, _, poolErr := pgschema.ResolveExecPoolWithNodeID(ctx, a.PgNodeId, a.PgDsnCipher, true)
	if poolErr != nil || execDB == nil {
		return 0
	}
	var sz int64
	qErr := execDB.QueryRowContext(
		ctx,
		"SELECT COALESCE(SUM(pg_total_relation_size(quote_ident(schemaname) || '.' || quote_ident(tablename))), 0) FROM pg_tables WHERE schemaname = $1",
		a.PgSchemaName,
	).Scan(&sz)
	if qErr != nil || sz < 0 {
		return 0
	}
	return sz
}

// SettleHour 对指定整点小时执行幂等结算：汇总分应用用量 → 落库 billing_usage_hourly → 按个人账号扣费并记 billing_ledger。
func (s *Service) SettleHour(ctx context.Context, targetHour time.Time) (*SettleResult, error) {
	bucket := targetHour.Truncate(time.Hour)
	hourKey := formatHourKey(bucket)
	res := &SettleResult{
		HourBucket: bucket.Format("2006-01-02 15:00:00"),
	}

	cfg := CurrentConfig()
	if !cfg.Enabled {
		return res, nil
	}

	// 分布式锁防止多副本 Hub 同时结算同一小时
	lockKey := "fnd:bill:settle:lock:" + hourKey
	if !claimDistLock(ctx, lockKey, 3*time.Minute) {
		res.SkippedAlready = true
		return res, nil
	}

	// 结算前先刷盘一次仍在进行的活跃窗口，保证跨整点的长连接准确归属上一小时
	s.meter.FlushActiveApps(ctx)

	// 先采样一次最新分域存储容量，将有存储占用但当小时无请求的应用也纳入结算
	capsByApp := s.SampleAllAppCapacities(ctx)
	liveUsages := s.meter.SnapshotHourUsages(ctx, bucket)

	mergedByApp := make(map[int64]*HourAppUsage, len(liveUsages)+len(capsByApp))
	for _, item := range liveUsages {
		cp := *item
		mergedByApp[item.AppID] = &cp
	}

	// 补充仅有存储占用的应用归属信息
	if len(capsByApp) > 0 {
		wsOwners := loadWorkspaceOwnersMap(ctx)
		var allApps []*entity.Apps
		_ = dao.Apps.Ctx(ctx).Scan(&allApps)
		appMap := make(map[int64]*entity.Apps, len(allApps))
		for _, a := range allApps {
			appMap[a.Id] = a
		}
		for appID, capSnap := range capsByApp {
			if capSnap.TotalBytes() <= 0 {
				continue
			}
			item, ok := mergedByApp[appID]
			if !ok {
				a := appMap[appID]
				if a == nil {
					continue
				}
				ownerID := wsOwners[a.WorkspaceId]
				if ownerID <= 0 {
					continue
				}
				item = &HourAppUsage{
					UserID:      ownerID,
					WorkspaceID: a.WorkspaceId,
					AppID:       appID,
					PoolID:      a.PoolId,
				}
				mergedByApp[appID] = item
			}
			item.DBStorageBytes = capSnap.DBBytes
			item.StorageBytes = capSnap.StorageBytes
			item.StaticBytes = capSnap.StaticBytes
		}
	}

	if len(mergedByApp) == 0 {
		return res, nil
	}

	pricingSnapBytes, _ := json.Marshal(cfg)
	pricingSnap := string(pricingSnapBytes)

	// 按个人用户汇总本小时待扣款总额（每个应用独立核算并免费抵扣自身包月套餐剩余额度）
	userChargeTotals := make(map[int64]int64)
	userAppCounts := make(map[int64]int)

	appIDs := make([]int64, 0, len(mergedByApp))
	for appID := range mergedByApp {
		appIDs = append(appIDs, appID)
	}
	sort.Slice(appIDs, func(i, j int) bool { return appIDs[i] < appIDs[j] })

	for _, appID := range appIDs {
		item := mergedByApp[appID]
		if item.UserID <= 0 || item.AppID <= 0 {
			continue
		}
		// 幂等校验：该 (hour_bucket, app_id) 若已出账则跳过
		cnt, err := dao.BillingUsageHourly.Ctx(ctx).Where(do.BillingUsageHourly{
			HourBucket: gtime.New(bucket),
			AppId:      item.AppID,
		}).Count()
		if err != nil {
			return res, gerror.Wrap(err, "校验小时账单幂等性失败")
		}
		if cnt > 0 {
			continue
		}

		// 优先免费抵扣该应用独立包月套餐内剩余额度，仅对超出套餐部分按量计价
		appAllowance := s.loadAppAllowanceForHour(ctx, item.AppID, bucket)
		billable := ConsumeRemainingAllowance(appAllowance, item.UsageMetrics)
		mult := cfg.PoolMultiplier(fmt.Sprintf("%d", item.PoolID))
		cost := CalculateHourlyCost(billable, cfg, mult)

		// 即使费用为 0，只要存在真实用量也记录明细，便于用户核对用量报表
		hasUsage := item.FnInvocations > 0 || item.FnVCPUSec > 0 || item.FnIdleVCPUSec > 0 || item.FnGBs > 0 || item.FnIdleGBs > 0 ||
			item.FnEgressBytes > 0 || item.DBStorageBytes > 0 || item.DBRU > 0 || item.DBWU > 0 ||
			item.StorageBytes > 0 || item.StorageUploadOps > 0 || item.StorageDownloadOps > 0 ||
			item.StorageEgressBytes > 0 || item.StaticBytes > 0 || item.StaticRequests > 0 || item.StaticEgressBytes > 0
		if !hasUsage && cost.CostTotalMicro == 0 {
			continue
		}

		_, err = dao.BillingUsageHourly.Ctx(ctx).Data(do.BillingUsageHourly{
			HourBucket:          gtime.New(bucket),
			UserId:              item.UserID,
			WorkspaceId:         item.WorkspaceID,
			AppId:               item.AppID,
			PoolId:              item.PoolID,
			PoolMultiplier:      mult,
			FnInvocations:       item.FnInvocations,
			FnVcpuSec:           item.FnVCPUSec,
			FnIdleVcpuSec:       item.FnIdleVCPUSec,
			FnGbs:               item.FnGBs,
			FnIdleGbs:           item.FnIdleGBs,
			FnEgressBytes:       item.FnEgressBytes,
			DbStorageBytes:      item.DBStorageBytes,
			DbRu:                item.DBRU,
			DbWu:                item.DBWU,
			StorageBytes:        item.StorageBytes,
			StorageUploadOps:    item.StorageUploadOps,
			StorageDownloadOps:  item.StorageDownloadOps,
			StorageEgressBytes:  item.StorageEgressBytes,
			StaticBytes:         item.StaticBytes,
			StaticRequests:      item.StaticRequests,
			StaticEgressBytes:   item.StaticEgressBytes,
			CostFnMicro:         cost.CostFnMicro,
			CostDbMicro:         cost.CostDBMicro,
			CostTotalMicro:      cost.CostTotalMicro,
			PricingSnapshotJson: pricingSnap,
			SettledAt:           gtime.Now(),
		}).Insert()
		if err != nil {
			g.Log().Warningf(ctx, "写入小时账单明细失败 hour=%s app=%d err=%v", hourKey, item.AppID, err)
			continue
		}

		res.SettledApps++
		res.TotalCostMicro += cost.CostTotalMicro
		userChargeTotals[item.UserID] += cost.CostTotalMicro
		userAppCounts[item.UserID]++
	}

	// 按个人账号原子扣减余额并记录不可变资金流水
	for userID, chargeMicro := range userChargeTotals {
		res.SettledUsers++
		if chargeMicro <= 0 {
			continue
		}
		becameOverdue, err := s.chargeUserForHour(ctx, userID, hourKey, chargeMicro, userAppCounts[userID], cfg.EnforceMode)
		if err != nil {
			g.Log().Warningf(ctx, "小时扣款失败 hour=%s user=%d micro=%d err=%v", hourKey, userID, chargeMicro, err)
			continue
		}
		if becameOverdue {
			res.OverdueUsers++
			alert.DispatchAsync(alert.EventPayload{
				UserID:     userID,
				EventType:  alert.EventBillingOverdue,
				Severity:   alert.SeverityCritical,
				Title:      fmt.Sprintf("个人计费账户（#%d）已进入欠费状态", userID),
				Content:    fmt.Sprintf("小时账单 %s 结算扣费 ¥%.4f 后，账户可用额度已不足，强制模式下服务已自动暂停并休眠常驻应用。", hourKey, float64(chargeMicro)/1e6),
				ResourceID: fmt.Sprintf("user:%d:overdue", userID),
			})
			if cfg.EnforceMode == EnforceModeEnforce {
				s.sleepUserAlwaysOnApps(ctx, userID)
				s.SyncUserPGRoleLogins(ctx, userID)
			}
		}
		if st := s.meter.getCachedAccountState(ctx, userID); st != nil {
			go func(uid, avail int64) {
				c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				alert.New().CheckAndDispatchLowBalance(c, uid, avail)
			}(userID, st.available)
		}
	}

	return res, nil
}

// chargeUserForHour 在数据库事务内按“先扣体验金、再扣余额”原子结算个人账号本小时费用。
func (s *Service) chargeUserForHour(ctx context.Context, userID int64, hourKey string, chargeMicro int64, appCnt int, enforceMode string) (bool, error) {
	if _, err := s.EnsureAccount(ctx, userID); err != nil {
		return false, err
	}
	refKey := fmt.Sprintf("hourly:%s:u%d", hourKey, userID)
	becameOverdue := false

	err := dao.UserBillingAccounts.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		// 幂等检查：相同 ref_key 已记流水则不重复扣款
		existsCnt, err := dao.BillingLedger.Ctx(ctx).TX(tx).Where(do.BillingLedger{RefKey: refKey}).Count()
		if err != nil {
			return err
		}
		if existsCnt > 0 {
			return nil
		}

		var acct *entity.UserBillingAccounts
		if err := dao.UserBillingAccounts.Ctx(ctx).TX(tx).
			Where(do.UserBillingAccounts{UserId: userID}).
			LockUpdate().
			Scan(&acct); err != nil || acct == nil {
			return gerror.New("锁定个人计费账户失败")
		}

		// 扣款优先级：先用赠送体验金抵扣，不足部分扣减正式余额
		freeDeduct := chargeMicro
		if acct.FreeCreditMicro < freeDeduct {
			freeDeduct = acct.FreeCreditMicro
		}
		if freeDeduct < 0 {
			freeDeduct = 0
		}
		balDeduct := chargeMicro - freeDeduct

		newFree := acct.FreeCreditMicro - freeDeduct
		newBalance := acct.BalanceMicro - balDeduct
		newTotalConsumed := acct.TotalConsumedMicro + chargeMicro

		updateData := do.UserBillingAccounts{
			BalanceMicro:       newBalance,
			FreeCreditMicro:    newFree,
			TotalConsumedMicro: newTotalConsumed,
		}

		available := newBalance + newFree + acct.CreditLimitMicro
		if enforceMode == EnforceModeEnforce && acct.Status != AccountStatusFrozen && available <= 0 {
			if acct.Status != AccountStatusOverdue {
				becameOverdue = true
			}
			updateData.Status = AccountStatusOverdue
			if acct.OverdueSince == nil {
				updateData.OverdueSince = gtime.Now()
			}
		}

		if _, err := dao.UserBillingAccounts.Ctx(ctx).TX(tx).
			Where(do.UserBillingAccounts{Id: acct.Id}).
			Data(updateData).
			Update(); err != nil {
			return err
		}

		_, err = dao.BillingLedger.Ctx(ctx).TX(tx).Data(do.BillingLedger{
			UserId:               userID,
			EntryType:            LedgerTypeUsageCharge,
			AmountMicro:          -balDeduct,
			FreeCreditDeltaMicro: -freeDeduct,
			BalanceAfterMicro:    newBalance,
			FreeCreditAfterMicro: newFree,
			RefKey:               refKey,
			OperatorUserId:       0,
			Remark:               fmt.Sprintf("小时按量结算（%s，共 %d 个应用）", hourKey, appCnt),
		}).Insert()
		return err
	})
	if err != nil {
		return false, err
	}
	s.meter.InvalidateUserCache(userID)
	return becameOverdue, nil
}

// sleepUserAlwaysOnApps 在强制欠费模式下将欠费用户名下的常驻应用降为按需休眠（min_scale=0），
// 保留全部代码与数据配置不删除，防止停服期间继续产生常驻保活费用。
func (s *Service) sleepUserAlwaysOnApps(ctx context.Context, userID int64) {
	var wsList []*entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{OwnerUserId: userID}).Scan(&wsList); err != nil || len(wsList) == 0 {
		return
	}
	wsIDs := make([]int64, 0, len(wsList))
	for _, ws := range wsList {
		wsIDs = append(wsIDs, ws.Id)
	}
	var apps []*entity.Apps
	if err := dao.Apps.Ctx(ctx).WhereIn(dao.Apps.Columns().WorkspaceId, wsIDs).Scan(&apps); err != nil {
		return
	}
	for _, a := range apps {
		_, minScale := ParseAppMemoryAndMinScale(a.ScaleConfigJson)
		if minScale <= 0 {
			continue
		}
		var scaleMap map[string]any
		if err := json.Unmarshal([]byte(a.ScaleConfigJson), &scaleMap); err != nil || scaleMap == nil {
			scaleMap = map[string]any{}
		}
		scaleMap["min_scale"] = 0
		raw, _ := json.Marshal(scaleMap)
		_, _ = dao.Apps.Ctx(ctx).Where(do.Apps{Id: a.Id}).Data(do.Apps{
			ScaleConfigJson: string(raw),
			Status:          consts.AppStatusSleeping,
		}).Update()
	}
}

func loadWorkspaceOwnersMap(ctx context.Context) map[int64]int64 {
	out := make(map[int64]int64)
	var wsList []*entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Scan(&wsList); err != nil {
		return out
	}
	for _, ws := range wsList {
		out[ws.Id] = ws.OwnerUserId
	}
	return out
}

// claimDistLock 抢占分布式锁（Redis 优先，无 Redis 时降级进程内锁）。
func claimDistLock(ctx context.Context, key string, ttl time.Duration) bool {
	if rdb := redisclient.Default(); rdb != nil {
		ok, err := rdb.SetNX(ctx, key, "1", ttl).Result()
		if err == nil {
			return ok
		}
	}
	localLockMu.Lock()
	defer localLockMu.Unlock()
	now := time.Now()
	for k, exp := range localLocks {
		if now.After(exp) {
			delete(localLocks, k)
		}
	}
	if _, exists := localLocks[key]; exists {
		return false
	}
	localLocks[key] = now.Add(ttl)
	return true
}
