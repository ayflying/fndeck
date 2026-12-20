// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// AlertChannels is the golang structure for table alert_channels.
type AlertChannels struct {
	Id              int64       `json:"id"                orm:"id"                description:"告警渠道主键 ID"`                                           // 告警渠道主键 ID
	UserId          int64       `json:"user_id"           orm:"user_id"           description:"所属用户 ID（0 表示平台超管全局渠道）"`                               // 所属用户 ID（0 表示平台超管全局渠道）
	Name            string      `json:"name"              orm:"name"              description:"渠道备注名称"`                                              // 渠道备注名称
	ChannelType     string      `json:"channel_type"      orm:"channel_type"      description:"推送格式类型：webhook（标准 JSON）/ markdown（群机器人 Markdown 文本）"` // 推送格式类型：webhook（标准 JSON）/ markdown（群机器人 Markdown 文本）
	WebhookUrl      string      `json:"webhook_url"       orm:"webhook_url"       description:"目标 Webhook 接收地址（HTTPS/HTTP）"`                         // 目标 Webhook 接收地址（HTTPS/HTTP）
	HeadersCipher   string      `json:"headers_cipher"    orm:"headers_cipher"    description:"AES-256-GCM 加密的自定义 HTTP 请求头 JSON"`                    // AES-256-GCM 加密的自定义 HTTP 请求头 JSON
	EventsJson      string      `json:"events_json"       orm:"events_json"       description:"订阅的告警事件类型数组 JSON"`                                    // 订阅的告警事件类型数组 JSON
	LowBalanceMicro int64       `json:"low_balance_micro" orm:"low_balance_micro" description:"低余额预警阈值（微元，0 表示不启用低余额预警）"`                            // 低余额预警阈值（微元，0 表示不启用低余额预警）
	CooldownMinutes int         `json:"cooldown_minutes"  orm:"cooldown_minutes"  description:"同事件同资源告警冷却时间（分钟，防止告警风暴）"`                             // 同事件同资源告警冷却时间（分钟，防止告警风暴）
	Enabled         bool        `json:"enabled"           orm:"enabled"           description:"是否启用该告警渠道"`                                           // 是否启用该告警渠道
	CreatedAt       *gtime.Time `json:"created_at"        orm:"created_at"        description:"创建时间"`                                                // 创建时间
	UpdatedAt       *gtime.Time `json:"updated_at"        orm:"updated_at"        description:"更新时间"`                                                // 更新时间
	DeletedAt       *gtime.Time `json:"deleted_at"        orm:"deleted_at"        description:"软删除时间"`                                               // 软删除时间
}
