// Package bizctx 定义贯穿请求链路的认证用户上下文模型与权限边界辅助方法。
package bizctx

import (
	"context"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/consts"
)

type ctxKeyType struct{}

var authUserCtxKey = ctxKeyType{}

// AuthUser 表示当前通过 JWT 或 PAT 认证后的调用方身份与边界约束。
type AuthUser struct {
	UserId         int64
	Username       string
	Email          string
	DisplayName    string
	AvatarUrl      string
	SystemRole     string
	AuthType       string   // jwt 或 pat
	PATId          int64    // 若为 PAT 认证，记录令牌主键 ID
	PATWorkspaceId int64    // 若大于 0，表示该 PAT 仅允许操作此工作空间
	PATScopes      []string // 若为 PAT 认证，记录允许的权限范围列表
}

// WithAuthUser 将认证用户信息写入 context。
func WithAuthUser(ctx context.Context, user *AuthUser) context.Context {
	return context.WithValue(ctx, authUserCtxKey, user)
}

// GetAuthUser 从 context 读取认证用户信息；未登录返回 nil。
func GetAuthUser(ctx context.Context) *AuthUser {
	if ctx == nil {
		return nil
	}
	u, _ := ctx.Value(authUserCtxKey).(*AuthUser)
	return u
}

// MustAuthUser 获取已认证用户，若缺失则返回未授权错误。
func MustAuthUser(ctx context.Context) (*AuthUser, error) {
	u := GetAuthUser(ctx)
	if u == nil {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "请先登录或提供有效的访问令牌")
	}
	return u, nil
}

// IsSuperAdmin 判断当前用户是否具备平台超级管理员身份。
func (u *AuthUser) IsSuperAdmin() bool {
	return u != nil && u.SystemRole == consts.SystemRoleSuperAdmin
}

// AllowsWorkspace 判断当前凭证是否被允许操作目标工作空间。
// JWT 不受单空间限制；PAT 若绑定了 workspace_id，则只能访问该工作空间（即使超管签发也严格生效）。
func (u *AuthUser) AllowsWorkspace(workspaceId int64) bool {
	if u == nil {
		return false
	}
	if u.AuthType != consts.AuthTypePAT || u.PATWorkspaceId <= 0 {
		return true
	}
	return u.PATWorkspaceId == workspaceId
}

// HasScope 判断当前凭证是否具备指定 scope。
// JWT 继承用户完整角色权限；PAT 必须显式包含 "*" 或目标 scope。
func (u *AuthUser) HasScope(requiredScope string) bool {
	if u == nil {
		return false
	}
	if u.AuthType != consts.AuthTypePAT || requiredScope == "" {
		return true
	}
	for _, s := range u.PATScopes {
		if s == consts.ScopeAll || s == requiredScope {
			return true
		}
	}
	return false
}
