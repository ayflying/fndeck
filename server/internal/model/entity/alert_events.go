// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// AlertEvents is the golang structure for table alert_events.
type AlertEvents struct {
	Id             int64       `json:"id"              orm:"id"              description:"告警记录主键 ID"`                                              // 告警记录主键 ID
	UserId         int64       `json:"user_id"         orm:"user_id"         description:"归属用户 ID（0 表示平台级告警）"`                                     // 归属用户 ID（0 表示平台级告警）
	ChannelId      int64       `json:"channel_id"      orm:"channel_id"      description:"命中的告警渠道 ID"`                                             // 命中的告警渠道 ID
	ChannelName    string      `json:"channel_name"    orm:"channel_name"    description:"命中渠道名称快照"`                                               // 命中渠道名称快照
	EventType      string      `json:"event_type"      orm:"event_type"      description:"事件类型标识（如 billing.overdue / node.offline / cron.failed）"` // 事件类型标识（如 billing.overdue / node.offline / cron.failed）
	Severity       string      `json:"severity"        orm:"severity"        description:"严重级别：info / warning / critical"`                         // 严重级别：info / warning / critical
	Title          string      `json:"title"           orm:"title"           description:"告警标题"`                                                   // 告警标题
	Content        string      `json:"content"         orm:"content"         description:"告警详情正文"`                                                 // 告警详情正文
	ResourceId     string      `json:"resource_id"     orm:"resource_id"     description:"关联资源标识（如 app/node/user）"`                                // 关联资源标识（如 app/node/user）
	DeliveryStatus string      `json:"delivery_status" orm:"delivery_status" description:"投递状态：sent / failed"`                                     // 投递状态：sent / failed
	HttpStatus     int         `json:"http_status"     orm:"http_status"     description:"目标 Webhook 返回的 HTTP 状态码"`                                // 目标 Webhook 返回的 HTTP 状态码
	ErrorMessage   string      `json:"error_message"   orm:"error_message"   description:"投递失败原因摘要（成功为空）"`                                         // 投递失败原因摘要（成功为空）
	CreatedAt      *gtime.Time `json:"created_at"      orm:"created_at"      description:"触发时间"`                                                   // 触发时间
}
