package app

import (
	"context"
	"fmt"

	"github.com/gogf/gf/v2/frame/g"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/appdata"
	"github.com/ayflying/fndeck/server/internal/service/appstorage"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
	"github.com/ayflying/fndeck/server/internal/service/dataproxy"
	svcDataPool "github.com/ayflying/fndeck/server/internal/service/datapool"
	"github.com/ayflying/fndeck/server/internal/service/domaintls"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
	"github.com/ayflying/fndeck/server/internal/service/staticsite"
)

// purgeAppAllResources 在销毁应用时彻底回收该应用关联的全部数据、对象、配置、定时任务、域名证书、
// 独立 PostgreSQL Schema/角色、Redis KV 与残留锁/限流缓存，避免留下任何孤儿数据或垃圾文件。
// 说明：历史小时账单快照（billing_usage_hourly）出于财务对账需要不随应用删除清除。
func (s *Service) purgeAppAllResources(ctx context.Context, ws *entity.Workspaces, appRec *entity.Apps) {
	if appRec == nil || appRec.Id <= 0 {
		return
	}
	appID := appRec.Id

	// 1. 清理 KV（Redis/PG）与轻量集合文档
	if err := appdata.DefaultKVStore().PurgeApp(ctx, appID); err != nil {
		g.Log().Warningf(ctx, "删除应用 app_id=%d 清理默认 KV 存储失败: %v", appID, err)
	}
	_, _ = dao.AppKv.Ctx(ctx).Where(do.AppKv{AppId: appID}).Delete()
	_, _ = dao.AppCollectionItems.Ctx(ctx).Where(do.AppCollectionItems{AppId: appID}).Delete()

	// 2. 清理云存储文件（对象存储 + app_files）与前端静态托管（全部历史版本对象 + app_static_sites + 网关缓存）
	if err := appstorage.New().PurgeAppFiles(ctx, appID); err != nil {
		g.Log().Warningf(ctx, "删除应用 app_id=%d 清理云存储文件失败: %v", appID, err)
	}
	if err := staticsite.New().ClearStaticSite(ctx, appID); err != nil {
		g.Log().Warningf(ctx, "删除应用 app_id=%d 清理前端静态托管失败: %v", appID, err)
	}

	// 3. 清理独立 PostgreSQL Schema 与专属角色（先终止该角色残留连接并 DROP OWNED，确保不卡锁）
	appdata.InvalidateAppSQLCache(appID)
	dataproxy.Default().ScheduleSync()
	if appRec.EnablePostgres && appRec.PgSchemaName != "" && ws != nil {
		if err := s.pgSchemaSvc.DropWithNodeID(ctx, ws.Id, appID, appRec.PgSchemaName, appRec.PgNodeId, appRec.PgDsnCipher); err != nil {
			g.Log().Warningf(ctx, "删除应用 app_id=%d 回收独立 PG Schema(%s) 失败: %v", appID, appRec.PgSchemaName, err)
		}
	}

	// 4. 清理历史发版代码包对象、app_releases、跨节点部署、四层端口与迁移审计记录
	s.purgeAppReleaseArtifacts(ctx, appID)
	_, _ = dao.AppReleases.Ctx(ctx).Where(do.AppReleases{AppId: appID}).Delete()
	_, _ = dao.AppDeployments.Ctx(ctx).Where(do.AppDeployments{AppId: appID}).Delete()
	_, _ = dao.AppMigrations.Ctx(ctx).Where(do.AppMigrations{AppId: appID}).Delete()

	// 5. 清理加密环境变量（含 FNDECK_DATA_TOKEN）与应用级直邀协作者关系
	_, _ = dao.AppEnvs.Ctx(ctx).Where(do.AppEnvs{AppId: appID}).Delete()
	_, _ = dao.AppMembers.Ctx(ctx).Where(do.AppMembers{AppId: appID}).Delete()

	// 6. 清理自定义域名、关联 TLS 证书并广播失效多副本网关路由/SNI 缓存
	var domains []*entity.AppDomains
	if err := dao.AppDomains.Ctx(ctx).Where(do.AppDomains{AppId: appID}).Scan(&domains); err == nil {
		for _, d := range domains {
			domaintls.Delete(ctx, d.Id, d.Domain)
			clusterbus.Publish(ctx, clusterbus.TopicDomainInvalidate, d.Domain)
		}
	}
	_, _ = dao.AppDomains.Ctx(ctx).Where(do.AppDomains{AppId: appID}).Delete()

	// 7. 清理定时任务记录与系统 Redis 中的定时任务分布式锁
	var crons []*entity.AppCrons
	_ = dao.AppCrons.Ctx(ctx).Where(do.AppCrons{AppId: appID}).Scan(&crons)
	_, _ = dao.AppCrons.Ctx(ctx).Where(do.AppCrons{AppId: appID}).Delete()

	// 8. 清理该应用的独立每日防刷上限规则、终止生效中的应用套餐订阅与计费内存缓存
	_, _ = dao.BillingDailyLimits.Ctx(ctx).Where(do.BillingDailyLimits{AppId: appID}).Delete()
	_, _ = dao.AppSubscriptions.Ctx(ctx).
		Where(do.AppSubscriptions{AppId: appID, Status: billing.SubStatusActive}).
		Data(do.AppSubscriptions{Status: billing.SubStatusCancelled}).
		Update()
	billing.DefaultMeter().PurgeAppCache(appID)
	if ws != nil && ws.OwnerUserId > 0 {
		billing.DefaultMeter().InvalidateUserCache(ws.OwnerUserId)
	}

	// 9. 清理数据池路由缓存及系统 Redis 中的限流键、Cron 锁、告警冷却键
	svcDataPool.InvalidateAppCache(appID)
	purgeAppSystemRedisKeys(ctx, appID, crons)
}

// purgeAppSystemRedisKeys 清理系统 Redis 中与被删应用相关的限流、Cron 锁与告警冷却残留键。
func purgeAppSystemRedisKeys(ctx context.Context, appID int64, crons []*entity.AppCrons) {
	rdb := redisclient.Default()
	if rdb == nil {
		return
	}
	patterns := make([]string, 0, 2+len(crons))
	patterns = append(patterns,
		fmt.Sprintf("fnd:rl:{app:%d}:*", appID),
		fmt.Sprintf("fnd:alert:cd:*app:%d:*", appID),
	)
	for _, c := range crons {
		if c != nil && c.Id > 0 {
			patterns = append(patterns, fmt.Sprintf("fnd:cron:lock:%d:*", c.Id))
		}
	}
	for _, pat := range patterns {
		keys, err := redisclient.ScanKeys(ctx, rdb, pat, 500, 50)
		if err != nil || len(keys) == 0 {
			continue
		}
		_ = rdb.Unlink(ctx, keys...).Err()
	}
}
