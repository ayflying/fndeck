package app

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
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
	bundle, err := s.artifactSvc.SaveCodeBundle(appRec.Id, nextVer, appRec.Runtime, req.Files, req.Dependencies, req.Entry)
	if err != nil {
		return nil, err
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

	return s.activateRelease(ctx, ws, appRec, releaseID, nil)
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
	nextVer := s.nextVersionNo(ctx, appRec.Id)
	releaseID, err := dao.AppReleases.Ctx(ctx).Data(do.AppReleases{
		AppId:         appRec.Id,
		VersionNo:     nextVer,
		Mode:          consts.AppModeImage,
		ImageRef:      strings.TrimSpace(req.Image),
		ContainerPort: port,
		Status:        consts.ReleaseStatusPending,
		Note:          strings.TrimSpace(req.Note),
		CreatedBy:     authUser.UserId,
	}).InsertAndGetId()
	if err != nil {
		return nil, gerror.Wrap(err, "创建镜像发布版本记录失败")
	}

	return s.activateRelease(ctx, ws, appRec, releaseID, req.Command)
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

	res, err := s.activateRelease(ctx, ws, appRec, target.Id, nil)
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
		if appRec.AssignedNodeId > 0 {
			if n := s.getNodeByID(ctx, appRec.AssignedNodeId); n != nil && s.hub.IsOnline(n.NodeUid) {
				var res tunnel.GetLogsResult
				callErr := s.hub.CallControl(ctx, n.NodeUid, tunnel.CmdGetLogs, tunnel.GetLogsRequest{
					AppID:         appRec.Id,
					WorkspaceSlug: ws.Slug,
					AppSlug:       appRec.Slug,
					Lines:         limit,
				}, &res)
				if callErr == nil {
					rawLines = res.Lines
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

func (s *Service) activateRelease(ctx context.Context, ws *entity.Workspaces, appRec *entity.Apps, releaseID int64, command []string) (*v1.DeployRes, error) {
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

	applyRes, dispatchErr := s.dispatchReleaseToNodeWithCmd(ctx, ws, appRec, rel, command)
	var (
		relStatus    = consts.ReleaseStatusActive
		appStatus    = consts.AppStatusRunning
		depsCacheHit = false
		buildLogs    = ""
	)
	if dispatchErr != nil {
		relStatus = consts.ReleaseStatusFailed
		appStatus = consts.AppStatusError
		buildLogs = dispatchErr.Error()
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
	if relStatus == consts.ReleaseStatusActive {
		updateApp.ActiveReleaseId = rel.Id
	}
	_, _ = dao.Apps.Ctx(ctx).Where(do.Apps{Id: appRec.Id}).Data(updateApp).Update()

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
	return s.dispatchReleaseToSpecificNode(ctx, ws, appRec, rel, targetNode, command)
}

func (s *Service) dispatchReleaseToSpecificNode(ctx context.Context, ws *entity.Workspaces, appRec *entity.Apps, rel *entity.AppReleases, targetNode *entity.Nodes, command []string) (*tunnel.ApplyReleaseResult, error) {
	scaleCfg := parseScaleConfig(appRec.ScaleConfigJson, targetNode.DriverType)
	envVars := s.buildRuntimeEnvMap(ctx, ws, appRec, rel)

	artifactURL := ""
	if rel.ArtifactPath != "" {
		exp, sig := artifact.SignDownloadPath(rel.ArtifactPath, 30*time.Minute)
		hubInternalURL := strings.TrimRight(os.Getenv("FNDECK_HUB_INTERNAL_URL"), "/")
		if hubInternalURL == "" {
			hubInternalURL = "http://127.0.0.1:8000"
		}
		artifactURL = fmt.Sprintf("%s/internal/artifacts/download?path=%s&expires=%d&sig=%s",
			hubInternalURL, url.QueryEscape(rel.ArtifactPath), exp, sig)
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
		ContainerPort:  rel.ContainerPort,
		Command:        command,
		EnvVars:        envVars,
		MinScale:       scaleCfg.MinScale,
		MaxScale:       scaleCfg.MaxScale,
		Concurrency:    scaleCfg.Concurrency,
		IdleTimeoutSec: scaleCfg.IdleTimeout,
		CPUCores:       scaleCfg.CPUCores,
		MemoryMB:       scaleCfg.MemoryMB,
		TimeoutSec:     scaleCfg.TimeoutSec,
	}

	var res tunnel.ApplyReleaseResult
	if err := s.hub.CallControl(ctx, targetNode.NodeUid, tunnel.CmdApplyRelease, spec, &res); err != nil {
		return nil, err
	}
	s.hub.MarkAppHosted(targetNode.NodeUid, appRec.Id)
	return &res, nil
}

func (s *Service) buildRuntimeEnvMap(ctx context.Context, ws *entity.Workspaces, appRec *entity.Apps, rel *entity.AppReleases) map[string]string {
	hubDataURL := strings.TrimRight(os.Getenv("FNDECK_HUB_INTERNAL_URL"), "/")
	if hubDataURL == "" {
		hubDataURL = "http://127.0.0.1:8000"
	}
	res := map[string]string{
		"PORT":                fmt.Sprintf("%d", rel.ContainerPort),
		"FNDECK_APP_ID":       fmt.Sprintf("%d", appRec.Id),
		"FNDECK_RELEASE_ID":   fmt.Sprintf("%d", rel.Id),
		"FNDECK_WORKSPACE_ID": fmt.Sprintf("%d", ws.Id),
		"FNDECK_DATA_URL":     hubDataURL + "/data/v1",
	}
	if appRec.EnablePostgres && appRec.PgDsnCipher != "" {
		if plainDSN, err := crypto.DecryptSecret(appRec.PgDsnCipher); err == nil {
			res["DATABASE_URL"] = plainDSN
		}
	}
	var envs []*entity.AppEnvs
	_ = dao.AppEnvs.Ctx(ctx).Where(do.AppEnvs{AppId: appRec.Id}).Scan(&envs)
	for _, e := range envs {
		if plain, err := crypto.DecryptSecret(e.EnvValueCipher); err == nil {
			res[e.EnvKey] = plain
		}
	}
	return res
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
