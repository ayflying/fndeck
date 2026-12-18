// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// AuditLogs is the golang structure of table audit_logs for DAO operations like Where/Data.
type AuditLogs struct {
	g.Meta        `orm:"table:audit_logs, do:true"`
	Id            any         // 审计记录主键 ID
	ActorUserId   any         // 操作人用户 ID（系统或已删用户可为空）
	ActorUsername any         // 操作人用户名快照
	Action        any         // 操作事件标识（如 app.create、app.deploy_code、settings.otlp.save）
	ResourceType  any         // 目标资源类型（app/domain/cron/node/pool/user/group/settings）
	ResourceId    any         // 目标资源人类可读标识（如 admin/hello-docker）
	DetailJson    any         // 脱敏后的操作上下文详情 JSON
	ClientIp      any         // 发起请求的客户端 IP
	CreatedAt     *gtime.Time // 操作发生时间
}
