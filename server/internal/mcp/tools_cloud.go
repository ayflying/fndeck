package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	appv1 "github.com/ayflying/fndeck/server/api/app/v1"
	nodev1 "github.com/ayflying/fndeck/server/api/node/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/staticsite"
)

// handleCreateApp 通过 MCP 创建免费版迷你应用：
// 服务端强制绑定默认免费套餐并关闭超额按量（OveragePayg=false），完整复用 app.Service.Create 的 RBAC、配额与节点池校验。
func (s *Server) handleCreateApp(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Workspace      string `json:"workspace"`
		Slug           string `json:"slug"`
		PoolSlug       string `json:"pool_slug"`
		Mode           string `json:"mode"`
		Runtime        string `json:"runtime"`
		AuthMode       string `json:"auth_mode"`
		EnablePostgres bool   `json:"enable_postgres"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, gerror.Wrap(err, "解析 create_app 参数失败")
	}
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}

	wsSlug, err := s.resolveWorkspaceForCreateApp(ctx, args.Workspace)
	if err != nil {
		return nil, err
	}

	mode := strings.ToLower(strings.TrimSpace(args.Mode))
	if mode == "" {
		mode = consts.AppModeCode
	}
	runtime := strings.ToLower(strings.TrimSpace(args.Runtime))
	if mode == consts.AppModeCode && runtime == "" {
		runtime = consts.RuntimeNode
	}
	if mode == consts.AppModeImage {
		runtime = ""
	}
	authMode := strings.ToLower(strings.TrimSpace(args.AuthMode))
	if authMode == "" {
		authMode = consts.AppAuthPublic
	}

	poolSlug := strings.TrimSpace(args.PoolSlug)
	if poolSlug == "" {
		poolSlug, err = s.resolveDefaultPoolSlug(ctx, wsSlug)
		if err != nil {
			return nil, err
		}
	}

	freePlan, err := billing.New().FindDefaultFreePlan(ctx, authUser.IsSuperAdmin())
	if err != nil {
		return nil, err
	}

	return s.appSvc.Create(ctx, &appv1.CreateReq{
		Ws:             wsSlug,
		Slug:           strings.ToLower(strings.TrimSpace(args.Slug)),
		PoolSlug:       poolSlug,
		PlanId:         freePlan.Id,
		OveragePayg:    false,
		Mode:           mode,
		Runtime:        runtime,
		AuthMode:       authMode,
		EnablePostgres: args.EnablePostgres,
	})
}

// resolveDefaultPoolSlug 当 create_app 未指定 pool_slug 时，自动挑选当前空间有权调度的首个在线节点池（若均离线则兜底首个可见池）。
func (s *Server) resolveDefaultPoolSlug(ctx context.Context, wsSlug string) (string, error) {
	listRes, err := s.nodeSvc.List(ctx, &nodev1.ListReq{WorkspaceSlug: wsSlug})
	if err != nil {
		return "", err
	}
	return pickPreferredPoolSlug(listRes.Pools)
}

// pickPreferredPoolSlug 纯函数：优先返回存在在线节点的首个节点池，其次返回首个可见节点池。
func pickPreferredPoolSlug(pools []nodev1.NodePoolItem) (string, error) {
	if len(pools) == 0 {
		return "", gerror.NewCode(gcode.CodeNotAuthorized, "当前账号或工作空间暂无有权调度的节点池，请联系管理员分配节点池权限")
	}
	for _, p := range pools {
		if p.OnlineNodes > 0 && strings.TrimSpace(p.Slug) != "" {
			return p.Slug, nil
		}
	}
	return pools[0].Slug, nil
}

// handlePrepareDeployUpload 为指定应用签发短效一次性打包上传 URL 与 upload_id，
// 供本地终端直接上传 .tar.gz / .zip，避免大模型把大体积打包产物抄录进工具 JSON 参数。
func (s *Server) handlePrepareDeployUpload(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Workspace string `json:"workspace"`
		App       string `json:"app"`
		Target    string `json:"target"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, gerror.Wrap(err, "解析 prepare_deploy_upload 参数失败")
	}
	wsSlug, err := s.resolveWorkspaceForApp(ctx, args.Workspace, args.App)
	if err != nil {
		return nil, err
	}
	_, appRec, _, err := s.appSvc.ResolveAppForInternal(ctx, wsSlug, args.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	target, err := artifact.NormalizeUploadTarget(args.Target)
	if err != nil {
		return nil, err
	}
	if target == artifact.UploadTargetCode && appRec.Mode != consts.AppModeCode {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "当前应用为镜像轨道，无法用于 code 轨道上传；前端静态托管请传 target=\"static\"")
	}

	ticket, err := artifact.IssueUploadTicket(appRec.Id, target, artifact.DefaultUploadTTL)
	if err != nil {
		return nil, err
	}

	baseURL := publicBaseURLFromContext(ctx)
	q := url.Values{}
	q.Set("app_id", strconv.FormatInt(appRec.Id, 10))
	q.Set("target", target)
	uploadURL := fmt.Sprintf("%s/internal/deploy-uploads/%s?%s", baseURL, url.PathEscape(ticket.UploadID), q.Encode())

	nextTool := "deploy_code"
	sampleDir := "./server"
	if target == artifact.UploadTargetStatic {
		nextTool = "deploy_static"
		sampleDir = "./dist"
	}

	return map[string]any{
		"upload_id":         ticket.UploadID,
		"upload_url":        uploadURL,
		"target":            target,
		"expires_at":        ticket.ExpiresAt.Format(time.RFC3339),
		"max_bytes":         artifact.MaxUploadArchiveBytes,
		"supported_formats": []string{"tar.gz", "zip"},
		"next_step":         fmt.Sprintf("上传完成后调用 %s(app=%q, upload_id=%q) 发布（上传链接 10 分钟有效且用完即焚，无需携带 Authorization 头）", nextTool, appRec.Slug, ticket.UploadID),
		"upload_examples": map[string]string{
			"linux_macos_tar": fmt.Sprintf("tar -czf - -C %s . | curl -fsS -X PUT --data-binary @- %q", sampleDir, uploadURL),
			"windows_ps_zip":  fmt.Sprintf("Compress-Archive -Path '%s\\*' -DestinationPath \"$env:TEMP\\fndeck-pkg.zip\" -Force; curl.exe -fsS -X PUT --data-binary \"@$env:TEMP\\fndeck-pkg.zip\" '%s'", sampleDir, uploadURL),
		},
		"chunked_upload": map[string]any{
			"recommended_chunk_bytes": artifact.RecommendedUploadChunkBytes,
			"max_part_bytes":          artifact.MaxUploadPartBytes,
			"max_parts":               artifact.MaxUploadParts,
			"part_url_template":       uploadURL + "&part={1..N}",
			"complete_url_template":   uploadURL + "&complete=1&total_parts={N}",
			"usage_note":              "当压缩包较大（例如 >1MB）或需避免反代单请求体积限制时，可按每片 512KB~4MB 切块，依次 PUT 到 part_url_template（支持失败单片重试覆盖），最后 POST 到 complete_url_template（可选追加 &sha256=<整包sha256> 校验）完成服务端合并。",
		},
	}, nil
}

func (s *Server) handleDeployStatic(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Workspace   string            `json:"workspace"`
		App         string            `json:"app"`
		Files       map[string]string `json:"files"`
		UploadId    string            `json:"upload_id"`
		SpaFallback *bool             `json:"spa_fallback"`
		Note        string            `json:"note"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, gerror.Wrap(err, "解析 deploy_static 参数失败")
	}
	wsSlug, err := s.resolveWorkspaceForApp(ctx, args.Workspace, args.App)
	if err != nil {
		return nil, err
	}
	_, appRec, _, err := s.appSvc.ResolveAppForInternal(ctx, wsSlug, args.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	spa := true
	if args.SpaFallback != nil {
		spa = *args.SpaFallback
	}
	u, _ := bizctx.MustAuthUser(ctx)
	var uid int64
	if u != nil {
		uid = u.UserId
	}

	if uploadID := strings.TrimSpace(args.UploadId); uploadID != "" {
		artSvc := artifact.New()
		rawArchive, relPath, loadErr := artSvc.LoadUploadedArchive(ctx, appRec.Id, artifact.UploadTargetStatic, uploadID)
		if loadErr != nil {
			return nil, loadErr
		}
		res, depErr := staticsite.New().DeployArchive(ctx, appRec.Id, uid, rawArchive, spa, args.Note)
		if depErr != nil {
			return nil, depErr
		}
		artSvc.DeleteUploadedArchive(ctx, relPath)
		return res, nil
	}

	if len(args.Files) == 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "请提供 files 静态文件映射，或先调用 prepare_deploy_upload(target=\"static\") 上传压缩包后传入 upload_id")
	}
	return staticsite.New().DeployFiles(ctx, appRec.Id, uid, args.Files, spa, args.Note)
}
