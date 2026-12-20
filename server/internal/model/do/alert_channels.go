// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// AlertChannels is the golang structure of table alert_channels for DAO operations like Where/Data.
type AlertChannels struct {
	g.Meta          `orm:"table:alert_channels, do:true"`
	Id              any         // 告警渠道主键 ID
	UserId          any         // 所属用户 ID（0 表示平台超管全局渠道）
	Name            any         // 渠道备注名称
	ChannelType     any         // 推送格式类型：webhook（标准 JSON）/ markdown（群机器人 Markdown 文本）
	WebhookUrl      any         // 目标 Webhook 接收地址（HTTPS/HTTP）
	HeadersCipher   any         // AES-256-GCM 加密的自定义 HTTP 请求头 JSON
	EventsJson      any         // 订阅的告警事件类型数组 JSON
	LowBalanceMicro any         // 低余额预警阈值（微元，0 表示不启用低余额预警）
	CooldownMinutes any         // 同事件同资源告警冷却时间（分钟，防止告警风暴）
	Enabled         any         // 是否启用该告警渠道
	CreatedAt       *gtime.Time // 创建时间
	UpdatedAt       *gtime.Time // 更新时间
	DeletedAt       *gtime.Time // 软删除时间
}
