// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// AppReleases is the golang structure of table app_releases for DAO operations like Where/Data.
type AppReleases struct {
	g.Meta         `orm:"table:app_releases, do:true"`
	Id             any         // 发布版本主键 ID
	AppId          any         // 所属应用 ID
	VersionNo      any         // 应用内递增版本号
	Mode           any         // 本次发布轨道：code / image
	ArtifactPath   any         // 代码包相对路径（位于 Hub 本地持久化卷）
	ArtifactSha256 any         // 代码包内容 SHA-256 校验值
	DepsHash       any         // 依赖清单规范化哈希（用于命中节点缓存）
	EntryPoint     any         // 热加载代码入口文件
	ImageRef       any         // 自定义容器镜像地址
	ContainerPort  any         // 容器监听端口
	Status         any         // 发布状态：pending / building_deps / active / superseded / failed
	BuildLogs      any         // 装包或发布阶段摘要日志
	Note           any         // 发布备注说明
	CreatedBy      any         // 发布操作人用户 ID
	CreatedAt      *gtime.Time // 创建时间
	UpdatedAt      *gtime.Time // 更新时间
	CommandJson    any         // 自定义容器镜像覆盖启动命令 JSON 数组（如 ["node","server.js"]），代码热加载模式为空
	PortRoutesJson any         // 自定义镜像多端口路径路由 JSON 数组（如 [{"path":"/api","port":8080}]），代码热加载模式为空
}
