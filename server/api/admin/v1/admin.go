package v1

import (
	"github.com/gogf/gf/v2/frame/g"

	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/casdoor"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
	"github.com/ayflying/fndeck/server/internal/service/sysconfig"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
)

// ==================== 仪表盘 ====================

// DashboardReq 获取首页实时运行仪表盘汇总数据。
type DashboardReq struct {
	g.Meta          `path:"/dashboard" method:"get" tags:"仪表盘" summary:"获取实时运行仪表盘汇总"`
	Ws              string `in:"query" json:"ws"      dc:"可选工作空间 slug"`
	Minutes         int    `in:"query" json:"minutes" v:"min:0|max:60" dc:"趋势时间窗（15 或 60 分钟，默认 60）"`
	ResourceMinutes int    `in:"query" json:"resource_minutes" d:"60" v:"in:15,60,360,1440" dc:"资源历史时间窗，单位分钟"`
	ResourceUID     string `in:"query" json:"resource_uid" v:"max-length:64" dc:"仅筛选资源历史，省略时聚合所有可见节点"`
}

// DashboardResource 为单台可见节点的最后一次心跳快照；离线或过期时指标为空。
type DashboardResource struct {
	UID     string             `json:"uid"`
	Name    string             `json:"name"`
	Pool    string             `json:"pool"`
	Online  bool               `json:"online"`
	Time    int64              `json:"time"`
	Metrics map[string]float64 `json:"metrics"`
}

// DashboardResourcePoint 中未采集的指标不补零，时间戳为 Unix 秒。
type DashboardResourcePoint struct {
	Time    int64              `json:"time"`
	Metrics map[string]float64 `json:"metrics"`
}

// DashboardPoolSummary 节点池资源与健康摘要。
type DashboardPoolSummary struct {
	Id          int64   `json:"id"`
	Slug        string  `json:"slug"`
	Name        string  `json:"name"`
	DriverType  string  `json:"driver_type"`
	OnlineNodes int     `json:"online_nodes"`
	TotalNodes  int     `json:"total_nodes"`
	AvgCPUPct   float64 `json:"avg_cpu_pct"`
	AvgMemPct   float64 `json:"avg_mem_pct"`
}

// DashboardRecentEvent 最近发版与平台动态项。
type DashboardRecentEvent struct {
	Time      string `json:"time"`
	Kind      string `json:"kind"` // release / node
	Title     string `json:"title"`
	Detail    string `json:"detail"`
	Status    string `json:"status"`
	Workspace string `json:"workspace,omitempty"`
	App       string `json:"app,omitempty"`
	AppId     int64  `json:"app_id,omitempty"`
}

// DashboardRes 首页仪表盘完整响应。
type DashboardRes struct {
	Version            string                      `json:"version"`
	HubMode            string                      `json:"hub_mode"`
	KVBackend          string                      `json:"kv_backend"`
	ArtifactBackend    string                      `json:"artifact_backend"`
	OTLPEnabled        bool                        `json:"otlp_enabled"`
	OTLPExternalURLTpl string                      `json:"otlp_external_url_tpl"`
	OnlineNodes        int                         `json:"online_nodes"`
	TotalNodes         int                         `json:"total_nodes"`
	K3sOnlineNodes     int                         `json:"k3s_online_nodes"`
	DockerOnlineNodes  int                         `json:"docker_online_nodes"`
	RunningApps        int                         `json:"running_apps"`
	TotalApps          int                         `json:"total_apps"`
	TotalReplicas      int                         `json:"total_replicas"`
	Traffic            telemetry.DashboardSnapshot `json:"traffic"`
	Pools              []DashboardPoolSummary      `json:"pools"`
	RecentEvents       []DashboardRecentEvent      `json:"recent_events"`
	Resources          []DashboardResource         `json:"resources"`
	ResourceSeries     []DashboardResourcePoint    `json:"resource_series"`
	AppStatuses        map[string]int              `json:"app_statuses"`
}

// ==================== 用户管理（仅 super_admin） ====================

// GroupBrief 用户所属用户组简要信息。
type GroupBrief struct {
	Id   int64  `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// AdminUserItem 平台用户管理展示结构。
type AdminUserItem struct {
	Id          int64        `json:"id"`
	Username    string       `json:"username"`
	Email       string       `json:"email"`
	DisplayName string       `json:"display_name"`
	AvatarUrl   string       `json:"avatar_url"`
	SystemRole  string       `json:"system_role"`
	Status      int          `json:"status"`
	Groups      []GroupBrief `json:"groups"`
	LastLoginAt string       `json:"last_login_at"`
	CreatedAt   string       `json:"created_at"`
}

// ListUsersReq 查询平台用户列表。
type ListUsersReq struct {
	g.Meta  `path:"/admin/users" method:"get" tags:"用户管理" summary:"获取平台用户列表"`
	Keyword string `in:"query" json:"keyword"  dc:"按用户名/邮箱/昵称模糊搜索"`
	Status  *int   `in:"query" json:"status"   dc:"按状态筛选（1正常/0禁用）"`
	GroupId int64  `in:"query" json:"group_id" dc:"按所属用户组 ID 筛选"`
}

// ListUsersRes 平台用户列表响应。
type ListUsersRes struct {
	Items []AdminUserItem `json:"items"`
}

// CreateUserReq 超管新建平台用户。
type CreateUserReq struct {
	g.Meta      `path:"/admin/users" method:"post" tags:"用户管理" summary:"新建平台用户"`
	Username    string  `json:"username"     v:"required|length:3,32|regex:^[a-zA-Z0-9_-]+$" dc:"登录用户名"`
	Email       string  `json:"email"        v:"required|email|max-length:128"             dc:"邮箱地址"`
	Password    string  `json:"password"     v:"required|length:8,72"                      dc:"初始密码（至少8位）"`
	DisplayName string  `json:"display_name" v:"max-length:64"                             dc:"显示昵称"`
	SystemRole  string  `json:"system_role"  v:"in:super_admin,user,"                      dc:"系统角色（默认 user）"`
	GroupIds    []int64 `json:"group_ids"                                                  dc:"可选初始加入的用户组 ID 列表"`
}

// CreateUserRes 新建用户响应。
type CreateUserRes struct {
	User AdminUserItem `json:"user"`
}

// UpdateUserReq 超管编辑用户信息、角色、启用状态、重置密码或调整用户组。
type UpdateUserReq struct {
	g.Meta      `path:"/admin/users/{id}" method:"patch" tags:"用户管理" summary:"更新平台用户"`
	Id          int64    `in:"path" v:"required|min:1" dc:"用户 ID"`
	Email       *string  `json:"email"        v:"email|max-length:128"`
	DisplayName *string  `json:"display_name" v:"max-length:64"`
	SystemRole  *string  `json:"system_role"  v:"in:super_admin,user"`
	Status      *int     `json:"status"       v:"in:0,1"`
	Password    *string  `json:"password"     v:"length:8,72" dc:"可选：重置密码"`
	GroupIds    *[]int64 `json:"group_ids"                    dc:"可选：覆盖所属用户组 ID 列表"`
}

// UpdateUserRes 更新用户响应。
type UpdateUserRes struct {
	User AdminUserItem `json:"user"`
}

// DeleteUserReq 超管删除平台用户。
type DeleteUserReq struct {
	g.Meta `path:"/admin/users/{id}" method:"delete" tags:"用户管理" summary:"删除平台用户"`
	Id     int64 `in:"path" v:"required|min:1" dc:"用户 ID"`
}

// DeleteUserRes 删除用户响应。
type DeleteUserRes struct {
	Deleted bool `json:"deleted"`
}

// ==================== 用户组管理（仅 super_admin） ====================

// GroupQuota 用户组资源配额模板。
type GroupQuota struct {
	MaxApps          int     `json:"max_apps"`
	MaxReplicas      int     `json:"max_replicas"`
	MaxCPUCores      float64 `json:"max_cpu_cores"`
	MaxMemoryMB      int     `json:"max_memory_mb"`
	AllowCustomImage bool    `json:"allow_custom_image"`
	AllowPostgres    bool    `json:"allow_postgres"`
}

// GroupMemberBrief 组成员简要信息。
type GroupMemberBrief struct {
	Id          int64  `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
}

// AdminGroupItem 用户组完整展示结构。
type AdminGroupItem struct {
	Id             int64              `json:"id"`
	Slug           string             `json:"slug"`
	Name           string             `json:"name"`
	Description    string             `json:"description"`
	Quota          GroupQuota         `json:"quota"`
	AllowedPoolIds []int64            `json:"allowed_pool_ids"`
	Members        []GroupMemberBrief `json:"members"`
	CreatedAt      string             `json:"created_at"`
}

// ListGroupsReq 获取用户组列表。
type ListGroupsReq struct {
	g.Meta `path:"/admin/groups" method:"get" tags:"用户组管理" summary:"获取用户组列表"`
}

// ListGroupsRes 用户组列表响应。
type ListGroupsRes struct {
	Items []AdminGroupItem `json:"items"`
}

// CreateGroupReq 新建用户组。
type CreateGroupReq struct {
	g.Meta         `path:"/admin/groups" method:"post" tags:"用户组管理" summary:"新建用户组"`
	Slug           string      `json:"slug"             v:"required|length:2,32|regex:^[a-z0-9][a-z0-9-]*[a-z0-9]$"`
	Name           string      `json:"name"             v:"required|length:1,64"`
	Description    string      `json:"description"      v:"max-length:255"`
	Quota          *GroupQuota `json:"quota"`
	AllowedPoolIds []int64     `json:"allowed_pool_ids"`
	MemberUserIds  []int64     `json:"member_user_ids"`
}

// CreateGroupRes 新建用户组响应。
type CreateGroupRes struct {
	Group AdminGroupItem `json:"group"`
}

// UpdateGroupReq 更新用户组配置、配额模板、授权节点池与成员。
type UpdateGroupReq struct {
	g.Meta         `path:"/admin/groups/{id}" method:"patch" tags:"用户组管理" summary:"更新用户组"`
	Id             int64       `in:"path" v:"required|min:1"`
	Name           *string     `json:"name"             v:"length:1,64"`
	Description    *string     `json:"description"      v:"max-length:255"`
	Quota          *GroupQuota `json:"quota"`
	AllowedPoolIds *[]int64    `json:"allowed_pool_ids"`
	MemberUserIds  *[]int64    `json:"member_user_ids"`
}

// UpdateGroupRes 更新用户组响应。
type UpdateGroupRes struct {
	Group AdminGroupItem `json:"group"`
}

// DeleteGroupReq 删除用户组。
type DeleteGroupReq struct {
	g.Meta `path:"/admin/groups/{id}" method:"delete" tags:"用户组管理" summary:"删除用户组"`
	Id     int64 `in:"path" v:"required|min:1"`
}

// DeleteGroupRes 删除用户组响应。
type DeleteGroupRes struct {
	Deleted bool `json:"deleted"`
}

// ==================== 系统管理（OTLP / S3 / 平台策略，仅 super_admin） ====================

// GetSettingsReq 读取全部系统管理动态配置（脱敏）。
type GetSettingsReq struct {
	g.Meta `path:"/admin/settings" method:"get" tags:"系统管理" summary:"读取系统动态配置（OTLP/S3/平台策略）"`
}

// GetSettingsRes 系统动态配置响应。
type GetSettingsRes struct {
	Settings sysconfig.SanitizedSettingsView `json:"settings"`
}

// SaveOTLPReq 保存并热生效 OTLP 日志与指标配置。
type SaveOTLPReq struct {
	g.Meta             `path:"/admin/settings/otlp" method:"put" tags:"系统管理" summary:"保存并热生效 OTLP 配置"`
	Enabled            bool              `json:"enabled"`
	EnableLogs         bool              `json:"enable_logs"`
	EnableMetrics      bool              `json:"enable_metrics"`
	Protocol           string            `json:"protocol"`
	Endpoint           string            `json:"endpoint"`
	LogsEndpoint       string            `json:"logs_endpoint"`
	MetricsEndpoint    string            `json:"metrics_endpoint"`
	ServiceName        string            `json:"service_name"`
	StreamName         string            `json:"stream_name"`
	MetricsIntervalSec int               `json:"metrics_interval_sec"`
	Headers            map[string]string `json:"headers"`
	ExternalURLTpl     string            `json:"external_url_tpl"`
}

// SaveOTLPRes 保存 OTLP 配置响应。
type SaveOTLPRes struct {
	Settings sysconfig.SanitizedSettingsView `json:"settings"`
}

// TestOTLPReq 发送真实 OTLP 测试探针。
type TestOTLPReq struct {
	g.Meta             `path:"/admin/settings/otlp/test" method:"post" tags:"系统管理" summary:"测试 OTLP 日志与指标连通性"`
	EnableLogs         bool              `json:"enable_logs"`
	EnableMetrics      bool              `json:"enable_metrics"`
	Protocol           string            `json:"protocol"`
	Endpoint           string            `json:"endpoint"`
	LogsEndpoint       string            `json:"logs_endpoint"`
	MetricsEndpoint    string            `json:"metrics_endpoint"`
	ServiceName        string            `json:"service_name"`
	StreamName         string            `json:"stream_name"`
	MetricsIntervalSec int               `json:"metrics_interval_sec"`
	Headers            map[string]string `json:"headers"`
}

// TestOTLPRes OTLP 测试探针结果。
type TestOTLPRes struct {
	Ok     bool           `json:"ok"`
	Detail map[string]any `json:"detail"`
}

// SaveS3Req 保存并热生效 S3 对象存储配置。
type SaveS3Req struct {
	g.Meta    `path:"/admin/settings/s3" method:"put" tags:"系统管理" summary:"保存并热生效 S3 对象存储配置"`
	Enabled   bool   `json:"enabled"`
	Endpoint  string `json:"endpoint"`
	Bucket    string `json:"bucket"`
	Region    string `json:"region"`
	Prefix    string `json:"prefix"`
	AccessKey string `json:"access_key"`
	SecretKey string `json:"secret_key"`
	PathStyle bool   `json:"path_style"`
}

// SaveS3Res 保存 S3 配置响应。
type SaveS3Res struct {
	Settings sysconfig.SanitizedSettingsView `json:"settings"`
}

// TestS3Req 测试 S3 桶连通性。
type TestS3Req struct {
	g.Meta    `path:"/admin/settings/s3/test" method:"post" tags:"系统管理" summary:"测试 S3 桶读写连通性"`
	Endpoint  string `json:"endpoint"`
	Bucket    string `json:"bucket"`
	Region    string `json:"region"`
	Prefix    string `json:"prefix"`
	AccessKey string `json:"access_key"`
	SecretKey string `json:"secret_key"`
	PathStyle bool   `json:"path_style"`
}

// TestS3Res S3 连通性测试结果。
type TestS3Res struct {
	Ok      bool   `json:"ok"`
	Message string `json:"message"`
}

// SaveGeneralReq 保存平台基础策略配置。
type SaveGeneralReq struct {
	g.Meta             `path:"/admin/settings/general" method:"put" tags:"系统管理" summary:"保存平台基础策略"`
	AllowRegister      bool   `json:"allow_register"`
	SiteTitle          string `json:"site_title"`
	DefaultDomain      string `json:"default_domain"`
	EnableHTTPS        *bool  `json:"enable_https"`
	DefaultUserGroupId int64  `json:"default_user_group_id"`
	ICPNumber          string `json:"icp_number"`
	PSBNumber          string `json:"psb_number"`
	PSBUrl             string `json:"psb_url"`
	FooterText         string `json:"footer_text"`
	AnalyticsCode      string `json:"analytics_code"`
}

// SaveGeneralRes 保存基础策略响应。
type SaveGeneralRes struct {
	Settings sysconfig.SanitizedSettingsView `json:"settings"`
}

// SaveAntiAbuseReq 保存并热生效平台防刷保护配置（全局总上限 + 统一单用户上限，独立于计费开关）。
type SaveAntiAbuseReq struct {
	g.Meta  `path:"/admin/settings/anti-abuse" method:"put" tags:"系统管理" summary:"保存平台防刷保护配置"`
	Enabled bool                    `json:"enabled"`
	Global  billing.AntiAbuseLimits `json:"global"`
	PerUser billing.AntiAbuseLimits `json:"per_user"`
}

// SaveAntiAbuseRes 保存平台防刷保护配置响应。
type SaveAntiAbuseRes struct {
	Settings sysconfig.SanitizedSettingsView `json:"settings"`
}

// SaveSecurityReq 保存并热生效安全防护配置（真实 IP 限流、黑白名单、自动封禁、泛域名 404 负缓存与冷启动闸门）。
type SaveSecurityReq struct {
	g.Meta                  `path:"/admin/settings/security" method:"put" tags:"系统管理" summary:"保存平台安全防护配置"`
	Enabled                 bool     `json:"enabled"`
	TrustedProxies          []string `json:"trusted_proxies"`
	TrustCDNHeaders         bool     `json:"trust_cdn_headers"`
	IPPerSecQPS             int      `json:"ip_per_sec_qps"`
	AutoBanEnabled          bool     `json:"auto_ban_enabled"`
	AutoBanWindowSec        int      `json:"auto_ban_window_sec"`
	AutoBanThreshold        int      `json:"auto_ban_threshold"`
	AutoBanDurationSec      int      `json:"auto_ban_duration_sec"`
	BlockSuspiciousScan     bool     `json:"block_suspicious_scan"`
	SubdomainNotFoundTTLSec int      `json:"subdomain_not_found_ttl_sec"`
	ColdStartMaxConcurrent  int      `json:"cold_start_max_concurrent"`
	ColdStartIPPerMin       int      `json:"cold_start_ip_per_min"`
	WhitelistIPs            []string `json:"whitelist_ips"`
	BlacklistIPs            []string `json:"blacklist_ips"`
}

// SaveSecurityRes 保存平台安全防护配置响应。
type SaveSecurityRes struct {
	Settings sysconfig.SanitizedSettingsView `json:"settings"`
}

// ListSecurityBansReq 查询当前实时生效的临时封禁 IP 列表与当前管理端识别到的真实 IP。
type ListSecurityBansReq struct {
	g.Meta `path:"/admin/settings/security/bans" method:"get" tags:"系统管理" summary:"查询当前临时封禁 IP 列表"`
}

// ListSecurityBansRes 临时封禁列表响应。
type ListSecurityBansRes struct {
	ClientIP string               `json:"client_ip"`
	Bans     []secguard.BanRecord `json:"bans"`
}

// UnbanSecurityIPReq 解除指定 IP（或 "*" 解除全部）临时封禁。
type UnbanSecurityIPReq struct {
	g.Meta `path:"/admin/settings/security/bans" method:"delete" tags:"系统管理" summary:"解除临时封禁 IP"`
	IP     string `in:"query" json:"ip" v:"required"`
}

// UnbanSecurityIPRes 解封结果响应。
type UnbanSecurityIPRes struct {
	Removed int `json:"removed"`
}

// SaveCasdoorReq 保存并热生效 Casdoor 单点登录配置。
type SaveCasdoorReq struct {
	g.Meta                `path:"/admin/settings/casdoor" method:"put" tags:"系统管理" summary:"保存并热生效 Casdoor 认证配置"`
	Enabled               bool   `json:"enabled"`
	Endpoint              string `json:"endpoint"`
	ClientId              string `json:"client_id"`
	ClientSecret          string `json:"client_secret"`
	OrganizationName      string `json:"organization_name"`
	ApplicationName       string `json:"application_name"`
	Certificate           string `json:"certificate"`
	RedirectURI           string `json:"redirect_uri"`
	AutoCreateUser        bool   `json:"auto_create_user"`
	DisableLocalUserLogin bool   `json:"disable_local_user_login"`
}

// SaveCasdoorRes 保存 Casdoor 配置响应。
type SaveCasdoorRes struct {
	Settings sysconfig.SanitizedSettingsView `json:"settings"`
}

// TestCasdoorReq 测试 Casdoor OIDC 服务连通性与证书配置。
type TestCasdoorReq struct {
	g.Meta           `path:"/admin/settings/casdoor/test" method:"post" tags:"系统管理" summary:"测试 Casdoor 连通性与配置"`
	Endpoint         string `json:"endpoint"`
	ClientId         string `json:"client_id"`
	ClientSecret     string `json:"client_secret"`
	OrganizationName string `json:"organization_name"`
	ApplicationName  string `json:"application_name"`
	Certificate      string `json:"certificate"`
	RedirectURI      string `json:"redirect_uri"`
}

// TestCasdoorRes Casdoor 连通性测试结果。
type TestCasdoorRes struct {
	Ok      bool   `json:"ok"`
	Message string `json:"message"`
}

// ==================== 平台审计日志（仅 super_admin） ====================

// AuditLogItem 审计日志列表展示结构。
type AuditLogItem struct {
	Id            int64  `json:"id"`
	ActorUserId   int64  `json:"actor_user_id"`
	ActorUsername string `json:"actor_username"`
	Action        string `json:"action"`
	ResourceType  string `json:"resource_type"`
	ResourceId    string `json:"resource_id"`
	DetailJson    string `json:"detail_json"`
	ClientIp      string `json:"client_ip"`
	CreatedAt     string `json:"created_at"`
}

// ListAuditLogsReq 查询平台关键操作审计日志。
type ListAuditLogsReq struct {
	g.Meta       `path:"/admin/audit-logs" method:"get" tags:"审计日志" summary:"查询平台操作审计日志"`
	Action       string `in:"query" json:"action"        dc:"按事件标识筛选（如 app.create）"`
	ResourceType string `in:"query" json:"resource_type" dc:"按资源类型筛选（如 app/user/settings）"`
	Actor        string `in:"query" json:"actor"         dc:"按操作人用户名筛选"`
	Keyword      string `in:"query" json:"keyword"       dc:"按资源标识或详情模糊搜索"`
	Limit        int    `in:"query" json:"limit"         v:"min:0|max:200" dc:"返回条数（默认 50，最大 200）"`
}

// ListAuditLogsRes 审计日志查询响应。
type ListAuditLogsRes struct {
	Items []AuditLogItem `json:"items"`
}

// ToOTLPConfig 将请求转换为遥测配置结构。
func (r *SaveOTLPReq) ToOTLPConfig() telemetry.OTLPConfig {
	return telemetry.OTLPConfig{
		Enabled:            r.Enabled,
		EnableLogs:         r.EnableLogs,
		EnableMetrics:      r.EnableMetrics,
		Protocol:           r.Protocol,
		Endpoint:           r.Endpoint,
		LogsEndpoint:       r.LogsEndpoint,
		MetricsEndpoint:    r.MetricsEndpoint,
		ServiceName:        r.ServiceName,
		StreamName:         r.StreamName,
		MetricsIntervalSec: r.MetricsIntervalSec,
		Headers:            r.Headers,
		ExternalURLTpl:     r.ExternalURLTpl,
	}
}

// ToOTLPConfig 将测试请求转换为遥测配置结构。
func (r *TestOTLPReq) ToOTLPConfig() telemetry.OTLPConfig {
	return telemetry.OTLPConfig{
		Enabled:            true,
		EnableLogs:         r.EnableLogs,
		EnableMetrics:      r.EnableMetrics,
		Protocol:           r.Protocol,
		Endpoint:           r.Endpoint,
		LogsEndpoint:       r.LogsEndpoint,
		MetricsEndpoint:    r.MetricsEndpoint,
		ServiceName:        r.ServiceName,
		StreamName:         r.StreamName,
		MetricsIntervalSec: r.MetricsIntervalSec,
		Headers:            r.Headers,
	}
}

// ToS3Config 将请求转换为 S3 配置结构。
func (r *SaveS3Req) ToS3Config() artifact.S3Config {
	return artifact.S3Config{
		Enabled:   r.Enabled,
		Endpoint:  r.Endpoint,
		Bucket:    r.Bucket,
		Region:    r.Region,
		Prefix:    r.Prefix,
		AccessKey: r.AccessKey,
		SecretKey: r.SecretKey,
		PathStyle: r.PathStyle,
	}
}

// ToS3Config 将测试请求转换为 S3 配置结构。
func (r *TestS3Req) ToS3Config() artifact.S3Config {
	return artifact.S3Config{
		Enabled:   true,
		Endpoint:  r.Endpoint,
		Bucket:    r.Bucket,
		Region:    r.Region,
		Prefix:    r.Prefix,
		AccessKey: r.AccessKey,
		SecretKey: r.SecretKey,
		PathStyle: r.PathStyle,
	}
}

// ToCasdoorConfig 将保存请求转换为 Casdoor 配置结构。
func (r *SaveCasdoorReq) ToCasdoorConfig() casdoor.Config {
	return casdoor.Config{
		Enabled:               r.Enabled,
		Endpoint:              r.Endpoint,
		ClientId:              r.ClientId,
		ClientSecret:          r.ClientSecret,
		OrganizationName:      r.OrganizationName,
		ApplicationName:       r.ApplicationName,
		Certificate:           r.Certificate,
		RedirectURI:           r.RedirectURI,
		AutoCreateUser:        r.AutoCreateUser,
		DisableLocalUserLogin: r.DisableLocalUserLogin,
	}
}

// ToCasdoorConfig 将测试请求转换为 Casdoor 配置结构。
func (r *TestCasdoorReq) ToCasdoorConfig() casdoor.Config {
	return casdoor.Config{
		Enabled:          true,
		Endpoint:         r.Endpoint,
		ClientId:         r.ClientId,
		ClientSecret:     r.ClientSecret,
		OrganizationName: r.OrganizationName,
		ApplicationName:  r.ApplicationName,
		Certificate:      r.Certificate,
		RedirectURI:      r.RedirectURI,
	}
}
