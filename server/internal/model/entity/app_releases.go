// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// AppReleases is the golang structure for table app_releases.
type AppReleases struct {
	Id             int64       `json:"id"               orm:"id"              description:"发布版本主键 ID"`                                                   // 发布版本主键 ID
	AppId          int64       `json:"app_id"           orm:"app_id"          description:"所属应用 ID"`                                                     // 所属应用 ID
	VersionNo      int         `json:"version_no"       orm:"version_no"      description:"应用内递增版本号"`                                                    // 应用内递增版本号
	Mode           string      `json:"mode"             orm:"mode"            description:"本次发布轨道：code / image"`                                         // 本次发布轨道：code / image
	ArtifactPath   string      `json:"artifact_path"    orm:"artifact_path"   description:"代码包相对路径（位于 Hub 本地持久化卷）"`                                      // 代码包相对路径（位于 Hub 本地持久化卷）
	ArtifactSha256 string      `json:"artifact_sha_256" orm:"artifact_sha256" description:"代码包内容 SHA-256 校验值"`                                           // 代码包内容 SHA-256 校验值
	DepsHash       string      `json:"deps_hash"        orm:"deps_hash"       description:"依赖清单规范化哈希（用于命中节点缓存）"`                                         // 依赖清单规范化哈希（用于命中节点缓存）
	EntryPoint     string      `json:"entry_point"      orm:"entry_point"     description:"热加载代码入口文件"`                                                   // 热加载代码入口文件
	ImageRef       string      `json:"image_ref"        orm:"image_ref"       description:"自定义容器镜像地址"`                                                   // 自定义容器镜像地址
	ContainerPort  int         `json:"container_port"   orm:"container_port"  description:"容器监听端口"`                                                      // 容器监听端口
	Status         string      `json:"status"           orm:"status"          description:"发布状态：pending / building_deps / active / superseded / failed"` // 发布状态：pending / building_deps / active / superseded / failed
	BuildLogs      string      `json:"build_logs"       orm:"build_logs"      description:"装包或发布阶段摘要日志"`                                                 // 装包或发布阶段摘要日志
	Note           string      `json:"note"             orm:"note"            description:"发布备注说明"`                                                      // 发布备注说明
	CreatedBy      int64       `json:"created_by"       orm:"created_by"      description:"发布操作人用户 ID"`                                                  // 发布操作人用户 ID
	CreatedAt      *gtime.Time `json:"created_at"       orm:"created_at"      description:"创建时间"`                                                        // 创建时间
	UpdatedAt      *gtime.Time `json:"updated_at"       orm:"updated_at"      description:"更新时间"`                                                        // 更新时间
	CommandJson    string      `json:"command_json"     orm:"command_json"    description:"自定义容器镜像覆盖启动命令 JSON 数组（如 [\"node\",\"server.js\"]），代码热加载模式为空"` // 自定义容器镜像覆盖启动命令 JSON 数组（如 ["node","server.js"]），代码热加载模式为空
}
