package v1

import "github.com/gogf/gf/v2/frame/g"

// DataPoolItem 数据资源池摘要（支持 PG 数据池与 Redis 数据池）。
type DataPoolItem struct {
	Id                int64   `json:"id"                 dc:"数据池主键 ID"`
	Slug              string  `json:"slug"               dc:"数据池唯一标识"`
	Name              string  `json:"name"               dc:"数据池显示名称"`
	EngineType        string  `json:"engine_type"        dc:"底层引擎类型（pg / redis）"`
	Visibility        string  `json:"visibility"         dc:"可见范围（public / whitelist / admin_only）"`
	AllowedWorkspaces []int64 `json:"allowed_workspaces" dc:"白名单空间 ID 列表"`
	IsDefault         bool    `json:"is_default"         dc:"是否为该引擎平台默认数据池"`
	Note              string  `json:"note"               dc:"备注说明"`
	OnlineNodes       int     `json:"online_nodes"       dc:"在线数据节点数"`
	TotalNodes        int     `json:"total_nodes"        dc:"数据节点总数"`
	BoundApps         int     `json:"bound_apps"         dc:"当前池内已绑定应用数"`
}

// DataNodeItem 数据节点实例概览（绝不回显明文连接串或密码，仅展示脱敏主机摘要）。
type DataNodeItem struct {
	Id              int64  `json:"id"               dc:"数据节点主键 ID"`
	PoolId          int64  `json:"pool_id"          dc:"归属数据池 ID"`
	PoolSlug        string `json:"pool_slug"        dc:"归属数据池标识"`
	Name            string `json:"name"             dc:"节点名称"`
	EngineType      string `json:"engine_type"      dc:"引擎类型（pg / redis）"`
	Mode            string `json:"mode"             dc:"部署形态（standalone / primary_replica / sentinel / cluster）"`
	EndpointPreview string `json:"endpoint_preview" dc:"脱敏后的主机端口摘要"`
	HasReadReplica  bool   `json:"has_read_replica" dc:"是否已配置只读从库"`
	MasterName      string `json:"master_name"      dc:"Redis 哨兵 Master 名称（仅 sentinel 模式）"`
	Status          string `json:"status"           dc:"节点状态（online / offline / draining）"`
	BoundApps       int    `json:"bound_apps"       dc:"当前绑定在此节点上的应用数"`
	LastCheckAt     string `json:"last_check_at"    dc:"最近一次连通性探测时间"`
	LastError       string `json:"last_error"       dc:"最近探测失败原因"`
}

// ListReq 列出当前用户/空间有权查看的数据池与数据节点。
type ListReq struct {
	g.Meta        `path:"/data-pools" method:"get" tags:"数据池管理" summary:"列出可用数据池与数据节点"`
	EngineType    string `in:"query" json:"engine_type" v:"in:,pg,redis" dc:"可选：按引擎过滤（pg / redis）"`
	WorkspaceSlug string `in:"query" json:"workspace"                    dc:"可选：按工作空间过滤可见池"`
}

// ListRes 数据池与数据节点列表响应。
type ListRes struct {
	Pools []DataPoolItem `json:"pools" dc:"数据池列表"`
	Nodes []DataNodeItem `json:"nodes" dc:"数据节点列表"`
}

// UpsertPoolReq 创建或更新数据池（仅 super_admin）。
type UpsertPoolReq struct {
	g.Meta            `path:"/admin/data-pools" method:"post" tags:"数据池管理" summary:"创建或更新数据池"`
	Slug              string  `json:"slug"               v:"required|length:2,32|regex:^[a-z0-9][a-z0-9-]*[a-z0-9]$" dc:"数据池短名"`
	Name              string  `json:"name"               v:"required|length:1,64"                                    dc:"显示名称"`
	EngineType        string  `json:"engine_type"        v:"required|in:pg,redis"                                    dc:"引擎类型（pg / redis）"`
	Visibility        string  `json:"visibility"         v:"required|in:public,whitelist,admin_only"                 dc:"可见策略"`
	AllowedWorkspaces []int64 `json:"allowed_workspaces"                                                             dc:"白名单空间 ID 列表"`
	IsDefault         bool    `json:"is_default"                                                                     dc:"是否设为该引擎默认数据池"`
	Note              string  `json:"note"               v:"max-length:255"                                          dc:"备注说明"`
}

// UpsertPoolRes 创建或更新数据池响应。
type UpsertPoolRes struct {
	Pool DataPoolItem `json:"pool"`
}

// DeletePoolReq 删除空数据池（仅 super_admin，池下仍有节点时拒绝）。
type DeletePoolReq struct {
	g.Meta `path:"/admin/data-pools/{id}" method:"delete" tags:"数据池管理" summary:"删除数据池"`
	Id     int64 `in:"path" v:"required|min:1" dc:"数据池 ID"`
}

// DeletePoolRes 删除数据池响应。
type DeletePoolRes struct {
	Deleted bool `json:"deleted"`
}

// CreateNodeReq 向指定数据池纳管新的 PG / Redis 数据节点（仅 super_admin）。
type CreateNodeReq struct {
	g.Meta     `path:"/admin/data-nodes" method:"post" tags:"数据池管理" summary:"纳管新数据节点"`
	PoolSlug   string `json:"pool_slug"   v:"required|max-length:64"                           dc:"归属数据池标识"`
	Name       string `json:"name"        v:"required|length:1,64"                             dc:"节点名称"`
	Mode       string `json:"mode"        v:"in:,standalone,primary_replica,sentinel,cluster"  dc:"部署形态"`
	Dsn        string `json:"dsn"         v:"required|max-length:2048"                         dc:"主连接串（AES-256-GCM 加密保存）"`
	ReadDsn    string `json:"read_dsn"    v:"max-length:2048"                                  dc:"可选：PG 只读副本连接串"`
	MasterName string `json:"master_name" v:"max-length:64"                                    dc:"可选：Redis Sentinel Master 名称"`
	Status     string `json:"status"      v:"in:,online,offline,draining"                      dc:"初始状态（默认按探测结果）"`
}

// CreateNodeRes 纳管新数据节点响应。
type CreateNodeRes struct {
	Node DataNodeItem `json:"node"`
}

// UpdateNodeReq 更新数据节点名称、连接串、状态或所属同引擎数据池（仅 super_admin）。
type UpdateNodeReq struct {
	g.Meta     `path:"/admin/data-nodes/{id}" method:"put" tags:"数据池管理" summary:"更新数据节点配置"`
	Id         int64  `in:"path"          v:"required|min:1"                                   dc:"数据节点 ID"`
	PoolSlug   string `json:"pool_slug"   v:"max-length:64"                                    dc:"可选：调整归属同引擎数据池"`
	Name       string `json:"name"        v:"required|length:1,64"                             dc:"节点名称"`
	Mode       string `json:"mode"        v:"in:,standalone,primary_replica,sentinel,cluster"  dc:"部署形态"`
	Dsn        string `json:"dsn"         v:"max-length:2048"                                  dc:"可选：更新主连接串（留空保持不变）"`
	ReadDsn    string `json:"read_dsn"    v:"max-length:2048"                                  dc:"可选：更新只读副本连接串（传空串且 clear_read_dsn=true 清空）"`
	ClearRead  bool   `json:"clear_read_dsn"                                                   dc:"为 true 时清空只读副本连接串"`
	MasterName string `json:"master_name" v:"max-length:64"                                    dc:"可选：Redis Sentinel Master 名称"`
	Status     string `json:"status"      v:"in:,online,offline,draining"                      dc:"节点状态（online / offline / draining）"`
}

// UpdateNodeRes 更新数据节点响应。
type UpdateNodeRes struct {
	Node DataNodeItem `json:"node"`
}

// DeleteNodeReq 移除未绑定应用的数据节点（仅 super_admin）。
type DeleteNodeReq struct {
	g.Meta `path:"/admin/data-nodes/{id}" method:"delete" tags:"数据池管理" summary:"移除数据节点"`
	Id     int64 `in:"path" v:"required|min:1" dc:"数据节点 ID"`
}

// DeleteNodeRes 移除数据节点响应。
type DeleteNodeRes struct {
	Deleted bool `json:"deleted"`
}

// TestNodeReq 实时探测 PG / Redis 连接串连通性（支持新建前预检或对已有节点 ID 探测）。
type TestNodeReq struct {
	g.Meta     `path:"/admin/data-nodes/test" method:"post" tags:"数据池管理" summary:"测试数据节点连通性"`
	NodeId     int64  `json:"node_id"                                                          dc:"可选：直接测试已纳管节点 ID"`
	EngineType string `json:"engine_type" v:"in:,pg,redis"                                     dc:"引擎类型（未传 node_id 时必填）"`
	Mode       string `json:"mode"        v:"in:,standalone,primary_replica,sentinel,cluster"  dc:"部署形态"`
	Dsn        string `json:"dsn"         v:"max-length:2048"                                  dc:"待测主连接串"`
	ReadDsn    string `json:"read_dsn"    v:"max-length:2048"                                  dc:"可选：待测只读副本连接串"`
	MasterName string `json:"master_name" v:"max-length:64"                                    dc:"可选：Redis Sentinel Master 名称"`
}

// TestNodeRes 探测结果响应。
type TestNodeRes struct {
	Ok        bool   `json:"ok"`
	LatencyMs int64  `json:"latency_ms"`
	Message   string `json:"message"`
}
