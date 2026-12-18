package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	v1 "github.com/ayflying/fndeck/server/api/admin/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/appdata"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	svcNode "github.com/ayflying/fndeck/server/internal/service/node"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
)

// Dashboard 汇总首页实时仪表盘所需的系统状态、节点水位、应用副本、请求趋势与近期事件。
func (s *Service) Dashboard(ctx context.Context, req *v1.DashboardReq) (*v1.DashboardRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}

	var targetWS *entity.Workspaces
	if wsSlug := strings.TrimSpace(req.Ws); wsSlug != "" {
		ws, _, wsErr := s.wsSvc.RequireWorkspaceRole(ctx, wsSlug, consts.WorkspaceRoleViewer, "")
		if wsErr == nil {
			targetWS = ws
		}
	}

	// 1. 统计当前有权访问的节点池与节点在线/水位
	var pools []*entity.NodePools
	_ = dao.NodePools.Ctx(ctx).Scan(&pools)
	var nodes []*entity.Nodes
	_ = dao.Nodes.Ctx(ctx).Scan(&nodes)

	nodesByPool := make(map[int64][]*entity.Nodes)
	for _, n := range nodes {
		nodesByPool[n.PoolId] = append(nodesByPool[n.PoolId], n)
	}

	var (
		wsID          int64
		poolSummaries = make([]v1.DashboardPoolSummary, 0, len(pools))
		onlineTotal   int
		nodeTotal     int
		k3sOnline     int
		dockerOnline  int
	)
	if targetWS != nil {
		wsID = targetWS.Id
	}
	for _, p := range pools {
		if !svcNode.CanAccessPool(authUser, p, wsID) {
			continue
		}
		pNodes := nodesByPool[p.Id]
		var (
			pOnline int
			cpuSum  float64
			memSum  float64
			mCnt    int
		)
		for _, n := range pNodes {
			nodeTotal++
			isOn := n.Status == consts.NodeStatusOnline && s.hub.IsOnline(n.NodeUid)
			if isOn {
				pOnline++
				onlineTotal++
				if p.DriverType == consts.DriverK3sKnative {
					k3sOnline++
				} else {
					dockerOnline++
				}
			}
			if n.MetricsJson != "" {
				var m struct {
					CPUPercent float64 `json:"cpu_percent"`
					MemPercent float64 `json:"mem_percent"`
				}
				if json.Unmarshal([]byte(n.MetricsJson), &m) == nil && (m.CPUPercent > 0 || m.MemPercent > 0) {
					cpuSum += m.CPUPercent
					memSum += m.MemPercent
					mCnt++
				}
			}
		}
		avgCPU, avgMem := 0.0, 0.0
		if mCnt > 0 {
			avgCPU = float64(int(cpuSum/float64(mCnt)*10+0.5)) / 10
			avgMem = float64(int(memSum/float64(mCnt)*10+0.5)) / 10
		}
		poolSummaries = append(poolSummaries, v1.DashboardPoolSummary{
			Id:          p.Id,
			Slug:        p.Slug,
			Name:        p.Name,
			DriverType:  p.DriverType,
			OnlineNodes: pOnline,
			TotalNodes:  len(pNodes),
			AvgCPUPct:   avgCPU,
			AvgMemPct:   avgMem,
		})
	}

	// 2. 统计应用与运行副本总数
	var apps []*entity.Apps
	appModel := dao.Apps.Ctx(ctx)
	if targetWS != nil {
		appModel = appModel.Where(do.Apps{WorkspaceId: targetWS.Id})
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
	_ = appModel.Scan(&apps)

	appMap := make(map[int64]*entity.Apps, len(apps))
	appIDs := make([]int64, 0, len(apps))
	var runningApps, totalReplicas int
	for _, a := range apps {
		appMap[a.Id] = a
		appIDs = append(appIDs, a.Id)
		if a.Status == consts.AppStatusRunning {
			runningApps++
		}
		totalReplicas += s.hub.GetAppReplicas(a.Id)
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
			})
		}
	}

	minutes := req.Minutes
	if minutes <= 0 {
		minutes = 60
	}
	otlpCfg := telemetry.Default().CurrentConfig()

	return &v1.DashboardRes{
		Version:            consts.CurrentVersion(),
		HubMode:            s.hub.HubMode(),
		KVBackend:          appdata.DefaultKVStore().Backend(),
		ArtifactBackend:    artifact.DefaultStore().Backend(),
		OTLPEnabled:        telemetry.Default().Enabled(),
		OTLPExternalURLTpl: otlpCfg.ExternalURLTpl,
		OnlineNodes:        onlineTotal,
		TotalNodes:         nodeTotal,
		K3sOnlineNodes:     k3sOnline,
		DockerOnlineNodes:  dockerOnline,
		RunningApps:        runningApps,
		TotalApps:          len(apps),
		TotalReplicas:      totalReplicas,
		Traffic:            telemetry.Default().Snapshot(minutes),
		Pools:              poolSummaries,
		RecentEvents:       events,
	}, nil
}
