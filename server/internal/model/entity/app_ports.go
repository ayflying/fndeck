// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// AppPorts is the golang structure for table app_ports.
type AppPorts struct {
	Id            int64       `json:"id"             orm:"id"             description:"端口映射主键 ID"`                     // 端口映射主键 ID
	AppId         int64       `json:"app_id"         orm:"app_id"         description:"所属应用 ID"`                       // 所属应用 ID
	Protocol      string      `json:"protocol"       orm:"protocol"       description:"传输层协议：tcp 或 udp（KCP/游戏服选 udp）"` // 传输层协议：tcp 或 udp（KCP/游戏服选 udp）
	ContainerPort int         `json:"container_port" orm:"container_port" description:"容器内部业务监听端口（1~65535）"`           // 容器内部业务监听端口（1~65535）
	PublicPort    int         `json:"public_port"    orm:"public_port"    description:"边缘网关公网端口池自动分配或指定的对外端口"`         // 边缘网关公网端口池自动分配或指定的对外端口
	Enabled       bool        `json:"enabled"        orm:"enabled"        description:"是否启用对外转发"`                      // 是否启用对外转发
	Note          string      `json:"note"           orm:"note"           description:"端口用途备注（如 KCP战斗服、TCP游戏网关）"`      // 端口用途备注（如 KCP战斗服、TCP游戏网关）
	CreatedAt     *gtime.Time `json:"created_at"     orm:"created_at"     description:"创建时间"`                          // 创建时间
	UpdatedAt     *gtime.Time `json:"updated_at"     orm:"updated_at"     description:"更新时间"`                          // 更新时间
	DeletedAt     *gtime.Time `json:"deleted_at"     orm:"deleted_at"     description:"软删除时间"`                         // 软删除时间
}
