// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// AppCrons is the golang structure for table app_crons.
type AppCrons struct {
	Id             int64       `json:"id"               orm:"id"               description:"定时任务主键 ID"`                                // 定时任务主键 ID
	AppId          int64       `json:"app_id"           orm:"app_id"           description:"归属应用 ID"`                                  // 归属应用 ID
	Name           string      `json:"name"             orm:"name"             description:"任务名称（同一应用内未删除唯一）"`                         // 任务名称（同一应用内未删除唯一）
	Schedule       string      `json:"schedule"         orm:"schedule"         description:"标准 5 段 Cron 表达式（分 时 日 月 周，如 */5 * * * *）"` // 标准 5 段 Cron 表达式（分 时 日 月 周，如 */5 * * * *）
	Timezone       string      `json:"timezone"         orm:"timezone"         description:"调度时区（默认 Asia/Shanghai）"`                   // 调度时区（默认 Asia/Shanghai）
	HttpMethod     string      `json:"http_method"      orm:"http_method"      description:"触发 HTTP 方法（GET/POST/PUT/DELETE）"`          // 触发 HTTP 方法（GET/POST/PUT/DELETE）
	TargetPath     string      `json:"target_path"      orm:"target_path"      description:"触发相对路径（如 /cron/sync）"`                     // 触发相对路径（如 /cron/sync）
	PayloadJson    string      `json:"payload_json"     orm:"payload_json"     description:"可选 JSON 请求体（仅非 GET 请求发送）"`                 // 可选 JSON 请求体（仅非 GET 请求发送）
	Enabled        bool        `json:"enabled"          orm:"enabled"          description:"是否启用该定时任务"`                                // 是否启用该定时任务
	LastRunAt      *gtime.Time `json:"last_run_at"      orm:"last_run_at"      description:"最近一次触发时间"`                                 // 最近一次触发时间
	LastStatusCode int         `json:"last_status_code" orm:"last_status_code" description:"最近一次触发返回的 HTTP 状态码"`                       // 最近一次触发返回的 HTTP 状态码
	LastDurationMs int         `json:"last_duration_ms" orm:"last_duration_ms" description:"最近一次触发耗时（毫秒）"`                             // 最近一次触发耗时（毫秒）
	LastError      string      `json:"last_error"       orm:"last_error"       description:"最近一次触发错误信息（成功为空）"`                         // 最近一次触发错误信息（成功为空）
	CreatedAt      *gtime.Time `json:"created_at"       orm:"created_at"       description:"创建时间"`                                     // 创建时间
	UpdatedAt      *gtime.Time `json:"updated_at"       orm:"updated_at"       description:"更新时间"`                                     // 更新时间
	DeletedAt      *gtime.Time `json:"deleted_at"       orm:"deleted_at"       description:"软删除时间"`                                    // 软删除时间
}
