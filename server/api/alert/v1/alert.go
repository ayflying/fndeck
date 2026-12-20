package v1

import (
	"github.com/gogf/gf/v2/frame/g"

	"github.com/ayflying/fndeck/server/internal/service/alert"
)

// ListChannelsReq 查询当前用户可见的告警通知渠道列表（超管包含全局渠道）。
type ListChannelsReq struct {
	g.Meta `path:"/alerts/channels" method:"get" tags:"告警通知" summary:"查询告警通知渠道列表"`
}

// ListChannelsRes 告警通知渠道列表响应。
type ListChannelsRes struct {
	Items []alert.ChannelView `json:"items"`
}

// CreateChannelReq 新增告警通知渠道。
type CreateChannelReq struct {
	g.Meta          `path:"/alerts/channels" method:"post" tags:"告警通知" summary:"新增告警通知渠道"`
	Name            string            `json:"name"              v:"required|max-length:64"        dc:"渠道备注名称"`
	ChannelType     string            `json:"channel_type"      v:"in:webhook,markdown,"          dc:"通知格式类型"`
	WebhookUrl      string            `json:"webhook_url"       v:"required|max-length:512"       dc:"Webhook 接收地址"`
	Headers         map[string]string `json:"headers"                                             dc:"可选自定义 HTTP 请求头"`
	Events          []string          `json:"events"                                              dc:"订阅事件标识列表（空表示全部）"`
	LowBalanceMicro int64             `json:"low_balance_micro" v:"min:0"                         dc:"低余额预警阈值（微元）"`
	CooldownMinutes int               `json:"cooldown_minutes"  v:"min:1|max:1440" d:"15"         dc:"告警冷却分钟数"`
	Enabled         bool              `json:"enabled"                                             dc:"是否启用"`
	IsGlobal        bool              `json:"is_global"                                           dc:"是否创建为平台全局渠道（仅超管有效）"`
}

// CreateChannelRes 新增告警通知渠道响应。
type CreateChannelRes struct {
	Channel alert.ChannelView `json:"channel"`
}

// UpdateChannelReq 更新指定告警通知渠道。
type UpdateChannelReq struct {
	g.Meta          `path:"/alerts/channels/{id}" method:"patch" tags:"告警通知" summary:"更新告警通知渠道"`
	Id              int64             `in:"path" v:"required|min:1"                        dc:"渠道 ID"`
	Name            string            `json:"name"              v:"required|max-length:64"  dc:"渠道备注名称"`
	ChannelType     string            `json:"channel_type"      v:"in:webhook,markdown,"    dc:"通知格式类型"`
	WebhookUrl      string            `json:"webhook_url"       v:"required|max-length:512" dc:"Webhook 接收地址"`
	Headers         map[string]string `json:"headers"                                       dc:"可选自定义 HTTP 请求头"`
	Events          []string          `json:"events"                                        dc:"订阅事件标识列表"`
	LowBalanceMicro int64             `json:"low_balance_micro" v:"min:0"                   dc:"低余额预警阈值（微元）"`
	CooldownMinutes int               `json:"cooldown_minutes"  v:"min:1|max:1440" d:"15"   dc:"告警冷却分钟数"`
	Enabled         bool              `json:"enabled"                                       dc:"是否启用"`
}

// UpdateChannelRes 更新告警通知渠道响应。
type UpdateChannelRes struct {
	Channel alert.ChannelView `json:"channel"`
}

// DeleteChannelReq 删除指定告警通知渠道。
type DeleteChannelReq struct {
	g.Meta `path:"/alerts/channels/{id}" method:"delete" tags:"告警通知" summary:"删除告警通知渠道"`
	Id     int64 `in:"path" v:"required|min:1" dc:"渠道 ID"`
}

// DeleteChannelRes 删除告警通知渠道响应。
type DeleteChannelRes struct {
	Deleted bool `json:"deleted"`
}

// TestChannelReq 向指定告警渠道发送一条真实测试消息。
type TestChannelReq struct {
	g.Meta `path:"/alerts/channels/{id}/test" method:"post" tags:"告警通知" summary:"发送测试告警"`
	Id     int64 `in:"path" v:"required|min:1" dc:"渠道 ID"`
}

// TestChannelRes 测试告警发送结果响应。
type TestChannelRes struct {
	Result alert.TestResult `json:"result"`
}

// ListEventsReq 分页查询告警触发与投递审计历史。
type ListEventsReq struct {
	g.Meta `path:"/alerts/events" method:"get" tags:"告警通知" summary:"查询告警历史记录"`
	Limit  int `in:"query" json:"limit"  d:"40" v:"min:1|max:200" dc:"每页条数"`
	Offset int `in:"query" json:"offset" d:"0"  v:"min:0"         dc:"偏移量"`
}

// ListEventsRes 告警历史记录响应。
type ListEventsRes struct {
	Total int               `json:"total"`
	Items []alert.EventView `json:"items"`
}
