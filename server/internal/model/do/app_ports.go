// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// AppPorts is the golang structure of table app_ports for DAO operations like Where/Data.
type AppPorts struct {
	g.Meta        `orm:"table:app_ports, do:true"`
	Id            any         // 端口映射主键 ID
	AppId         any         // 所属应用 ID
	Protocol      any         // 传输层协议：tcp 或 udp（KCP/游戏服选 udp）
	ContainerPort any         // 容器内部业务监听端口（1~65535）
	PublicPort    any         // 边缘网关公网端口池自动分配或指定的对外端口
	Enabled       any         // 是否启用对外转发
	Note          any         // 端口用途备注（如 KCP战斗服、TCP游戏网关）
	CreatedAt     *gtime.Time // 创建时间
	UpdatedAt     *gtime.Time // 更新时间
	DeletedAt     *gtime.Time // 软删除时间
}
