package mcp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/staticsite"
)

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
