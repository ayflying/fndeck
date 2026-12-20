// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// AlertEvents is the golang structure of table alert_events for DAO operations like Where/Data.
type AlertEvents struct {
	g.Meta         `orm:"table:alert_events, do:true"`
	Id             any         // 告警记录主键 ID
	UserId         any         // 归属用户 ID（0 表示平台级告警）
	ChannelId      any         // 命中的告警渠道 ID
	ChannelName    any         // 命中渠道名称快照
	EventType      any         // 事件类型标识（如 billing.overdue / node.offline / cron.failed）
	Severity       any         // 严重级别：info / warning / critical
	Title          any         // 告警标题
	Content        any         // 告警详情正文
	ResourceId     any         // 关联资源标识（如 app/node/user）
	DeliveryStatus any         // 投递状态：sent / failed
	HttpStatus     any         // 目标 Webhook 返回的 HTTP 状态码
	ErrorMessage   any         // 投递失败原因摘要（成功为空）
	CreatedAt      *gtime.Time // 触发时间
}
