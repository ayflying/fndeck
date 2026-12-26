// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// AppDeployments is the golang structure of table app_deployments for DAO operations like Where/Data.
type AppDeployments struct {
	g.Meta          `orm:"table:app_deployments, do:true"`
	Id              any         // 部署记录主键 ID
	AppId           any         // 所属应用 ID
	NodeId          any         // 承接该应用副本的算力节点 ID
	DesiredReplicas any         // 本节点期望最低副本数
	MaxReplicas     any         // 本节点允许自动扩容的最大副本数
	ReadyReplicas   any         // 本节点当前运行就绪副本数（由心跳回写）
	ActiveConns     any         // 本节点该应用当前在途活跃连接数（由心跳回写）
	Weight          any         // 该节点后端路由权重（1~1000）
	Status          any         // 节点部署状态：pending / running / sleeping / draining / error
	Draining        any         // 是否处于排空下线中（true 时不再分配新请求与新长连接）
	EndpointsJson   any         // 本节点各容器副本实时状态与本地端口映射清单（JSONB）
	LastSyncAt      *gtime.Time // 最近一次下发或心跳同步时间
	CreatedAt       *gtime.Time // 创建时间
	UpdatedAt       *gtime.Time // 更新时间
	DeletedAt       *gtime.Time // 软删除时间
}
