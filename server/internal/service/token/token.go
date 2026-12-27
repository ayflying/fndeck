// Package token 实现个人访问令牌（PAT）的签发、列表查询与吊销逻辑。
package token

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/os/gtime"

	v1 "github.com/ayflying/fndeck/server/api/token/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/workspace"
)

var allowedScopes = map[string]struct{}{
	consts.ScopeAll:        {},
	consts.ScopeAppsRead:   {},
	consts.ScopeAppsWrite:  {},
	consts.ScopeLogsRead:   {},
	consts.ScopeEnvWrite:   {},
	consts.ScopeKVRead:     {},
	consts.ScopeKVWrite:    {},
	consts.ScopeSQLRead:    {},
	consts.ScopeSQLWrite:   {},
	consts.ScopeNodesRead:  {},
	consts.ScopeAdminWrite: {},
}

// Service 提供 PAT 生命周期管理能力。
type Service struct {
	wsSvc *workspace.Service
}

// New 创建 PAT 服务实例。
func New() *Service {
	return &Service{
		wsSvc: workspace.New(),
	}
}

// Create 签发新的个人访问令牌（仅允许用户通过 JWT 会话创建，防止用受限 PAT 自我提权再签发新 PAT）。
func (s *Service) Create(ctx context.Context, req *v1.CreateReq) (*v1.CreateRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if authUser.AuthType != consts.AuthTypeJWT {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅允许通过登录会话签发新的个人访问令牌")
	}

	scopes, err := normalizeAndValidateScopes(req.Scopes, authUser.IsSuperAdmin())
	if err != nil {
		return nil, err
	}

	var workspaceId any
	var boundWorkspaceId int64
	var boundWorkspaceSlug, boundWorkspaceName string
	if wsSlug := strings.TrimSpace(req.WorkspaceSlug); wsSlug != "" {
		// 使用 ResolveWorkspaceAccess 同时允许空间成员与单应用直邀协作者将 PAT 限定至该协作空间；
		// 实际访问应用时仍由 RequireAppRole 严格校验 app_members，单应用协作者无法越权访问同空间其他应用。
		ws, _, _, wsErr := s.wsSvc.ResolveWorkspaceAccess(ctx, wsSlug, "")
		if wsErr != nil {
			return nil, wsErr
		}
		workspaceId = ws.Id
		boundWorkspaceId = ws.Id
		boundWorkspaceSlug = ws.Slug
		boundWorkspaceName = ws.Name
	}

	plainToken, err := crypto.GenerateRandomToken(consts.PATPrefix, 32)
	if err != nil {
		return nil, err
	}
	tokenPrefix := plainToken[:12]
	tokenHash := crypto.SHA256Hex(plainToken)

	scopesBytes, err := json.Marshal(scopes)
	if err != nil {
		return nil, gerror.Wrap(err, "序列化授权范围失败")
	}

	var expiresAt *gtime.Time
	if req.ExpiresDays > 0 {
		expiresAt = gtime.NewFromTime(time.Now().Add(time.Duration(req.ExpiresDays) * 24 * time.Hour))
	}

	tokenId, err := dao.ApiTokens.Ctx(ctx).Data(do.ApiTokens{
		UserId:      authUser.UserId,
		WorkspaceId: workspaceId,
		Name:        strings.TrimSpace(req.Name),
		TokenPrefix: tokenPrefix,
		TokenHash:   tokenHash,
		Scopes:      string(scopesBytes),
		ExpiresAt:   expiresAt,
	}).InsertAndGetId()
	if err != nil {
		return nil, gerror.Wrap(err, "保存个人访问令牌失败")
	}

	item := v1.TokenItem{
		Id:            tokenId,
		Name:          strings.TrimSpace(req.Name),
		TokenPrefix:   tokenPrefix,
		WorkspaceId:   boundWorkspaceId,
		WorkspaceSlug: boundWorkspaceSlug,
		WorkspaceName: boundWorkspaceName,
		Scopes:        scopes,
		ExpiresAt:     formatOptionalTime(expiresAt),
		Revoked:       false,
		CreatedAt:     time.Now().Format(time.RFC3339),
	}
	return &v1.CreateRes{
		Token:      item,
		PlainToken: plainToken,
	}, nil
}

// List 查询当前用户的全部个人访问令牌（绝不返回完整明文或哈希）。
func (s *Service) List(ctx context.Context) (*v1.ListRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}

	var records []*entity.ApiTokens
	err = dao.ApiTokens.Ctx(ctx).
		Where(do.ApiTokens{UserId: authUser.UserId}).
		OrderDesc(dao.ApiTokens.Columns().Id).
		Scan(&records)
	if err != nil {
		return nil, gerror.Wrap(err, "查询个人访问令牌列表失败")
	}

	wsMap := loadWorkspaceBriefMap(ctx, records)
	items := make([]v1.TokenItem, 0, len(records))
	for _, r := range records {
		items = append(items, toTokenItem(r, wsMap))
	}
	return &v1.ListRes{Items: items}, nil
}

// Update 修改已有 PAT 的工作空间绑定范围（仅限登录会话 JWT，本人或超管可操作）。
// 传入空 workspace_slug 可直接解除单空间绑定，无需重新签发或修改 MCP 客户端配置即可操作新建空间。
func (s *Service) Update(ctx context.Context, req *v1.UpdateReq) (*v1.UpdateRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if authUser.AuthType != consts.AuthTypeJWT {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅允许通过登录会话修改个人访问令牌范围")
	}

	var pat *entity.ApiTokens
	if err = dao.ApiTokens.Ctx(ctx).Where(do.ApiTokens{Id: req.Id}).Scan(&pat); err != nil {
		return nil, gerror.Wrap(err, "查询个人访问令牌失败")
	}
	if pat == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "访问令牌不存在")
	}
	if pat.UserId != authUser.UserId && !authUser.IsSuperAdmin() {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "无权修改其他用户的访问令牌")
	}
	if pat.RevokedAt != nil && !pat.RevokedAt.IsZero() {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "已吊销的访问令牌不可修改")
	}

	var (
		newWSID   any
		boundID   int64
		boundSlug string
		boundName string
	)
	if wsSlug := strings.TrimSpace(req.WorkspaceSlug); wsSlug != "" {
		// 与 Create 保持一致，允许单应用协作者将 PAT 限定至协作应用所在工作空间
		ws, _, _, wsErr := s.wsSvc.ResolveWorkspaceAccess(ctx, wsSlug, "")
		if wsErr != nil {
			return nil, wsErr
		}
		newWSID = ws.Id
		boundID = ws.Id
		boundSlug = ws.Slug
		boundName = ws.Name
	}

	// 使用 gdb.Raw("NULL") 仅显式清空 workspace_id 列，避免覆盖 do.ApiTokens 中其他 nil 字段
	var wsVal any = gdb.Raw("NULL")
	if newWSID != nil {
		wsVal = newWSID
	}
	if _, err = dao.ApiTokens.Ctx(ctx).
		Where(do.ApiTokens{Id: pat.Id}).
		Data(do.ApiTokens{WorkspaceId: wsVal}).
		Update(); err != nil {
		return nil, gerror.Wrap(err, "更新访问令牌作用空间失败")
	}

	pat.WorkspaceId = boundID
	wsMap := map[int64]*entity.Workspaces{}
	if boundID > 0 {
		wsMap[boundID] = &entity.Workspaces{Id: boundID, Slug: boundSlug, Name: boundName}
	}
	return &v1.UpdateRes{
		Token: toTokenItem(pat, wsMap),
	}, nil
}

func loadWorkspaceBriefMap(ctx context.Context, records []*entity.ApiTokens) map[int64]*entity.Workspaces {
	ids := make([]int64, 0, len(records))
	seen := make(map[int64]bool)
	for _, r := range records {
		if r.WorkspaceId > 0 && !seen[r.WorkspaceId] {
			seen[r.WorkspaceId] = true
			ids = append(ids, r.WorkspaceId)
		}
	}
	res := make(map[int64]*entity.Workspaces, len(ids))
	if len(ids) == 0 {
		return res
	}
	var wsList []*entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).WhereIn(dao.Workspaces.Columns().Id, ids).Scan(&wsList); err == nil {
		for _, w := range wsList {
			res[w.Id] = w
		}
	}
	return res
}

func toTokenItem(r *entity.ApiTokens, wsMap map[int64]*entity.Workspaces) v1.TokenItem {
	var scopes []string
	if r.Scopes != "" {
		_ = json.Unmarshal([]byte(r.Scopes), &scopes)
	}
	if scopes == nil {
		scopes = []string{}
	}
	wsSlug, wsName := "", ""
	if w := wsMap[r.WorkspaceId]; w != nil {
		wsSlug = w.Slug
		wsName = w.Name
	}
	return v1.TokenItem{
		Id:            r.Id,
		Name:          r.Name,
		TokenPrefix:   r.TokenPrefix,
		WorkspaceId:   r.WorkspaceId,
		WorkspaceSlug: wsSlug,
		WorkspaceName: wsName,
		Scopes:        scopes,
		ExpiresAt:     formatOptionalTime(r.ExpiresAt),
		LastUsedAt:    formatOptionalTime(r.LastUsedAt),
		Revoked:       r.RevokedAt != nil && !r.RevokedAt.IsZero(),
		CreatedAt:     formatOptionalTime(r.CreatedAt),
	}
}

// Revoke 吊销指定 PAT（仅本人或 super_admin 可操作）。
func (s *Service) Revoke(ctx context.Context, req *v1.RevokeReq) (*v1.RevokeRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if authUser.AuthType != consts.AuthTypeJWT {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅允许通过登录会话吊销个人访问令牌")
	}

	var pat *entity.ApiTokens
	err = dao.ApiTokens.Ctx(ctx).Where(do.ApiTokens{Id: req.Id}).Scan(&pat)
	if err != nil {
		return nil, gerror.Wrap(err, "查询个人访问令牌失败")
	}
	if pat == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "访问令牌不存在")
	}
	if pat.UserId != authUser.UserId && !authUser.IsSuperAdmin() {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "无权吊销其他用户的访问令牌")
	}

	_, err = dao.ApiTokens.Ctx(ctx).
		Where(do.ApiTokens{Id: pat.Id}).
		Data(do.ApiTokens{RevokedAt: gtime.Now()}).
		Update()
	if err != nil {
		return nil, gerror.Wrap(err, "吊销个人访问令牌失败")
	}
	return &v1.RevokeRes{Revoked: true}, nil
}

func normalizeAndValidateScopes(raw []string, isSuperAdmin bool) ([]string, error) {
	if len(raw) == 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "必须至少指定一个授权范围")
	}
	seen := make(map[string]struct{}, len(raw))
	result := make([]string, 0, len(raw))
	for _, s := range raw {
		scope := strings.TrimSpace(s)
		if _, ok := allowedScopes[scope]; !ok {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "不支持的授权范围："+scope)
		}
		if scope == consts.ScopeAdminWrite && !isSuperAdmin {
			return nil, gerror.NewCode(gcode.CodeNotAuthorized, "普通用户不能签发管理员权限范围")
		}
		if _, dup := seen[scope]; !dup {
			seen[scope] = struct{}{}
			result = append(result, scope)
		}
	}
	return result, nil
}

func formatOptionalTime(t *gtime.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.Time.Format(time.RFC3339)
}
