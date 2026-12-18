package consts

// 系统级角色常量
const (
	SystemRoleSuperAdmin = "super_admin"
	SystemRoleUser       = "user"
)

// 工作空间级角色常量（按权限等级递增）
const (
	WorkspaceRoleViewer = "viewer"
	WorkspaceRoleDev    = "developer"
	WorkspaceRoleOwner  = "workspace_owner"
)

// 账号状态常量
const (
	UserStatusDisabled = 0
	UserStatusActive   = 1
)

// 认证来源类型常量
const (
	AuthTypeJWT = "jwt"
	AuthTypePAT = "pat"
)

// 个人访问令牌（PAT）前缀与授权范围常量
const (
	PATPrefix = "fnd_"

	ScopeAll        = "*"
	ScopeAppsRead   = "apps:read"
	ScopeAppsWrite  = "apps:write"
	ScopeLogsRead   = "logs:read"
	ScopeEnvWrite   = "env:write"
	ScopeKVRead     = "kv:read"
	ScopeKVWrite    = "kv:write"
	ScopeNodesRead  = "nodes:read"
	ScopeAdminWrite = "admin:write"
)

// WorkspaceRoleRank 返回空间角色权重，用于统一比较“至少具备某角色”的权限检查。
func WorkspaceRoleRank(role string) int {
	switch role {
	case WorkspaceRoleViewer:
		return 1
	case WorkspaceRoleDev:
		return 2
	case WorkspaceRoleOwner:
		return 3
	default:
		return 0
	}
}
