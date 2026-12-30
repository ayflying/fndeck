package admin

import (
	"context"
	"fmt"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/admin/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	svcApp "github.com/ayflying/fndeck/server/internal/service/app"
	"github.com/ayflying/fndeck/server/internal/service/appdata"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
)

// Dashboard 汇总首页实时仪表盘所需的系统状态、节点水位、应用副本、请求趋势与近期事件。
func (s *Service) Dashboard(ctx context.Context, req *v1.DashboardReq) (*v1.DashboardRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}

	if !authUser.HasScope(consts.ScopeNodesRead) && !authUser.HasScope(consts.ScopeAppsRead) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前访问令牌缺少节点查看权限")
	}
	var wsID int64
	if wsSlug := strings.TrimSpace(req.Ws); wsSlug != "" {
		ws, _, wsErr := s.wsSvc.RequireWorkspaceRole(ctx, wsSlug, consts.WorkspaceRoleViewer, "")
		if wsErr != nil {
			return nil, wsErr
		}
		wsID = ws.Id
	} else if !authUser.AllowsWorkspace(0) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前访问令牌需要指定绑定的工作空间")
	}

	// 1. 统计当前有权访问的节点池与节点在线/水位
	res := &v1.DashboardRes{AppStatuses: make(map[string]int)}
	if err := s.dashboardResources(ctx, authUser, wsID, req, res); err != nil {
		return nil, err
	}

	// 2. 统计应用与运行副本总数
	var apps []*entity.Apps
	appModel := dao.Apps.Ctx(ctx)
	if wsID != 0 {
		appModel = appModel.Where(do.Apps{WorkspaceId: wsID})
	} else if !authUser.IsSuperAdmin() {
		// 非超管仅统计自己所属空间的应用
		var mems []*entity.WorkspaceMembers
		_ = dao.WorkspaceMembers.Ctx(ctx).Where(do.WorkspaceMembers{UserId: authUser.UserId}).Scan(&mems)
		wsIDs := make([]int64, 0, len(mems))
		for _, m := range mems {
			wsIDs = append(wsIDs, m.WorkspaceId)
		}
		if len(wsIDs) > 0 {
			appModel = appModel.WhereIn(dao.Apps.Columns().WorkspaceId, wsIDs)
		} else {
			appModel = appModel.Where("1=0")
		}
	}
	if err := appModel.Scan(&apps); err != nil {
		return nil, gerror.Wrap(err, "查询应用状态失败")
	}

	appMap := make(map[int64]*entity.Apps, len(apps))
	appIDs := make([]int64, 0, len(apps))
	var runningApps, totalReplicas int
	for _, a := range apps {
		replicas, replicasKnown := s.hub.LookupAppReplicas(a.Id)
		effStatus := svcApp.ResolveEffectiveAppStatus(a.Status, a.ActiveReleaseId, replicas, replicasKnown)
		res.AppStatuses[effStatus]++
		appMap[a.Id] = a
		appIDs = append(appIDs, a.Id)
		if effStatus == consts.AppStatusRunning {
			runningApps++
		}
		totalReplicas += replicas
	}

	// 3. 查询近期发版事件（最多 8 条）
	wsSlugByID := make(map[int64]string)
	var allWS []*entity.Workspaces
	_ = dao.Workspaces.Ctx(ctx).Scan(&allWS)
	for _, w := range allWS {
		wsSlugByID[w.Id] = w.Slug
	}

	events := make([]v1.DashboardRecentEvent, 0, 8)
	if len(appIDs) > 0 {
		var rels []*entity.AppReleases
		_ = dao.AppReleases.Ctx(ctx).
			WhereIn(dao.AppReleases.Columns().AppId, appIDs).
			OrderDesc(dao.AppReleases.Columns().Id).
			Limit(8).
			Scan(&rels)
		for _, r := range rels {
			a := appMap[r.AppId]
			if a == nil {
				continue
			}
			detail := r.Note
			if detail == "" {
				detail = fmt.Sprintf("轨道 %s · v%d", r.Mode, r.VersionNo)
			}
			events = append(events, v1.DashboardRecentEvent{
				Time:      formatTime(r.CreatedAt),
				Kind:      "release",
				Title:     fmt.Sprintf("%s v%d 发布", a.Slug, r.VersionNo),
				Detail:    detail,
				Status:    r.Status,
				Workspace: wsSlugByID[a.WorkspaceId],
				App:       a.Slug,
				AppId:     a.Id,
			})
		}
	}

	minutes := req.Minutes
	if minutes <= 0 {
		minutes = 60
	}
	otlpCfg := telemetry.Default().CurrentConfig()

	res.Version = consts.CurrentVersion()
	res.HubMode = s.hub.HubMode()
	res.KVBackend = appdata.DefaultKVStore().Backend()
	res.ArtifactBackend = artifact.DefaultStore().Backend()
	res.OTLPEnabled = telemetry.Default().Enabled()
	res.OTLPExternalURLTpl = otlpCfg.ExternalURLTpl
	res.RunningApps = runningApps
	res.TotalApps = len(apps)
	res.TotalReplicas = totalReplicas
	res.Traffic = telemetry.Default().Snapshot(minutes)
	res.RecentEvents = events
	return res, nil
}
