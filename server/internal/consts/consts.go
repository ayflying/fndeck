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
	ScopeSQLRead    = "sql:read"
	ScopeSQLWrite   = "sql:write"
	ScopeNodesRead  = "nodes:read"
	ScopeAdminWrite = "admin:write"
)

// 节点驱动类型、可见策略与状态常量
const (
	DriverDocker     = "docker"
	DriverK3sKnative = "k3s-knative"

	PoolVisibilityPublic    = "public"
	PoolVisibilityWhitelist = "whitelist"
	PoolVisibilityAdminOnly = "admin_only"

	NodeStatusOnline   = "online"
	NodeStatusOffline  = "offline"
	NodeStatusDraining = "draining"

	// Hub 运行角色常量（默认 all 兼容单机；control 为中枢总控关闭公网业务流量；gateway 为纯边缘入口）
	HubRoleAll     = "all"
	HubRoleControl = "control"
	HubRoleGateway = "gateway"

	// 边缘网关状态与令牌前缀常量
	GatewayTokenPrefix    = "fng_"
	GatewayStatusOnline   = "online"
	GatewayStatusOffline  = "offline"
	GatewayStatusDraining = "draining"
	GatewayStatusDisabled = "disabled"

	DataEnginePG    = "pg"
	DataEngineRedis = "redis"

	DataModeStandalone     = "standalone"
	DataModePrimaryReplica = "primary_replica"
	DataModeSentinel       = "sentinel"
	DataModeCluster        = "cluster"
)

// 应用运行轨道、运行时、访问控制与状态常量
const (
	AppModeCode  = "code"
	AppModeImage = "image"

	RuntimeNode   = "node"
	RuntimeBun    = "bun"
	RuntimePython = "python"

	AppAuthPublic = "public"
	AppAuthToken  = "token"

	// 应用多实例路由策略常量
	RoutingLeastConn      = "least_conn"
	RoutingRoundRobin     = "round_robin"
	RoutingConsistentHash = "consistent_hash"

	// 四层裸 TCP / UDP(KCP) 协议与默认端口池范围
	ProtocolTCP      = "tcp"
	ProtocolUDP      = "udp"
	DefaultL4PortMin = 30000
	DefaultL4PortMax = 39999

	AppStatusCreated   = "created"
	AppStatusDeploying = "deploying"
	AppStatusMigrating = "migrating"
	AppStatusSleeping  = "sleeping"
	AppStatusRunning   = "running"
	AppStatusError     = "error"

	// 跨节点池异步迁移任务状态与执行阶段常量
	MigrationStatusRunning    = "running"
	MigrationStatusSucceeded  = "succeeded"
	MigrationStatusRolledBack = "rolled_back"
	MigrationStatusFailed     = "failed"

	MigrationStagePreflight    = "preflight"
	MigrationStageMigratePG    = "migrate_pg"
	MigrationStageMigrateRedis = "migrate_redis"
	MigrationStageDeployTarget = "deploy_target"
	MigrationStageCutover      = "cutover"
	MigrationStageCleanup      = "cleanup"
	MigrationStageRollingBack  = "rolling_back"
	MigrationStageDone         = "done"

	ReleaseStatusPending      = "pending"
	ReleaseStatusBuildingDeps = "building_deps"
	ReleaseStatusActive       = "active"
	ReleaseStatusSuperseded   = "superseded"
	ReleaseStatusFailed       = "failed"

	// MaxRetainedAppVersions 单个应用的代码/镜像发布版本及节点本地解压目录最多保留的历史版本数。
	MaxRetainedAppVersions = 5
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
