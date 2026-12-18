package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/cronsched"
)

// ListCrons 列出指定应用的全部定时任务触发器。
func (s *Service) ListCrons(ctx context.Context, req *v1.ListCronsReq) (*v1.ListCronsRes, error) {
	_, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeAppsRead)
	if err != nil {
		return nil, err
	}
	var list []*entity.AppCrons
	if err = dao.AppCrons.Ctx(ctx).
		Where(do.AppCrons{AppId: appRec.Id}).
		OrderDesc(dao.AppCrons.Columns().Id).
		Scan(&list); err != nil {
		return nil, gerror.Wrap(err, "查询定时任务列表失败")
	}
	items := make([]v1.AppCronItem, 0, len(list))
	for _, item := range list {
		items = append(items, toAppCronItem(item))
	}
	return &v1.ListCronsRes{Items: items}, nil
}

// CreateCron 为应用创建定时任务触发器（严格校验 5 段 Cron 表达式、时区与可选 JSON 请求体）。
func (s *Service) CreateCron(ctx context.Context, req *v1.CreateCronReq) (*v1.CreateCronRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(req.Name)
	schedule := strings.TrimSpace(req.Schedule)
	if _, err = cronsched.ParseExpr(schedule); err != nil {
		return nil, err
	}
	tz, err := validateCronTimezone(req.Timezone)
	if err != nil {
		return nil, err
	}
	method := normalizeCronMethod(req.HttpMethod)
	path := normalizeCronPath(req.TargetPath)
	payload, err := validateCronPayload(req.PayloadJson)
	if err != nil {
		return nil, err
	}

	dupCount, err := dao.AppCrons.Ctx(ctx).Where(do.AppCrons{AppId: appRec.Id, Name: name}).Count()
	if err != nil {
		return nil, gerror.Wrap(err, "校验定时任务名称唯一性失败")
	}
	if dupCount > 0 {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "当前应用内已存在同名定时任务")
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	id, err := dao.AppCrons.Ctx(ctx).Data(do.AppCrons{
		AppId:       appRec.Id,
		Name:        name,
		Schedule:    schedule,
		Timezone:    tz,
		HttpMethod:  method,
		TargetPath:  path,
		PayloadJson: payload,
		Enabled:     enabled,
	}).InsertAndGetId()
	if err != nil {
		return nil, gerror.Wrap(err, "创建定时任务失败")
	}

	var created *entity.AppCrons
	_ = dao.AppCrons.Ctx(ctx).Where(do.AppCrons{Id: id}).Scan(&created)

	audit.Record(ctx, "cron.create", "cron", ws.Slug+"/"+appRec.Slug+"/"+name, map[string]any{
		"cron_id":     id,
		"schedule":    schedule,
		"http_method": method,
		"target_path": path,
		"enabled":     enabled,
	})
	return &v1.CreateCronRes{Cron: toAppCronItem(created)}, nil
}

// UpdateCron 更新定时任务的调度计划、目标路径、请求体或启停状态。
func (s *Service) UpdateCron(ctx context.Context, req *v1.UpdateCronReq) (*v1.UpdateCronRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	var target *entity.AppCrons
	if err = dao.AppCrons.Ctx(ctx).Where(do.AppCrons{Id: req.CronId, AppId: appRec.Id}).Scan(&target); err != nil || target == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "定时任务不存在")
	}

	updateData := do.AppCrons{}
	hasFields := false
	if req.Name != nil {
		n := strings.TrimSpace(*req.Name)
		if n != "" && n != target.Name {
			if dup, _ := dao.AppCrons.Ctx(ctx).Where(do.AppCrons{AppId: appRec.Id, Name: n}).Count(); dup > 0 {
				return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "当前应用内已存在同名定时任务")
			}
			updateData.Name = n
			hasFields = true
		}
	}
	if req.Schedule != nil {
		sc := strings.TrimSpace(*req.Schedule)
		if _, err = cronsched.ParseExpr(sc); err != nil {
			return nil, err
		}
		updateData.Schedule = sc
		hasFields = true
	}
	if req.Timezone != nil {
		tz, tzErr := validateCronTimezone(*req.Timezone)
		if tzErr != nil {
			return nil, tzErr
		}
		updateData.Timezone = tz
		hasFields = true
	}
	if req.HttpMethod != nil {
		updateData.HttpMethod = normalizeCronMethod(*req.HttpMethod)
		hasFields = true
	}
	if req.TargetPath != nil {
		updateData.TargetPath = normalizeCronPath(*req.TargetPath)
		hasFields = true
	}
	if req.PayloadJson != nil {
		payload, pErr := validateCronPayload(*req.PayloadJson)
		if pErr != nil {
			return nil, pErr
		}
		updateData.PayloadJson = payload
		hasFields = true
	}
	if req.Enabled != nil {
		updateData.Enabled = *req.Enabled
		hasFields = true
	}

	if hasFields {
		if _, err = dao.AppCrons.Ctx(ctx).Where(do.AppCrons{Id: target.Id}).Data(updateData).Update(); err != nil {
			return nil, gerror.Wrap(err, "更新定时任务失败")
		}
	}

	var refreshed *entity.AppCrons
	_ = dao.AppCrons.Ctx(ctx).Where(do.AppCrons{Id: target.Id}).Scan(&refreshed)

	audit.Record(ctx, "cron.update", "cron", ws.Slug+"/"+appRec.Slug+"/"+refreshed.Name, map[string]any{
		"cron_id":  target.Id,
		"schedule": refreshed.Schedule,
		"enabled":  refreshed.Enabled,
	})
	return &v1.UpdateCronRes{Cron: toAppCronItem(refreshed)}, nil
}

// DeleteCron 删除指定定时任务。
func (s *Service) DeleteCron(ctx context.Context, req *v1.DeleteCronReq) (*v1.DeleteCronRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	var target *entity.AppCrons
	if err = dao.AppCrons.Ctx(ctx).Where(do.AppCrons{Id: req.CronId, AppId: appRec.Id}).Scan(&target); err != nil || target == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "定时任务不存在")
	}
	if _, err = dao.AppCrons.Ctx(ctx).Where(do.AppCrons{Id: target.Id}).Delete(); err != nil {
		return nil, gerror.Wrap(err, "删除定时任务失败")
	}
	audit.Record(ctx, "cron.delete", "cron", ws.Slug+"/"+appRec.Slug+"/"+target.Name, map[string]any{
		"cron_id": target.Id,
	})
	return &v1.DeleteCronRes{Deleted: true}, nil
}

// RunCron 手动立即触发一次定时任务，便于开发者或 AI 现场验收。
func (s *Service) RunCron(ctx context.Context, req *v1.RunCronReq) (*v1.RunCronRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	var target *entity.AppCrons
	if err = dao.AppCrons.Ctx(ctx).Where(do.AppCrons{Id: req.CronId, AppId: appRec.Id}).Scan(&target); err != nil || target == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "定时任务不存在")
	}

	result := cronsched.TriggerCron(ctx, target, true)

	var refreshed *entity.AppCrons
	_ = dao.AppCrons.Ctx(ctx).Where(do.AppCrons{Id: target.Id}).Scan(&refreshed)

	audit.Record(ctx, "cron.run_manual", "cron", ws.Slug+"/"+appRec.Slug+"/"+target.Name, map[string]any{
		"cron_id":     target.Id,
		"status_code": result.StatusCode,
		"duration_ms": result.DurationMs,
	})
	return &v1.RunCronRes{
		StatusCode: result.StatusCode,
		DurationMs: result.DurationMs,
		Error:      result.Error,
		BodySample: result.BodySample,
		Cron:       toAppCronItem(refreshed),
	}, nil
}

func validateCronTimezone(raw string) (string, error) {
	tz := strings.TrimSpace(raw)
	if tz == "" {
		return "Asia/Shanghai", nil
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return "", gerror.NewCodef(gcode.CodeValidationFailed, "不支持的时区名称：%s", tz)
	}
	return tz, nil
}

func normalizeCronMethod(raw string) string {
	m := strings.ToUpper(strings.TrimSpace(raw))
	switch m {
	case "GET", "POST", "PUT", "DELETE":
		return m
	default:
		return "POST"
	}
}

func normalizeCronPath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p
}

func validateCronPayload(raw string) (string, error) {
	t := strings.TrimSpace(raw)
	if t == "" {
		return "", nil
	}
	if !json.Valid([]byte(t)) {
		return "", gerror.NewCode(gcode.CodeValidationFailed, "定时任务请求体必须为合法 JSON")
	}
	return t, nil
}

func toAppCronItem(c *entity.AppCrons) v1.AppCronItem {
	if c == nil {
		return v1.AppCronItem{}
	}
	crt, last := "", ""
	if c.CreatedAt != nil && !c.CreatedAt.IsZero() {
		crt = c.CreatedAt.Time.Format(time.RFC3339)
	}
	if c.LastRunAt != nil && !c.LastRunAt.IsZero() {
		last = c.LastRunAt.Time.Format(time.RFC3339)
	}
	return v1.AppCronItem{
		Id:             c.Id,
		Name:           c.Name,
		Schedule:       c.Schedule,
		Timezone:       c.Timezone,
		HttpMethod:     c.HttpMethod,
		TargetPath:     c.TargetPath,
		PayloadJson:    c.PayloadJson,
		Enabled:        c.Enabled,
		LastRunAt:      last,
		LastStatusCode: c.LastStatusCode,
		LastDurationMs: c.LastDurationMs,
		LastError:      c.LastError,
		CreatedAt:      crt,
	}
}
