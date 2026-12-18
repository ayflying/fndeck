// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// AuditLogs is the golang structure for table audit_logs.
type AuditLogs struct {
	Id            int64       `json:"id"             orm:"id"             description:"审计记录主键 ID"`                                               // 审计记录主键 ID
	ActorUserId   int64       `json:"actor_user_id"  orm:"actor_user_id"  description:"操作人用户 ID（系统或已删用户可为空）"`                                    // 操作人用户 ID（系统或已删用户可为空）
	ActorUsername string      `json:"actor_username" orm:"actor_username" description:"操作人用户名快照"`                                                // 操作人用户名快照
	Action        string      `json:"action"         orm:"action"         description:"操作事件标识（如 app.create、app.deploy_code、settings.otlp.save）"` // 操作事件标识（如 app.create、app.deploy_code、settings.otlp.save）
	ResourceType  string      `json:"resource_type"  orm:"resource_type"  description:"目标资源类型（app/domain/cron/node/pool/user/group/settings）"`   // 目标资源类型（app/domain/cron/node/pool/user/group/settings）
	ResourceId    string      `json:"resource_id"    orm:"resource_id"    description:"目标资源人类可读标识（如 admin/hello-docker）"`                        // 目标资源人类可读标识（如 admin/hello-docker）
	DetailJson    string      `json:"detail_json"    orm:"detail_json"    description:"脱敏后的操作上下文详情 JSON"`                                        // 脱敏后的操作上下文详情 JSON
	ClientIp      string      `json:"client_ip"      orm:"client_ip"      description:"发起请求的客户端 IP"`                                             // 发起请求的客户端 IP
	CreatedAt     *gtime.Time `json:"created_at"     orm:"created_at"     description:"操作发生时间"`                                                  // 操作发生时间
}
