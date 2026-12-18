// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// AppCrons is the golang structure of table app_crons for DAO operations like Where/Data.
type AppCrons struct {
	g.Meta         `orm:"table:app_crons, do:true"`
	Id             any         // 定时任务主键 ID
	AppId          any         // 归属应用 ID
	Name           any         // 任务名称（同一应用内未删除唯一）
	Schedule       any         // 标准 5 段 Cron 表达式（分 时 日 月 周，如 */5 * * * *）
	Timezone       any         // 调度时区（默认 Asia/Shanghai）
	HttpMethod     any         // 触发 HTTP 方法（GET/POST/PUT/DELETE）
	TargetPath     any         // 触发相对路径（如 /cron/sync）
	PayloadJson    any         // 可选 JSON 请求体（仅非 GET 请求发送）
	Enabled        any         // 是否启用该定时任务
	LastRunAt      *gtime.Time // 最近一次触发时间
	LastStatusCode any         // 最近一次触发返回的 HTTP 状态码
	LastDurationMs any         // 最近一次触发耗时（毫秒）
	LastError      any         // 最近一次触发错误信息（成功为空）
	CreatedAt      *gtime.Time // 创建时间
	UpdatedAt      *gtime.Time // 更新时间
	DeletedAt      *gtime.Time // 软删除时间
}
