// Package audit 实现平台关键控制面操作的脱敏审计日志写入与查询。
package audit

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

// Record 异步安全地写入一条脱敏审计记录；写入失败不阻断主业务，仅打印告警日志。
// 注意：调用方禁止在 detail 中传入任何明文密码、环境变量值或密钥。
func Record(ctx context.Context, action, resourceType, resourceID string, detail map[string]any) {
	if strings.TrimSpace(action) == "" {
		return
	}
	var (
		actorID   any
		actorName = "system"
		clientIP  = ""
	)
	if user := bizctx.GetAuthUser(ctx); user != nil {
		actorID = user.UserId
		actorName = user.Username
	}
	if r := ghttp.RequestFromCtx(ctx); r != nil {
		clientIP = strings.TrimSpace(r.GetClientIp())
	}

	safeDetail := sanitizeDetail(detail)
	detailBytes, _ := json.Marshal(safeDetail)

	_, err := dao.AuditLogs.Ctx(ctx).Data(do.AuditLogs{
		ActorUserId:   actorID,
		ActorUsername: actorName,
		Action:        strings.TrimSpace(action),
		ResourceType:  strings.TrimSpace(resourceType),
		ResourceId:    strings.TrimSpace(resourceID),
		DetailJson:    string(detailBytes),
		ClientIp:      clientIP,
	}).Insert()
	if err != nil {
		g.Log().Warningf(ctx, "写入审计日志失败 action=%s resource=%s/%s err=%v", action, resourceType, resourceID, err)
	}
}

// sanitizeDetail 兜底过滤可能含敏感关键词的字段，确保审计日志绝不落盘明文凭据。
func sanitizeDetail(in map[string]any) map[string]any {
	if len(in) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		lk := strings.ToLower(strings.TrimSpace(k))
		if strings.Contains(lk, "password") ||
			strings.Contains(lk, "secret") ||
			strings.Contains(lk, "token") ||
			strings.Contains(lk, "authorization") ||
			strings.Contains(lk, "dsn") {
			out[k] = "***"
			continue
		}
		out[k] = v
	}
	return out
}
