// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// AppReleases is the golang structure for table app_releases.
type AppReleases struct {
	Id             int64       `json:"id"             orm:"id"               ` // 发布版本主键 ID
	AppId          int64       `json:"appId"          orm:"app_id"           ` // 所属应用 ID
	VersionNo      int         `json:"versionNo"      orm:"version_no"       ` // 应用内递增版本号
	Mode           string      `json:"mode"           orm:"mode"             ` // 本次发布轨道：code / image
	ArtifactPath   string      `json:"artifactPath"   orm:"artifact_path"    ` // 代码包相对路径（位于 Hub 本地持久化卷）
	ArtifactSha256 string      `json:"artifactSha256" orm:"artifact_sha256"  ` // 代码包内容 SHA-256 校验值
	DepsHash       string      `json:"depsHash"       orm:"deps_hash"        ` // 依赖清单规范化哈希（用于命中节点缓存）
	EntryPoint     string      `json:"entryPoint"     orm:"entry_point"      ` // 热加载代码入口文件
	ImageRef       string      `json:"imageRef"       orm:"image_ref"        ` // 自定义容器镜像地址
	ContainerPort  int         `json:"containerPort"  orm:"container_port"   ` // 容器监听端口
	Status         string      `json:"status"         orm:"status"           ` // 发布状态：pending / building_deps / active / superseded / failed
	BuildLogs      string      `json:"buildLogs"      orm:"build_logs"       ` // 装包或发布阶段摘要日志
	Note           string      `json:"note"           orm:"note"             ` // 发布备注说明
	CreatedBy      int64       `json:"createdBy"      orm:"created_by"       ` // 发布操作人用户 ID
	CreatedAt      *gtime.Time `json:"createdAt"      orm:"created_at"       ` // 创建时间
	UpdatedAt      *gtime.Time `json:"updatedAt"      orm:"updated_at"       ` // 更新时间
	CommandJson    string      `json:"commandJson"    orm:"command_json"     ` // 自定义容器镜像覆盖启动命令 JSON 数组（如 ["node","server.js"]），代码热加载模式为空
	PortRoutesJson string      `json:"portRoutesJson" orm:"port_routes_json" ` // 自定义镜像多端口路径路由 JSON 数组（如 [{"path":"/api","port":8080}]），代码热加载模式为空
}
