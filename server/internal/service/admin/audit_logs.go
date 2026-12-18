package admin

import (
	"context"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/admin/v1"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
)

// ListAuditLogs 分页筛选平台关键操作审计日志（仅 super_admin 可查看）。
func (s *Service) ListAuditLogs(ctx context.Context, req *v1.ListAuditLogsReq) (*v1.ListAuditLogsRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}

	cols := dao.AuditLogs.Columns()
	model := dao.AuditLogs.Ctx(ctx)

	if act := strings.TrimSpace(req.Action); act != "" {
		model = model.Where(do.AuditLogs{Action: act})
	}
	if rt := strings.TrimSpace(req.ResourceType); rt != "" {
		model = model.Where(do.AuditLogs{ResourceType: rt})
	}
	if actor := strings.TrimSpace(req.Actor); actor != "" {
		model = model.WhereLike(cols.ActorUsername, "%"+actor+"%")
	}
	if kw := strings.TrimSpace(req.Keyword); kw != "" {
		like := "%" + kw + "%"
		model = model.Where(
			model.Builder().
				WhereLike(cols.ResourceId, like).
				WhereOrLike(cols.Action, like).
				WhereOrLike(cols.ActorUsername, like),
		)
	}

	var rows []*entity.AuditLogs
	if err := model.OrderDesc(cols.Id).Limit(limit).Scan(&rows); err != nil {
		return nil, gerror.Wrap(err, "查询审计日志失败")
	}

	items := make([]v1.AuditLogItem, 0, len(rows))
	for _, r := range rows {
		crt := ""
		if r.CreatedAt != nil && !r.CreatedAt.IsZero() {
			crt = r.CreatedAt.Time.Format(time.RFC3339)
		}
		items = append(items, v1.AuditLogItem{
			Id:            r.Id,
			ActorUserId:   r.ActorUserId,
			ActorUsername: r.ActorUsername,
			Action:        r.Action,
			ResourceType:  r.ResourceType,
			ResourceId:    r.ResourceId,
			DetailJson:    r.DetailJson,
			ClientIp:      r.ClientIp,
			CreatedAt:     crt,
		})
	}
	return &v1.ListAuditLogsRes{Items: items}, nil
}
