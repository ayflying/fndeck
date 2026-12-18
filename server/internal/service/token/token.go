// Package token 实现个人访问令牌（PAT）的签发、列表查询与吊销逻辑。
package token

import (
	"context"
	"encoding/json"
	"strings"
	"time"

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
	if wsSlug := strings.TrimSpace(req.WorkspaceSlug); wsSlug != "" {
		ws, _, wsErr := s.wsSvc.RequireWorkspaceRole(ctx, wsSlug, consts.WorkspaceRoleViewer, "")
		if wsErr != nil {
			return nil, wsErr
		}
		workspaceId = ws.Id
		boundWorkspaceId = ws.Id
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
		Id:          tokenId,
		Name:        strings.TrimSpace(req.Name),
		TokenPrefix: tokenPrefix,
		WorkspaceId: boundWorkspaceId,
		Scopes:      scopes,
		ExpiresAt:   formatOptionalTime(expiresAt),
		Revoked:     false,
		CreatedAt:   time.Now().Format(time.RFC3339),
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

	items := make([]v1.TokenItem, 0, len(records))
	for _, r := range records {
		var scopes []string
		if r.Scopes != "" {
			_ = json.Unmarshal([]byte(r.Scopes), &scopes)
		}
		if scopes == nil {
			scopes = []string{}
		}
		items = append(items, v1.TokenItem{
			Id:          r.Id,
			Name:        r.Name,
			TokenPrefix: r.TokenPrefix,
			WorkspaceId: r.WorkspaceId,
			Scopes:      scopes,
			ExpiresAt:   formatOptionalTime(r.ExpiresAt),
			LastUsedAt:  formatOptionalTime(r.LastUsedAt),
			Revoked:     r.RevokedAt != nil && !r.RevokedAt.IsZero(),
			CreatedAt:   formatOptionalTime(r.CreatedAt),
		})
	}
	return &v1.ListRes{Items: items}, nil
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
