package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/appstorage"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/staticsite"
)

func (s *Server) handleManageFiles(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Workspace     string `json:"workspace"`
		App           string `json:"app"`
		Action        string `json:"action"` // list / upload / delete / sign
		FilePath      string `json:"file_path"`
		Prefix        string `json:"prefix"`
		ContentText   string `json:"content_text"`
		ContentBase64 string `json:"content_base64"`
		ContentType   string `json:"content_type"`
		IsPublic      bool   `json:"is_public"`
		TTLSeconds    int    `json:"ttl_seconds"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, gerror.Wrap(err, "解析 manage_files 参数失败")
	}
	wsSlug, err := s.resolveWorkspaceSlug(ctx, args.Workspace)
	if err != nil {
		return nil, err
	}
	action := strings.ToLower(strings.TrimSpace(args.Action))
	minRole, scope := consts.WorkspaceRoleViewer, consts.ScopeAppsRead
	if action == "upload" || action == "delete" {
		minRole, scope = consts.WorkspaceRoleDev, consts.ScopeAppsWrite
	}
	ws, _, err := s.wsSvc.RequireWorkspaceRole(ctx, wsSlug, minRole, scope)
	if err != nil {
		return nil, err
	}
	var appRec *entity.Apps
	if err = dao.Apps.Ctx(ctx).Where(do.Apps{
		WorkspaceId: ws.Id,
		Slug:        strings.ToLower(strings.TrimSpace(args.App)),
	}).Scan(&appRec); err != nil || appRec == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标应用不存在")
	}

	svc := appstorage.New()
	switch action {
	case "list":
		return svc.ListFiles(ctx, appRec.Id, args.Prefix, 200)
	case "upload":
		var data []byte
		if b64 := strings.TrimSpace(args.ContentBase64); b64 != "" {
			decoded, decErr := base64.StdEncoding.DecodeString(b64)
			if decErr != nil {
				return nil, gerror.NewCode(gcode.CodeValidationFailed, "content_base64 解码失败："+decErr.Error())
			}
			data = decoded
		} else {
			data = []byte(args.ContentText)
		}
		return svc.PutFile(ctx, appRec.Id, args.FilePath, data, args.ContentType, args.IsPublic)
	case "sign":
		meta, err := svc.GetFileMeta(ctx, appRec.Id, args.FilePath)
		if err != nil {
			return nil, err
		}
		signedURL, exp := svc.SignFilePath(appRec.Id, meta.FilePath, args.TTLSeconds)
		return map[string]any{"signed_url": signedURL, "expires_unix": exp}, nil
	case "delete":
		if err := svc.DeleteFile(ctx, appRec.Id, args.FilePath); err != nil {
			return nil, err
		}
		return map[string]any{"deleted": true}, nil
	default:
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "manage_files 仅支持 list / upload / sign / delete")
	}
}

func (s *Server) handleDeployStatic(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Workspace   string            `json:"workspace"`
		App         string            `json:"app"`
		Files       map[string]string `json:"files"`
		SpaFallback *bool             `json:"spa_fallback"`
		Note        string            `json:"note"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, gerror.Wrap(err, "解析 deploy_static 参数失败")
	}
	wsSlug, err := s.resolveWorkspaceSlug(ctx, args.Workspace)
	if err != nil {
		return nil, err
	}
	ws, _, err := s.wsSvc.RequireWorkspaceRole(ctx, wsSlug, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	var appRec *entity.Apps
	if err = dao.Apps.Ctx(ctx).Where(do.Apps{
		WorkspaceId: ws.Id,
		Slug:        strings.ToLower(strings.TrimSpace(args.App)),
	}).Scan(&appRec); err != nil || appRec == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标应用不存在")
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
	return staticsite.New().DeployFiles(ctx, appRec.Id, uid, args.Files, spa, args.Note)
}
