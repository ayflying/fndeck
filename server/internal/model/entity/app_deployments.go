// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// AppDeployments is the golang structure for table app_deployments.
type AppDeployments struct {
	Id              int64       `json:"id"               orm:"id"               description:"部署记录主键 ID"`                                              // 部署记录主键 ID
	AppId           int64       `json:"app_id"           orm:"app_id"           description:"所属应用 ID"`                                                // 所属应用 ID
	NodeId          int64       `json:"node_id"          orm:"node_id"          description:"承接该应用副本的算力节点 ID"`                                        // 承接该应用副本的算力节点 ID
	DesiredReplicas int         `json:"desired_replicas" orm:"desired_replicas" description:"本节点期望最低副本数"`                                             // 本节点期望最低副本数
	MaxReplicas     int         `json:"max_replicas"     orm:"max_replicas"     description:"本节点允许自动扩容的最大副本数"`                                        // 本节点允许自动扩容的最大副本数
	ReadyReplicas   int         `json:"ready_replicas"   orm:"ready_replicas"   description:"本节点当前运行就绪副本数（由心跳回写）"`                                    // 本节点当前运行就绪副本数（由心跳回写）
	ActiveConns     int         `json:"active_conns"     orm:"active_conns"     description:"本节点该应用当前在途活跃连接数（由心跳回写）"`                                 // 本节点该应用当前在途活跃连接数（由心跳回写）
	Weight          int         `json:"weight"           orm:"weight"           description:"该节点后端路由权重（1~1000）"`                                      // 该节点后端路由权重（1~1000）
	Status          string      `json:"status"           orm:"status"           description:"节点部署状态：pending / running / sleeping / draining / error"` // 节点部署状态：pending / running / sleeping / draining / error
	Draining        bool        `json:"draining"         orm:"draining"         description:"是否处于排空下线中（true 时不再分配新请求与新长连接）"`                          // 是否处于排空下线中（true 时不再分配新请求与新长连接）
	EndpointsJson   string      `json:"endpoints_json"   orm:"endpoints_json"   description:"本节点各容器副本实时状态与本地端口映射清单（JSONB）"`                           // 本节点各容器副本实时状态与本地端口映射清单（JSONB）
	LastSyncAt      *gtime.Time `json:"last_sync_at"     orm:"last_sync_at"     description:"最近一次下发或心跳同步时间"`                                          // 最近一次下发或心跳同步时间
	CreatedAt       *gtime.Time `json:"created_at"       orm:"created_at"       description:"创建时间"`                                                   // 创建时间
	UpdatedAt       *gtime.Time `json:"updated_at"       orm:"updated_at"       description:"更新时间"`                                                   // 更新时间
	DeletedAt       *gtime.Time `json:"deleted_at"       orm:"deleted_at"       description:"软删除时间"`                                                  // 软删除时间
}
