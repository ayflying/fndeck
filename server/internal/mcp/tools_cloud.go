package mcp

import (
	"context"
	"encoding/base64"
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

// handlePrepareDeployUpload 为指定应用提供统一分片上传入口：
// - action=prepare（默认）：签发短效一次性上传 URL 与 upload_id，支持 HTTP 分片直传与同工具 MCP 分片上传；
// - action=upload_part：在无本地终端环境下直接通过 MCP 上传单个分片（与 HTTP 分片直传通道 100% 互通）；
// - action=complete：触发服务端校验合并全部分片并自动清理分片碎片。
func (s *Server) handlePrepareDeployUpload(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Workspace  string `json:"workspace"`
		App        string `json:"app"`
		Target     string `json:"target"`
		Action     string `json:"action"`
		UploadId   string `json:"upload_id"`
		Part       int    `json:"part"`
		DataBase64 string `json:"data_base64"`
		DataText   string `json:"data_text"`
		TotalParts int    `json:"total_parts"`
		SHA256     string `json:"sha256"`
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

	action := strings.ToLower(strings.TrimSpace(args.Action))
	if action == "" {
		action = "prepare"
	}
	if action != "prepare" {
		uploadID := strings.TrimSpace(args.UploadId)
		if uploadID == "" {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "upload_id 不能为空，请先调用 prepare_deploy_upload(action=\"prepare\") 获取上传凭证")
		}
		return executeUploadChunk(ctx, artifact.New(), appRec.Id, appRec.Slug, target, uploadID, uploadChunkInput{
			Action:     action,
			Part:       args.Part,
			DataBase64: args.DataBase64,
			DataText:   args.DataText,
			TotalParts: args.TotalParts,
			SHA256:     args.SHA256,
		})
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

	return buildPrepareUploadPayload(appRec.Slug, target, ticket, uploadURL), nil
}

// buildPrepareUploadPayload 构造 prepare_deploy_upload 的统一响应，默认首选 512KB 分片上传脚本并兼顾同工具 action=upload_part/complete 分片指引。
func buildPrepareUploadPayload(appSlug, target string, ticket *artifact.UploadTicket, uploadURL string) map[string]any {
	nextStep := ""
	supportedFormats := []string{"tar.gz", "zip"}
	sampleDir := "./server"
	sampleFile := "./asset.bin"
	switch target {
	case artifact.UploadTargetCode:
		sampleDir = "./server"
		nextStep = fmt.Sprintf("上传并合并完成后调用 deploy_code(app=%q, upload_id=%q) 发布（上传链接 10 分钟有效且用完即焚，无需携带 Authorization 头）", appSlug, ticket.UploadID)
	case artifact.UploadTargetStatic:
		sampleDir = "./dist"
		nextStep = fmt.Sprintf("上传并合并完成后调用 deploy_static(app=%q, upload_id=%q) 发布（上传链接 10 分钟有效且用完即焚，无需携带 Authorization 头）", appSlug, ticket.UploadID)
	case artifact.UploadTargetFile:
		supportedFormats = []string{"any"}
		nextStep = fmt.Sprintf("上传并合并完成后，将 upload_id=%q 写入 deploy_code(app=%q, file_uploads={\"相对路径\": %q}) 或 deploy_static(app=%q, file_uploads={\"相对路径\": %q}, patch=true) 提交", ticket.UploadID, appSlug, ticket.UploadID, appSlug, ticket.UploadID)
	}

	var examples map[string]string
	if target == artifact.UploadTargetFile {
		examples = map[string]string{
			"linux_macos_chunked": fmt.Sprintf("rm -f /tmp/fnd_part_* && split -b 524288 -d -a 4 %s /tmp/fnd_part_ && i=0; for f in /tmp/fnd_part_*; do i=$((i+1)); curl -fsS -X PUT --data-binary \"@$f\" \"%s&part=$i\" >/dev/null; done && curl -fsS -X POST \"%s&complete=1&total_parts=$i\"", sampleFile, uploadURL, uploadURL),
			"windows_ps_chunked":  fmt.Sprintf("$bytes=[IO.File]::ReadAllBytes('%s'); $cs=524288; $n=[math]::Ceiling($bytes.Length/$cs); for($i=1;$i -le $n;$i++){ $s=($i-1)*$cs; $len=[math]::Min($cs,$bytes.Length-$s); $seg=$bytes[$s..($s+$len-1)]; Invoke-RestMethod -Method Put -Uri ('%s&part='+$i) -Body $seg -ContentType 'application/octet-stream' | Out-Null }; Invoke-RestMethod -Method Post -Uri ('%s&complete=1&total_parts='+$n)", sampleFile, uploadURL, uploadURL),
			"linux_macos_single":  fmt.Sprintf("curl -fsS -X PUT --data-binary @%s %q", sampleFile, uploadURL),
			"windows_ps_single":   fmt.Sprintf("curl.exe -fsS -X PUT --data-binary \"@%s\" '%s'", sampleFile, uploadURL),
		}
	} else {
		examples = map[string]string{
			"linux_macos_chunked": fmt.Sprintf("tar -czf /tmp/fnd-pkg.tar.gz -C %s . && rm -f /tmp/fnd_part_* && split -b 524288 -d -a 4 /tmp/fnd-pkg.tar.gz /tmp/fnd_part_ && i=0; for f in /tmp/fnd_part_*; do i=$((i+1)); curl -fsS -X PUT --data-binary \"@$f\" \"%s&part=$i\" >/dev/null; done && curl -fsS -X POST \"%s&complete=1&total_parts=$i\"", sampleDir, uploadURL, uploadURL),
			"windows_ps_chunked":  fmt.Sprintf("Compress-Archive -Path '%s\\*' -DestinationPath \"$env:TEMP\\fndeck-pkg.zip\" -Force; $bytes=[IO.File]::ReadAllBytes(\"$env:TEMP\\fndeck-pkg.zip\"); $cs=524288; $n=[math]::Ceiling($bytes.Length/$cs); for($i=1;$i -le $n;$i++){ $s=($i-1)*$cs; $len=[math]::Min($cs,$bytes.Length-$s); $seg=$bytes[$s..($s+$len-1)]; Invoke-RestMethod -Method Put -Uri ('%s&part='+$i) -Body $seg -ContentType 'application/octet-stream' | Out-Null }; Invoke-RestMethod -Method Post -Uri ('%s&complete=1&total_parts='+$n)", sampleDir, uploadURL, uploadURL),
			"linux_macos_single":  fmt.Sprintf("tar -czf - -C %s . | curl -fsS -X PUT --data-binary @- %q", sampleDir, uploadURL),
			"windows_ps_single":   fmt.Sprintf("Compress-Archive -Path '%s\\*' -DestinationPath \"$env:TEMP\\fndeck-pkg.zip\" -Force; curl.exe -fsS -X PUT --data-binary \"@$env:TEMP\\fndeck-pkg.zip\" '%s'", sampleDir, uploadURL),
		}
	}

	return map[string]any{
		"upload_id":         ticket.UploadID,
		"upload_url":        uploadURL,
		"target":            target,
		"expires_at":        ticket.ExpiresAt.Format(time.RFC3339),
		"max_bytes":         artifact.MaxUploadArchiveBytes,
		"supported_formats": supportedFormats,
		"next_step":         nextStep,
		"upload_examples":   examples,
		"chunked_upload": map[string]any{
			"recommended_chunk_bytes": artifact.RecommendedUploadChunkBytes,
			"max_part_bytes":          artifact.MaxUploadPartBytes,
			"max_parts":               artifact.MaxUploadParts,
			"part_url_template":       uploadURL + "&part={1..N}",
			"complete_url_template":   uploadURL + "&complete=1&total_parts={N}",
			"mcp_actions":             []string{"upload_part", "complete"},
			"usage_note":              "推荐使用 512KB 分片上传（天然穿透 1MB 反代请求体限制并支持失败单片重试覆盖）：① 有终端时依次 PUT 到 part_url_template 并 POST 到 complete_url_template（可选 &sha256=<整包sha256>）；② 无终端时直接复用 prepare_deploy_upload(action=\"upload_part\", upload_id=..., part=1..N, data_base64=...) 逐片上传，最后调用 prepare_deploy_upload(action=\"complete\", upload_id=..., total_parts=N) 完成服务端合并。",
		},
	}
}

type uploadChunkInput struct {
	Action     string
	Part       int
	DataBase64 string
	DataText   string
	TotalParts int
	SHA256     string
}

func executeUploadChunk(ctx context.Context, artSvc *artifact.Service, appID int64, appSlug, target, uploadID string, in uploadChunkInput) (any, error) {
	switch strings.ToLower(strings.TrimSpace(in.Action)) {
	case "upload_part":
		b64 := strings.TrimSpace(in.DataBase64)
		hasB64 := b64 != ""
		hasText := in.DataText != ""
		if hasB64 && hasText {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "data_base64 与 data_text 请二选一，不可同时传入")
		}
		if !hasB64 && !hasText {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "upload_part 必须提供 data_base64 或 data_text 分片内容")
		}
		var raw []byte
		if hasB64 {
			cleaned := strings.NewReplacer("\r", "", "\n", "", " ", "", "\t", "").Replace(b64)
			decoded, decErr := base64.StdEncoding.DecodeString(cleaned)
			if decErr != nil {
				return nil, gerror.WrapCode(gcode.CodeValidationFailed, decErr, "解码分片 data_base64 失败")
			}
			raw = decoded
		} else {
			raw = []byte(in.DataText)
		}
		receipt, err := artSvc.SaveUploadPart(ctx, appID, target, uploadID, in.Part, raw)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"ok":         true,
			"upload_id":  receipt.UploadID,
			"target":     receipt.Target,
			"part":       receipt.Part,
			"size_bytes": receipt.SizeBytes,
			"sha256":     receipt.SHA256,
		}, nil

	case "complete":
		receipt, err := artSvc.CompleteChunkedUpload(ctx, appID, target, uploadID, in.TotalParts, in.SHA256)
		if err != nil {
			return nil, err
		}
		nextStep := fmt.Sprintf("分片合并完成，请调用 deploy_code(app=%q, upload_id=%q) 发布", appSlug, receipt.UploadID)
		if target == artifact.UploadTargetStatic {
			nextStep = fmt.Sprintf("分片合并完成，请调用 deploy_static(app=%q, upload_id=%q) 发布", appSlug, receipt.UploadID)
		} else if target == artifact.UploadTargetFile {
			nextStep = fmt.Sprintf("分片合并完成，请将 upload_id=%q 写入 deploy_code/deploy_static 的 file_uploads 映射中提交", receipt.UploadID)
		}
		return map[string]any{
			"ok":          true,
			"upload_id":   receipt.UploadID,
			"target":      receipt.Target,
			"format":      receipt.Format,
			"size_bytes":  receipt.SizeBytes,
			"sha256":      receipt.SHA256,
			"total_parts": receipt.TotalParts,
			"next_step":   nextStep,
		}, nil

	default:
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "prepare_deploy_upload 的 action 仅支持 prepare、upload_part 或 complete")
	}
}

func (s *Server) handleDeployStatic(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Workspace   string            `json:"workspace"`
		App         string            `json:"app"`
		Files       map[string]string `json:"files"`
		FileUploads map[string]string `json:"file_uploads"`
		UploadId    string            `json:"upload_id"`
		Patch       bool              `json:"patch"`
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

	uploadID := strings.TrimSpace(args.UploadId)
	if args.Patch {
		if uploadID != "" {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "patch=true 增量模式仅支持 files 与 file_uploads；使用整包归档 upload_id 请将 patch 设为 false")
		}
		if len(args.Files) == 0 && len(args.FileUploads) == 0 {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "patch=true 增量更新请至少提供 files 或 file_uploads")
		}
		return staticsite.New().PatchActiveFiles(ctx, appRec.Id, uid, staticsite.PatchStaticFilesInput{
			Upsert:        args.Files,
			UpsertUploads: args.FileUploads,
			Note:          args.Note,
		})
	}

	if uploadID != "" && len(args.Files) == 0 && len(args.FileUploads) == 0 {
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

	if uploadID == "" && len(args.FileUploads) == 0 {
		if len(args.Files) == 0 {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "请提供 files 静态文件映射、file_uploads 分片文件映射，或先调用 prepare_deploy_upload(target=\"static\") 上传压缩包后传入 upload_id")
		}
		return staticsite.New().DeployFiles(ctx, appRec.Id, uid, args.Files, spa, args.Note)
	}

	// 混合/单文件分片全量发布：合并 upload_id 归档、files 内联与 file_uploads 分片单文件
	artSvc := artifact.New()
	merged := make(map[string][]byte, len(args.Files)+len(args.FileUploads))
	cleanupRelPaths := make([]string, 0, len(args.FileUploads)+1)
	if uploadID != "" {
		rawArchive, relPath, loadErr := artSvc.LoadUploadedArchive(ctx, appRec.Id, artifact.UploadTargetStatic, uploadID)
		if loadErr != nil {
			return nil, loadErr
		}
		cleanupRelPaths = append(cleanupRelPaths, relPath)
		extracted, extErr := artifact.ExtractArchiveFiles(rawArchive, true, "")
		if extErr != nil {
			return nil, extErr
		}
		for rel, data := range extracted {
			merged[rel] = data
		}
	}
	for k, v := range args.Files {
		decoded, decErr := artifact.DecodeInlineFileContent(k, v)
		if decErr != nil {
			return nil, decErr
		}
		merged[k] = decoded
	}
	for rawPath, fileUploadID := range args.FileUploads {
		fuid := strings.TrimSpace(fileUploadID)
		if fuid == "" {
			return nil, gerror.NewCodef(gcode.CodeValidationFailed, "file_uploads[%q] 对应的 upload_id 不能为空", rawPath)
		}
		rawFile, relPath, loadErr := artSvc.LoadUploadedArchive(ctx, appRec.Id, artifact.UploadTargetFile, fuid)
		if loadErr != nil {
			return nil, gerror.Wrapf(loadErr, "读取分片上传文件 %q 失败", rawPath)
		}
		cleanupRelPaths = append(cleanupRelPaths, relPath)
		merged[rawPath] = rawFile
	}
	res, depErr := staticsite.New().DeployBytes(ctx, appRec.Id, uid, merged, spa, args.Note)
	if depErr != nil {
		return nil, depErr
	}
	for _, rel := range cleanupRelPaths {
		artSvc.DeleteUploadedArchive(ctx, rel)
	}
	return res, nil
}
