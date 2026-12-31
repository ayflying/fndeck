package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/dataproxy"
	"github.com/ayflying/fndeck/server/internal/service/pgschema"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// DeployCode 打包并发布热加载代码版本，如目标节点在线则立即通过加密隧道下发生效。
func (s *Service) DeployCode(ctx context.Context, req *v1.DeployCodeReq) (*v1.DeployRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	if appRec.Mode != consts.AppModeCode {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "当前应用为镜像轨道，请改用 deploy_image 发布")
	}
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}

	nextVer := s.nextVersionNo(ctx, appRec.Id)
	var (
		bundle          *artifact.BundleResult
		cleanupRelPaths []string
	)
	uid := strings.TrimSpace(req.UploadId)
	if uid == "" && len(req.FileUploads) == 0 {
		if len(req.Files) == 0 {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "请提供 files 代码文件映射、file_uploads 分片文件映射，或先调用 prepare_deploy_upload(target=\"code\") 上传归档后传入 upload_id")
		}
		bundle, err = s.artifactSvc.SaveCodeBundle(appRec.Id, nextVer, appRec.Runtime, req.Files, req.Dependencies, req.Entry)
	} else {
		merged := make(map[string][]byte, len(req.Files)+len(req.FileUploads))
		if uid != "" {
			rawArchive, relPath, loadErr := s.artifactSvc.LoadUploadedArchive(ctx, appRec.Id, artifact.UploadTargetCode, uid)
			if loadErr != nil {
				return nil, loadErr
			}
			cleanupRelPaths = append(cleanupRelPaths, relPath)
			extracted, extErr := artifact.ExtractArchiveFiles(rawArchive, true, req.Entry)
			if extErr != nil {
				return nil, extErr
			}
			for rel, data := range extracted {
				merged[rel] = data
			}
		}
		for k, v := range req.Files {
			decoded, decErr := artifact.DecodeInlineFileContent(k, v)
			if decErr != nil {
				return nil, decErr
			}
			merged[k] = decoded
		}
		for rawPath, fileUploadID := range req.FileUploads {
			fuid := strings.TrimSpace(fileUploadID)
			if fuid == "" {
				return nil, gerror.NewCodef(gcode.CodeValidationFailed, "file_uploads[%q] 对应的 upload_id 不能为空", rawPath)
			}
			rawFile, relPath, loadErr := s.artifactSvc.LoadUploadedArchive(ctx, appRec.Id, artifact.UploadTargetFile, fuid)
			if loadErr != nil {
				return nil, gerror.Wrapf(loadErr, "读取分片上传文件 %q 失败", rawPath)
			}
			cleanupRelPaths = append(cleanupRelPaths, relPath)
			merged[rawPath] = rawFile
		}
		if len(merged) == 0 {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "代码文件映射不能为空")
		}
		bundle, err = s.artifactSvc.SaveCodeBundleBytes(appRec.Id, nextVer, appRec.Runtime, merged, req.Dependencies, req.Entry)
	}
	if err != nil {
		return nil, err
	}
	// 归档与分片文件已安全提取并生成正式版本包，立即焚毁临时上传对象不留垃圾
	for _, rel := range cleanupRelPaths {
		s.artifactSvc.DeleteUploadedArchive(ctx, rel)
	}

	releaseID, err := dao.AppReleases.Ctx(ctx).Data(do.AppReleases{
		AppId:          appRec.Id,
		VersionNo:      nextVer,
		Mode:           consts.AppModeCode,
		ArtifactPath:   bundle.RelPath,
		ArtifactSha256: bundle.SHA256,
		DepsHash:       bundle.DepsHash,
		EntryPoint:     bundle.EntryFile,
		ContainerPort:  8080,
		Status:         consts.ReleaseStatusPending,
		Note:           strings.TrimSpace(req.Note),
		CreatedBy:      authUser.UserId,
	}).InsertAndGetId()
	if err != nil {
		return nil, gerror.Wrap(err, "创建代码发布版本记录失败")
	}

	return s.activateRelease(ctx, ws, appRec, releaseID, nil, false)
}

// DeployImage 提交自定义 OCI 容器镜像发布。
func (s *Service) DeployImage(ctx context.Context, req *v1.DeployImageReq) (*v1.DeployRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	if appRec.Mode != consts.AppModeImage {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "当前应用为代码热加载轨道，请改用 deploy_code 发布")
	}
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}

	port := req.Port
	if port <= 0 {
		port = 8080
	}
	rawRoutes := make([]tunnel.PortRoute, 0, len(req.PortRoutes))
	for _, r := range req.PortRoutes {
		rawRoutes = append(rawRoutes, tunnel.PortRoute{
			Path: r.Path,
			Port: r.Port,
		})
	}
	normRoutes, err := tunnel.NormalizePortRoutes(rawRoutes)
	if err != nil {
		return nil, err
	}
	portRoutesJSON := tunnel.MarshalPortRoutesJSON(normRoutes)
	commandJSON := ""
	if len(req.Command) > 0 {
		if b, mErr := json.Marshal(req.Command); mErr == nil {
			commandJSON = string(b)
		}
	}
	nextVer := s.nextVersionNo(ctx, appRec.Id)
	releaseID, err := dao.AppReleases.Ctx(ctx).Data(do.AppReleases{
		AppId:          appRec.Id,
		VersionNo:      nextVer,
		Mode:           consts.AppModeImage,
		ImageRef:       strings.TrimSpace(req.Image),
		ContainerPort:  port,
		CommandJson:    commandJSON,
		PortRoutesJson: portRoutesJSON,
		Status:         consts.ReleaseStatusPending,
		Note:           strings.TrimSpace(req.Note),
		CreatedBy:      authUser.UserId,
	}).InsertAndGetId()
	if err != nil {
		return nil, gerror.Wrap(err, "创建镜像发布版本记录失败")
	}

	return s.activateRelease(ctx, ws, appRec, releaseID, req.Command, true)
}

// Rollback 将应用回滚至指定版本或上一个历史版本。
func (s *Service) Rollback(ctx context.Context, req *v1.RollbackReq) (*v1.RollbackRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}

	var target *entity.AppReleases
	if req.ReleaseId > 0 {
		err = dao.AppReleases.Ctx(ctx).Where(do.AppReleases{Id: req.ReleaseId, AppId: appRec.Id}).Scan(&target)
	} else {
		var list []*entity.AppReleases
		err = dao.AppReleases.Ctx(ctx).
			Where(do.AppReleases{AppId: appRec.Id}).
			OrderDesc(dao.AppReleases.Columns().VersionNo).
			Limit(5).
			Scan(&list)
		for _, r := range list {
			if r.Id != appRec.ActiveReleaseId && r.Status != consts.ReleaseStatusFailed {
				target = r
				break
			}
		}
	}
	if err != nil {
		return nil, gerror.Wrap(err, "查询目标回滚版本失败")
	}
	if target == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "未找到可回滚的历史版本")
	}

	res, err := s.activateRelease(ctx, ws, appRec, target.Id, nil, false)
	if err != nil {
		return nil, err
	}
	return &v1.RollbackRes{
		ActiveReleaseId: res.Release.Id,
		Status:          res.Release.Status,
	}, nil
}

// Logs 拉取应用的运行日志或发版装包日志，并对所有加密环境变量明文自动脱敏。
func (s *Service) Logs(ctx context.Context, req *v1.LogsReq) (*v1.LogsRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeLogsRead)
	if err != nil {
		return nil, err
	}

	logType := req.Type
	if logType == "" {
		logType = "runtime"
	}
	limit := req.Lines
	if limit <= 0 {
		limit = 100
	}

	var rawLines []string
	if logType == "build" {
		var rel *entity.AppReleases
		if appRec.ActiveReleaseId > 0 {
			_ = dao.AppReleases.Ctx(ctx).Where(do.AppReleases{Id: appRec.ActiveReleaseId}).Scan(&rel)
		} else {
			_ = dao.AppReleases.Ctx(ctx).Where(do.AppReleases{AppId: appRec.Id}).OrderDesc(dao.AppReleases.Columns().VersionNo).Limit(1).Scan(&rel)
		}
		if rel != nil && rel.BuildLogs != "" {
			rawLines = strings.Split(strings.TrimRight(rel.BuildLogs, "\n"), "\n")
		}
	} else {
		filterNodeUID := strings.TrimSpace(req.NodeUid)
		filterInstance := strings.TrimSpace(req.Instance)
		targetNodes := make([]*entity.Nodes, 0, 2)
		var deps []*entity.AppDeployments
		_ = dao.AppDeployments.Ctx(ctx).Where(do.AppDeployments{AppId: appRec.Id}).OrderAsc(dao.AppDeployments.Columns().Id).Scan(&deps)
		seenNode := make(map[int64]bool)
		for _, dep := range deps {
			if n := s.getNodeByID(ctx, dep.NodeId); n != nil && !seenNode[n.Id] {
				if filterNodeUID != "" && n.NodeUid != filterNodeUID {
					continue
				}
				seenNode[n.Id] = true
				targetNodes = append(targetNodes, n)
			}
		}
		if len(targetNodes) == 0 && appRec.AssignedNodeId > 0 {
			if n := s.getNodeByID(ctx, appRec.AssignedNodeId); n != nil && (filterNodeUID == "" || n.NodeUid == filterNodeUID) {
				targetNodes = append(targetNodes, n)
			}
		}
		perNodeLimit := limit
		if len(targetNodes) > 1 {
			perNodeLimit = max(20, limit/len(targetNodes))
		}
		for _, n := range targetNodes {
			if !s.hub.IsOnline(n.NodeUid) {
				continue
			}
			var res tunnel.GetLogsResult
			callErr := s.hub.CallControl(ctx, n.NodeUid, tunnel.CmdGetLogs, tunnel.GetLogsRequest{
				AppID:         appRec.Id,
				WorkspaceSlug: ws.Slug,
				AppSlug:       appRec.Slug,
				Lines:         perNodeLimit,
				Instance:      filterInstance,
			}, &res)
			if callErr == nil {
				for _, ln := range res.Lines {
					if len(targetNodes) > 1 {
						rawLines = append(rawLines, "["+n.Name+"] "+ln)
					} else {
						rawLines = append(rawLines, ln)
					}
				}
			}
		}
	}

	secrets := s.loadSecretValues(ctx, appRec.Id, appRec.PgDsnCipher)
	sanitized := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		sanitized = append(sanitized, maskSecrets(line, secrets))
	}
	if len(sanitized) > limit {
		sanitized = sanitized[len(sanitized)-limit:]
	}
	return &v1.LogsRes{
		Type:  logType,
		Lines: sanitized,
	}, nil
}

// AccessStats 查询已授权应用的费用去向与访问分析（直接由 OpenObserve SQL 聚合返回，服务端强制隔离租户）。
func (s *Service) AccessStats(ctx context.Context, req *v1.AccessStatsReq) (*v1.AccessStatsRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeLogsRead)
	if err != nil {
		return nil, err
	}
	analysis, err := telemetry.Default().QueryAppAnalysis(ctx, ws.Slug, appRec.Slug, ws.OwnerUserId, appRec.Id, req.Range, req.Minutes)
	if err != nil {
		return nil, err
	}
	return &v1.AccessStatsRes{Stats: analysis}, nil
}

// AccessLogs 查询已授权应用的历史扣费与访问明细，查询条件由服务端强制绑定应用身份。
func (s *Service) AccessLogs(ctx context.Context, req *v1.AccessLogsReq) (*v1.AccessLogsRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeLogsRead)
	if err != nil {
		return nil, err
	}
	_, from, to, _ := telemetry.ResolveTimeRange(req.Range, 0)
	if strings.TrimSpace(req.To) != "" {
		if parsed, parseErr := time.Parse(time.RFC3339, req.To); parseErr == nil {
			to = parsed
		}
	}
	if strings.TrimSpace(req.From) != "" {
		if parsed, parseErr := time.Parse(time.RFC3339, req.From); parseErr == nil {
			from = parsed
		}
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 50
	}
	items, err := telemetry.Default().QueryAccessLogs(ctx, telemetry.AccessLogQuery{
		UserID:      ws.OwnerUserId,
		WorkspaceID: ws.Id,
		AppID:       appRec.Id,
		Workspace:   ws.Slug,
		App:         appRec.Slug,
		Category:    req.Category,
		StatusGroup: req.StatusGroup,
		Keyword:     req.Keyword,
		From:        from,
		To:          to,
		Limit:       limit,
		Offset:      req.Offset,
	})
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		out = append(out, map[string]any(item))
	}
	return &v1.AccessLogsRes{Items: out}, nil
}

func (s *Service) activateRelease(ctx context.Context, ws *entity.Workspaces, appRec *entity.Apps, releaseID int64, command []string, pullAlways bool) (*v1.DeployRes, error) {
	var rel *entity.AppReleases
	if err := dao.AppReleases.Ctx(ctx).Where(do.AppReleases{Id: releaseID}).Scan(&rel); err != nil || rel == nil {
		return nil, gerror.New("加载发布版本记录失败")
	}

	// 确保应用已绑定节点池中可用节点
	if appRec.AssignedNodeId <= 0 {
		if selected, selErr := s.nodeSvc.SelectOnlineNode(ctx, appRec.PoolId); selErr == nil && selected != nil {
			appRec.AssignedNodeId = selected.Id
			_, _ = dao.Apps.Ctx(ctx).Where(do.Apps{Id: appRec.Id}).Data(do.Apps{AssignedNodeId: selected.Id}).Update()
		}
	}

	applyRes, dispatchErr := s.dispatchReleaseToDeploymentsWithOpts(ctx, ws, appRec, rel, command, pullAlways)
	var (
		relStatus    = consts.ReleaseStatusActive
		appStatus    = consts.AppStatusRunning
		depsCacheHit = false
		buildLogs    = ""
	)
	if dispatchErr != nil {
		relStatus = consts.ReleaseStatusFailed
		// 零停机状态保护：若应用已有正在服务的旧版本（ActiveReleaseId > 0），本次滚动更新失败时旧容器并未停机，
		// 必须保留应用原有正常状态（running/sleeping），仅在首次发布失败时才将应用标记为 error。
		if appRec.ActiveReleaseId > 0 && (appRec.Status == consts.AppStatusRunning || appRec.Status == consts.AppStatusSleeping) {
			appStatus = appRec.Status
		} else {
			appStatus = consts.AppStatusError
		}
		if applyRes != nil && strings.TrimSpace(applyRes.BuildLogs) != "" {
			buildLogs = applyRes.BuildLogs + "\n" + dispatchErr.Error()
		} else {
			buildLogs = dispatchErr.Error()
		}
	} else if applyRes != nil {
		depsCacheHit = applyRes.DepsCacheHit
		buildLogs = applyRes.BuildLogs
		if applyRes.Status != "" {
			appStatus = applyRes.Status
		}
	}

	if relStatus == consts.ReleaseStatusActive && appRec.ActiveReleaseId > 0 && appRec.ActiveReleaseId != rel.Id {
		_, _ = dao.AppReleases.Ctx(ctx).
			Where(do.AppReleases{Id: appRec.ActiveReleaseId}).
			Data(do.AppReleases{Status: consts.ReleaseStatusSuperseded}).
			Update()
	}

	_, _ = dao.AppReleases.Ctx(ctx).
		Where(do.AppReleases{Id: rel.Id}).
		Data(do.AppReleases{
			Status:    relStatus,
			BuildLogs: buildLogs,
		}).Update()

	updateApp := do.Apps{Status: appStatus}
	nextActiveID := appRec.ActiveReleaseId
	if relStatus == consts.ReleaseStatusActive {
		updateApp.ActiveReleaseId = rel.Id
		nextActiveID = rel.Id
	}
	_, _ = dao.Apps.Ctx(ctx).Where(do.Apps{Id: appRec.Id}).Data(updateApp).Update()
	if relStatus == consts.ReleaseStatusActive {
		// 版本切换成功后立刻通知边缘网关刷新路由快照（同步最新 ActiveReleaseID 与多端口路径表）
		tunnel.DefaultGatewayHub().ScheduleSnapshotBroadcast()
	}

	// 每次发布落库后自动按上限裁剪旧历史版本与对应代码包，最多保留最近 5 个版本
	s.pruneOldReleases(ctx, appRec.Id, nextActiveID)

	if dispatchErr != nil {
		return nil, dispatchErr
	}
	rel.Status = relStatus
	return &v1.DeployRes{
		Release:      toReleaseItem(rel),
		Url:          BuildAppURL(ws.Slug, appRec.Slug),
		DepsCacheHit: depsCacheHit,
		BuildLogs:    buildLogs,
	}, nil
}

func (s *Service) dispatchReleaseToNode(ctx context.Context, ws *entity.Workspaces, appRec *entity.Apps, rel *entity.AppReleases) (*tunnel.ApplyReleaseResult, error) {
	return s.dispatchReleaseToNodeWithCmd(ctx, ws, appRec, rel, nil)
}

func (s *Service) dispatchReleaseToNodeWithCmd(ctx context.Context, ws *entity.Workspaces, appRec *entity.Apps, rel *entity.AppReleases, command []string) (*tunnel.ApplyReleaseResult, error) {
	return s.dispatchReleaseToNodeWithOpts(ctx, ws, appRec, rel, command, false)
}

func (s *Service) dispatchReleaseToNodeWithOpts(ctx context.Context, ws *entity.Workspaces, appRec *entity.Apps, rel *entity.AppReleases, command []string, pullAlways bool) (*tunnel.ApplyReleaseResult, error) {
	targetNode := s.getNodeByID(ctx, appRec.AssignedNodeId)
	// 若尚未分配节点或当前绑定节点已离线，自动切往同节点池内负载最低的在线节点，确保发版不因单节点掉线卡死
	if targetNode == nil || !s.hub.IsOnline(targetNode.NodeUid) {
		excludeID := int64(0)
		if targetNode != nil {
			excludeID = targetNode.Id
		}
		nextNode, selErr := s.nodeSvc.SelectBestOnlineNode(ctx, appRec.PoolId, excludeID, true)
		if selErr == nil && nextNode != nil {
			if targetNode != nil && targetNode.NodeUid != "" {
				recordStaleCleanup(targetNode.NodeUid, staleAppCleanup{
					AppID:         appRec.Id,
					WorkspaceSlug: ws.Slug,
					AppSlug:       appRec.Slug,
				})
			}
			targetNode = nextNode
			appRec.AssignedNodeId = nextNode.Id
			_, _ = dao.Apps.Ctx(ctx).
				Where(do.Apps{Id: appRec.Id}).
				Data(do.Apps{AssignedNodeId: nextNode.Id}).Update()
		}
	}
	if targetNode == nil || !s.hub.IsOnline(targetNode.NodeUid) {
		return &tunnel.ApplyReleaseResult{
			Status:    consts.AppStatusSleeping,
			BuildLogs: "节点池当前无在线节点，版本已保存等待节点上线后自动恢复",
		}, nil
	}
	scaleCfg := parseScaleConfig(appRec.ScaleConfigJson, targetNode.DriverType)
	return s.dispatchReleaseToSpecificNodeWithOpts(ctx, ws, appRec, rel, targetNode, command, scaleCfg.MinScale, scaleCfg.MaxScale, pullAlways)
}

func (s *Service) dispatchReleaseToSpecificNode(ctx context.Context, ws *entity.Workspaces, appRec *entity.Apps, rel *entity.AppReleases, targetNode *entity.Nodes, command []string) (*tunnel.ApplyReleaseResult, error) {
	scaleCfg := parseScaleConfig(appRec.ScaleConfigJson, targetNode.DriverType)
	return s.dispatchReleaseToSpecificNodeWithScale(ctx, ws, appRec, rel, targetNode, command, scaleCfg.MinScale, scaleCfg.MaxScale)
}

func (s *Service) dispatchReleaseToSpecificNodeWithScale(
	ctx context.Context,
	ws *entity.Workspaces,
	appRec *entity.Apps,
	rel *entity.AppReleases,
	targetNode *entity.Nodes,
	command []string,
	minScale int,
	maxScale int,
) (*tunnel.ApplyReleaseResult, error) {
	return s.dispatchReleaseToSpecificNodeWithOpts(ctx, ws, appRec, rel, targetNode, command, minScale, maxScale, false)
}

func (s *Service) dispatchReleaseToSpecificNodeWithOpts(
	ctx context.Context,
	ws *entity.Workspaces,
	appRec *entity.Apps,
	rel *entity.AppReleases,
	targetNode *entity.Nodes,
	command []string,
	minScale int,
	maxScale int,
	pullAlways bool,
) (*tunnel.ApplyReleaseResult, error) {
	scaleCfg := parseScaleConfig(appRec.ScaleConfigJson, targetNode.DriverType)
	dataEP := dataproxy.Default().ResolveAppDataEndpoints(ctx, appRec)
	if appRec.EnablePostgres && (dataEP.PGHost == "" || dataEP.PGPort <= 0) {
		g.Log().Warningf(ctx, "下发应用 %s/%s (app_id=%d, node=%s) 时暂未解析到在线 PG 线协议代理（将暂缺 DATABASE_URL，待数据代理恢复后自动自愈刷新）",
			ws.Slug, appRec.Slug, appRec.Id, targetNode.NodeUid)
	}
	envVars := s.buildRuntimeEnvMap(ctx, ws, appRec, rel, dataEP)
	allowedEgress := collectControlledEgressEndpoints(dataEP)
	dataEPSummary := dataEP.Summary()

	artifactURL := ""
	if rel.ArtifactPath != "" {
		exp, sig := artifact.SignDownloadPath(rel.ArtifactPath, 30*time.Minute)
		hubInternalURL := artifactDownloadBaseURL()
		artifactURL = fmt.Sprintf("%s/internal/artifacts/download?path=%s&expires=%d&sig=%s",
			hubInternalURL, url.QueryEscape(rel.ArtifactPath), exp, sig)
	}

	// 若调用方未显式传入覆盖命令（如重启恢复、回滚、故障转移或迁移场景），自动回填版本表持久化的自定义镜像启动命令
	if len(command) == 0 && strings.TrimSpace(rel.CommandJson) != "" {
		var savedCmd []string
		if json.Unmarshal([]byte(rel.CommandJson), &savedCmd) == nil && len(savedCmd) > 0 {
			command = savedCmd
		}
	}
	spec := tunnel.ReleaseSpec{
		AppID:          appRec.Id,
		WorkspaceSlug:  ws.Slug,
		AppSlug:        appRec.Slug,
		ReleaseID:      rel.Id,
		VersionNo:      rel.VersionNo,
		Mode:           rel.Mode,
		Runtime:        appRec.Runtime,
		ArtifactURL:    artifactURL,
		ArtifactSHA256: strings.TrimSpace(rel.ArtifactSha256),
		DepsHash:       strings.TrimSpace(rel.DepsHash),
		EntryPoint:     rel.EntryPoint,
		ImageRef:       rel.ImageRef,
		PullAlways:     pullAlways && rel.Mode == consts.AppModeImage,
		ContainerPort:  rel.ContainerPort,
		PortRoutes:     tunnel.ParsePortRoutesJSON(rel.PortRoutesJson),
		Command:        command,
		EnvVars:        envVars,
		MinScale:       minScale,
		MaxScale:       maxScale,
		Concurrency:    scaleCfg.Concurrency,
		IdleTimeoutSec: scaleCfg.IdleTimeout,
		CPUCores:               scaleCfg.CPUCores,
		MemoryMB:               scaleCfg.MemoryMB,
		TimeoutSec:             scaleCfg.TimeoutSec,
		DrainGraceSec:          scaleCfg.DrainGraceSec,
		AllowedEgressEndpoints: allowedEgress,
		DataEndpointsSummary:   dataEPSummary,
	}

	// 首次发布可能触发运行时镜像自动拉取与依赖安装，放宽控制流超时至 4 分钟避免 30 秒默认超时中断
	applyCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()

	var res tunnel.ApplyReleaseResult
	if err := s.hub.CallControl(applyCtx, targetNode.NodeUid, tunnel.CmdApplyRelease, spec, &res); err != nil {
		return nil, err
	}
	s.hub.MarkAppHostedWithDataEndpoints(targetNode.NodeUid, appRec.Id, dataEPSummary)
	return &res, nil
}

func (s *Service) buildRuntimeEnvMap(ctx context.Context, ws *entity.Workspaces, appRec *entity.Apps, rel *entity.AppReleases, dataEP dataproxy.AppDataEndpoints) map[string]string {
	userVars := make(map[string]string)
	var dataToken string
	// 1. 先加载用户自定义环境变量与平台内部落盘的 FNDECK_DATA_TOKEN（绝不允许用户覆盖系统保留键）
	var envs []*entity.AppEnvs
	_ = dao.AppEnvs.Ctx(ctx).Where(do.AppEnvs{AppId: appRec.Id}).Scan(&envs)
	for _, e := range envs {
		plain, err := crypto.DecryptSecret(e.EnvValueCipher)
		if err != nil {
			continue
		}
		if e.EnvKey == "FNDECK_DATA_TOKEN" {
			dataToken = strings.TrimSpace(plain)
			continue
		}
		if IsReservedRuntimeEnvKey(e.EnvKey) {
			continue
		}
		userVars[e.EnvKey] = plain
	}

	// 2. 构造系统保留变量：同时提供两套纯代理接入方式，底层真实 PG/Redis 端口与密码永不暴露：
	//    方式 A（HTTP 代理）：FNDECK_DATA_URL（优先指向就近 Agent :18081，无则回退 Hub）+ FNDECK_DATA_TOKEN；
	//    方式 B（原生线协议代理）：DATABASE_URL + FNDECK_PG_*（指向就近 Agent :15432）与 REDIS_URL + FNDECK_REDIS_*（指向就近 Agent :16379）。
	dataBaseURL := artifactDownloadBaseURL()
	if dataEP.HTTPBaseURL != "" {
		dataBaseURL = dataEP.HTTPBaseURL
	}
	if dataEP.HasAnyProxy() {
		dataproxy.Default().ScheduleSync()
	}
	sysVars := map[string]string{
		"PORT":                fmt.Sprintf("%d", rel.ContainerPort),
		"FNDECK_APP_ID":       fmt.Sprintf("%d", appRec.Id),
		"FNDECK_RELEASE_ID":   fmt.Sprintf("%d", rel.Id),
		"FNDECK_WORKSPACE_ID": fmt.Sprintf("%d", ws.Id),
		"FNDECK_DATA_URL":     dataBaseURL + "/data/v1",
	}
	if dataToken != "" {
		sysVars["FNDECK_DATA_TOKEN"] = dataToken
	}

	if appRec.EnablePostgres && dataEP.PGHost != "" && dataEP.PGPort > 0 && dataToken != "" {
		pgUser := pgschema.RoleNameForApp(ws.Id, appRec.Id)
		pgDB := strings.TrimSpace(appRec.PgSchemaName)
		if pgDB == "" {
			pgDB = pgUser
		}
		pgPortStr := strconv.Itoa(dataEP.PGPort)
		sysVars["DATABASE_URL"] = fmt.Sprintf("postgres://%s:%s@%s/%s?sslmode=disable",
			url.PathEscape(pgUser), url.QueryEscape(dataToken), net.JoinHostPort(dataEP.PGHost, pgPortStr), url.PathEscape(pgDB))
		sysVars["FNDECK_PG_HOST"] = dataEP.PGHost
		sysVars["FNDECK_PG_PORT"] = pgPortStr
		sysVars["FNDECK_PG_USER"] = pgUser
		sysVars["FNDECK_PG_PASS"] = dataToken
		sysVars["FNDECK_PG_DATABASE"] = pgDB
		sysVars["FNDECK_PG_SCHEMA"] = pgDB
	}
	if dataEP.RedisHost != "" && dataEP.RedisPort > 0 && dataToken != "" {
		rdPortStr := strconv.Itoa(dataEP.RedisPort)
		sysVars["REDIS_URL"] = fmt.Sprintf("redis://:%s@%s/0",
			url.QueryEscape(dataToken), net.JoinHostPort(dataEP.RedisHost, rdPortStr))
		sysVars["FNDECK_REDIS_HOST"] = dataEP.RedisHost
		sysVars["FNDECK_REDIS_PORT"] = rdPortStr
		sysVars["FNDECK_REDIS_PASS"] = dataToken
		sysVars["FNDECK_REDIS_DB"] = "0"
	}

	// 3. 展开用户自定义环境变量中的 ${VAR} 占位符（支持设置别名如 DB_HOST=${FNDECK_PG_HOST} 或自定义拼接格式），
	//    并保证系统变量始终不可被用户变量覆盖。
	return expandUserEnvTemplates(sysVars, userVars)
}

// collectControlledEgressEndpoints 收集该应用需要写入宿主机 DOCKER-USER 出网白名单的平台受控 Agent 代理端点。
// 严禁放行底层真实 PG/Redis 端口，仅放行托管数据节点 Agent 的线协议代理端口（:15432 / :16379）；HTTP 代理端口由 FNDECK_DATA_URL 自动放行。
func collectControlledEgressEndpoints(dataEP dataproxy.AppDataEndpoints) []string {
	var out []string
	seen := make(map[string]struct{}, 2)
	add := func(host string, port int) {
		host = strings.TrimSpace(host)
		if host == "" || port <= 0 || port > 65535 {
			return
		}
		ep := net.JoinHostPort(host, strconv.Itoa(port))
		if _, dup := seen[ep]; !dup {
			seen[ep] = struct{}{}
			out = append(out, ep)
		}
	}
	add(dataEP.PGHost, dataEP.PGPort)
	add(dataEP.RedisHost, dataEP.RedisPort)
	return out
}

// extractHostPortsFromDSN 从单节点或多节点逗号分隔 DSN（如 Redis Cluster：redis://:pass@10.7.107.102:16380,10.7.166.87:16380
// 或 redis://h1:6379,redis://h2:6379）中解析全部 host:port 端点，确保集群所有分片均被写入容器防火墙放行白名单。
func extractHostPortsFromDSN(raw string, defaultPort int) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	add := func(host, port string) {
		host = strings.TrimSpace(host)
		if host == "" {
			return
		}
		if port == "" && defaultPort > 0 {
			port = fmt.Sprintf("%d", defaultPort)
		}
		if port == "" {
			return
		}
		ep := net.JoinHostPort(host, port)
		if _, dup := seen[ep]; !dup {
			seen[ep] = struct{}{}
			out = append(out, ep)
		}
	}

	// 按逗号切分，兼容 "redis://h1:6379,redis://h2:6379" 以及 "redis://:pass@10.0.0.1:6380,10.0.0.2:6380/0"
	for _, part := range strings.Split(raw, ",") {
		item := strings.TrimSpace(part)
		if item == "" {
			continue
		}
		// 去掉末尾路径/查询参数（如第二段可能是 "10.7.166.87:16380/0"）
		if !strings.Contains(item, "://") {
			if idx := strings.IndexAny(item, "/?"); idx >= 0 {
				item = item[:idx]
			}
			if at := strings.LastIndex(item, "@"); at >= 0 {
				item = item[at+1:]
			}
			if h, p, err := net.SplitHostPort(item); err == nil {
				add(h, p)
			} else {
				add(strings.Trim(item, "[]"), "")
			}
			continue
		}
		u, err := url.Parse(item)
		if err != nil {
			continue
		}
		add(u.Hostname(), u.Port())
	}
	return out
}

// artifactDownloadBaseURL 返回 Agent、Knative 与应用容器访问 Hub 的基准 HTTP 地址。
// 优先级：显式可直连内网/P2P 地址（FNDECK_HUB_INTERNAL_URL，排除仅容器网络有效的 hub 别名）
// 或公网入口（FNDECK_HUB_PUBLIC_URL / FNDECK_PUBLIC_URL）> 按 FNDECK_PUBLIC_SCHEME 拼接的泛域名。
// 注意：Docker Agent 侧还会优先基于自身已连通的 FNDECK_HUB_WS_URL 推导直连 HTTP 地址，绕开慢速公网转发。
func artifactDownloadBaseURL() string {
	// 若显式配置了可跨主机直连的 P2P/内网地址（如 http://10.7.122.184:18000），优先走内网避免绕行公网转发
	if base := safeHubInternalURL(os.Getenv("FNDECK_HUB_INTERNAL_URL")); base != "" {
		return base
	}
	for _, key := range []string{"FNDECK_HUB_PUBLIC_URL", "FNDECK_PUBLIC_URL"} {
		if base := safeHubURL(os.Getenv(key)); base != "" {
			return base
		}
	}
	if domain := strings.TrimSpace(os.Getenv("FNDECK_BASE_DOMAIN")); domain != "" {
		scheme := strings.ToLower(strings.TrimSpace(os.Getenv("FNDECK_PUBLIC_SCHEME")))
		if scheme != "http" && scheme != "https" {
			scheme = "https"
		}
		return scheme + "://" + strings.TrimRight(domain, "/")
	}
	return "http://127.0.0.1:8000"
}

func safeHubInternalURL(raw string) string {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" || strings.EqualFold(u.Hostname(), "hub") {
		return ""
	}
	return raw
}

func safeHubURL(raw string) string {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host == "hub" || host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return ""
	}
	return raw
}

func (s *Service) nextVersionNo(ctx context.Context, appID int64) int {
	var latest *entity.AppReleases
	_ = dao.AppReleases.Ctx(ctx).
		Where(do.AppReleases{AppId: appID}).
		OrderDesc(dao.AppReleases.Columns().VersionNo).
		Limit(1).
		Scan(&latest)
	if latest == nil {
		return 1
	}
	return latest.VersionNo + 1
}

// selectReleasesToPrune 从按 version_no DESC 排好序的版本列表中筛出超出上限的旧版本。
// 优先保护当前正在运行的 activeReleaseID（即使已回滚到较早版本也不会误删），再按最新版本号补足至 maxKeep 条。
func selectReleasesToPrune(releases []*entity.AppReleases, activeReleaseID int64, maxKeep int) (toDelete []*entity.AppReleases, keptArtifacts map[string]struct{}) {
	keptArtifacts = make(map[string]struct{})
	if maxKeep <= 0 || len(releases) <= maxKeep {
		for _, r := range releases {
			if p := strings.TrimSpace(r.ArtifactPath); p != "" {
				keptArtifacts[p] = struct{}{}
			}
		}
		return nil, keptArtifacts
	}

	keepIDs := make(map[int64]struct{}, maxKeep)
	if activeReleaseID > 0 {
		for _, r := range releases {
			if r.Id == activeReleaseID {
				keepIDs[r.Id] = struct{}{}
				break
			}
		}
	}
	for _, r := range releases {
		if len(keepIDs) >= maxKeep {
			break
		}
		keepIDs[r.Id] = struct{}{}
	}

	for _, r := range releases {
		if _, ok := keepIDs[r.Id]; ok {
			if p := strings.TrimSpace(r.ArtifactPath); p != "" {
				keptArtifacts[p] = struct{}{}
			}
			continue
		}
		toDelete = append(toDelete, r)
	}
	return toDelete, keptArtifacts
}

// pruneOldReleases 自动清理超出上限（默认 5 个）的历史版本记录与对应存储代码包，防止磁盘和表记录无限膨胀。
func (s *Service) pruneOldReleases(ctx context.Context, appID, activeReleaseID int64) {
	var releases []*entity.AppReleases
	if err := dao.AppReleases.Ctx(ctx).
		Where(do.AppReleases{AppId: appID}).
		OrderDesc(dao.AppReleases.Columns().VersionNo).
		Scan(&releases); err != nil {
		return
	}
	toDelete, keptArtifacts := selectReleasesToPrune(releases, activeReleaseID, consts.MaxRetainedAppVersions)
	if len(toDelete) == 0 {
		return
	}
	delIDs := make([]int64, 0, len(toDelete))
	for _, r := range toDelete {
		delIDs = append(delIDs, r.Id)
		if p := strings.TrimSpace(r.ArtifactPath); p != "" {
			if _, stillUsed := keptArtifacts[p]; !stillUsed {
				_ = s.artifactSvc.DeleteBundle(ctx, p)
			}
		}
	}
	_, _ = dao.AppReleases.Ctx(ctx).WhereIn(dao.AppReleases.Columns().Id, delIDs).Delete()
}

// purgeAppReleaseArtifacts 在删除应用时清理该应用残留的全部历史代码包对象。
func (s *Service) purgeAppReleaseArtifacts(ctx context.Context, appID int64) {
	var releases []*entity.AppReleases
	if err := dao.AppReleases.Ctx(ctx).Where(do.AppReleases{AppId: appID}).Scan(&releases); err != nil {
		return
	}
	for _, r := range releases {
		if p := strings.TrimSpace(r.ArtifactPath); p != "" {
			_ = s.artifactSvc.DeleteBundle(ctx, p)
		}
	}
}

func (s *Service) loadSecretValues(ctx context.Context, appID int64, pgDsnCipher string) []string {
	var secrets []string
	if pgDsnCipher != "" {
		if dsn, err := crypto.DecryptSecret(pgDsnCipher); err == nil && dsn != "" {
			secrets = append(secrets, dsn)
		}
	}
	var envs []*entity.AppEnvs
	_ = dao.AppEnvs.Ctx(ctx).Where(do.AppEnvs{AppId: appID}).Scan(&envs)
	for _, e := range envs {
		if !e.IsSecret {
			continue
		}
		if plain, err := crypto.DecryptSecret(e.EnvValueCipher); err == nil && len(plain) >= 4 {
			secrets = append(secrets, plain)
		}
	}
	return secrets
}

// maskSecrets 对日志输出中的环境变量密文与数据库连接串做脱敏替换，防止 AI 排障时意外泄露密钥。
func maskSecrets(line string, secrets []string) string {
	out := line
	for _, sec := range secrets {
		if sec != "" && strings.Contains(out, sec) {
			out = strings.ReplaceAll(out, sec, "***REDACTED***")
		}
	}
	return out
}
