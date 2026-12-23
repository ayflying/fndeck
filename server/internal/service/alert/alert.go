// Package alert 实现监控与计费主动告警渠道管理、冷却防风暴、Webhook 投递与事件历史审计。
package alert

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/netguard"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
)

// 平台标准告警事件标识
const (
	EventBillingOverdue       = "billing.overdue"
	EventBillingLimitExceeded = "billing.limit_exceeded"
	EventBillingLowBalance    = "billing.low_balance"
	EventNodeOffline          = "node.offline"
	EventCronFailed           = "cron.failed"
	EventAppHighErrorRate     = "app.high_error_rate"

	SeverityInfo     = "info"
	SeverityWarning  = "warning"
	SeverityCritical = "critical"

	ChannelTypeWebhook  = "webhook"
	ChannelTypeMarkdown = "markdown"

	maskedHeaderPlaceholder = "********"
)

// EventPayload 描述一次待派发的告警事件。
type EventPayload struct {
	UserID     int64          `json:"user_id"`     // 归属用户 ID（0 表示平台级全局告警）
	EventType  string         `json:"event_type"`  // 标准事件类型
	Severity   string         `json:"severity"`    // info / warning / critical
	Title      string         `json:"title"`       // 告警标题
	Content    string         `json:"content"`     // 告警中文详情
	ResourceID string         `json:"resource_id"` // 关联资源标识（用于冷却去重）
	Meta       map[string]any `json:"meta,omitempty"`
}

// ChannelView 返回给前端的脱敏告警渠道配置。
type ChannelView struct {
	Id              int64             `json:"id"`
	UserID          int64             `json:"user_id"`
	IsGlobal        bool              `json:"is_global"`
	Name            string            `json:"name"`
	ChannelType     string            `json:"channel_type"`
	WebhookURL      string            `json:"webhook_url"`
	Headers         map[string]string `json:"headers"`
	Events          []string          `json:"events"`
	LowBalanceMicro int64             `json:"low_balance_micro"`
	CooldownMinutes int               `json:"cooldown_minutes"`
	Enabled         bool              `json:"enabled"`
	CreatedAt       string            `json:"created_at"`
	UpdatedAt       string            `json:"updated_at"`
}

// SaveChannelInput 创建或更新告警渠道的入参。
type SaveChannelInput struct {
	UserID          int64
	Name            string
	ChannelType     string
	WebhookURL      string
	Headers         map[string]string
	Events          []string
	LowBalanceMicro int64
	CooldownMinutes int
	Enabled         bool
}

// EventView 返回给前端的告警触发与投递审计记录。
type EventView struct {
	Id             int64  `json:"id"`
	UserID         int64  `json:"user_id"`
	ChannelID      int64  `json:"channel_id"`
	ChannelName    string `json:"channel_name"`
	EventType      string `json:"event_type"`
	Severity       string `json:"severity"`
	Title          string `json:"title"`
	Content        string `json:"content"`
	ResourceID     string `json:"resource_id"`
	DeliveryStatus string `json:"delivery_status"`
	HTTPStatus     int    `json:"http_status"`
	ErrorMessage   string `json:"error_message"`
	CreatedAt      string `json:"created_at"`
}

// TestResult 表示发送测试告警的实时回执。
type TestResult struct {
	Delivered  bool   `json:"delivered"`
	HTTPStatus int    `json:"http_status"`
	Error      string `json:"error,omitempty"`
}

var (
	monitorOnce   sync.Once
	cooldownMu    sync.Mutex
	localCooldown = make(map[string]time.Time)
	httpClient    = netguard.NewSafeHTTPClient(8 * time.Second)
)

// Service 提供告警渠道维护、测试与派发能力。
type Service struct{}

// New 创建告警服务实例。
func New() *Service {
	return &Service{}
}

// StartMonitor 启动后台异常指标巡检协程（每 5 分钟检查高 5xx 错误率应用并派发告警）。
func StartMonitor(ctx context.Context) {
	monitorOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(5 * time.Minute)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					inspectHighErrorApps(ctx)
				}
			}
		}()
	})
}

func inspectHighErrorApps(ctx context.Context) {
	snap := telemetry.Default().Snapshot(15)
	for _, appStat := range snap.TopApps {
		if appStat.Requests < 10 {
			continue
		}
		errRate := float64(appStat.Errors) / float64(appStat.Requests)
		if errRate < 0.3 {
			continue
		}
		var ws *entity.Workspaces
		if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Slug: appStat.Workspace}).Scan(&ws); err != nil || ws == nil {
			continue
		}
		DispatchAsync(EventPayload{
			UserID:     ws.OwnerUserId,
			EventType:  EventAppHighErrorRate,
			Severity:   SeverityWarning,
			Title:      fmt.Sprintf("应用 %s/%s 近 15 分钟错误率过高（%.1f%%）", appStat.Workspace, appStat.App, errRate*100),
			Content:    fmt.Sprintf("近 15 分钟总请求 %d 次，异常响应 %d 次，平均耗时 %.1fms，请及时查看应用日志排查。", appStat.Requests, appStat.Errors, appStat.AvgMs),
			ResourceID: fmt.Sprintf("app:%s/%s", appStat.Workspace, appStat.App),
		})
	}
}

// DispatchAsync 异步安全派发告警事件（不阻塞主调用链路，并捕获未初始化数据库等非致命 panic 防击穿调用方进程）。
func DispatchAsync(payload EventPayload) {
	go func() {
		defer func() {
			_ = recover()
		}()
		runCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		New().Dispatch(runCtx, payload)
	}()
}

// Dispatch 同步匹配受众告警渠道并投递 Webhook，同时将投递结果写入 alert_events。
func (s *Service) Dispatch(ctx context.Context, payload EventPayload) {
	if strings.TrimSpace(payload.EventType) == "" || strings.TrimSpace(payload.Title) == "" {
		return
	}
	if payload.Severity == "" {
		payload.Severity = SeverityWarning
	}

	var channels []*entity.AlertChannels
	cols := dao.AlertChannels.Columns()
	m := dao.AlertChannels.Ctx(ctx).Where(do.AlertChannels{Enabled: true})
	if payload.UserID > 0 {
		m = m.WhereIn(cols.UserId, []int64{0, payload.UserID})
	} else {
		m = m.Where(do.AlertChannels{UserId: 0})
	}
	if err := m.Scan(&channels); err != nil || len(channels) == 0 {
		return
	}

	for _, ch := range channels {
		if !channelMatchesEvent(ch.EventsJson, payload.EventType) {
			continue
		}
		cooldownMin := ch.CooldownMinutes
		if cooldownMin <= 0 {
			cooldownMin = 15
		}
		cdKey := fmt.Sprintf("fnd:alert:cd:%d:%s:%s", ch.Id, payload.EventType, payload.ResourceID)
		if !claimCooldown(ctx, cdKey, time.Duration(cooldownMin)*time.Minute) {
			continue
		}
		statusCode, sendErr := sendWebhook(ctx, ch, payload)
		delStatus := "sent"
		errMsg := ""
		if sendErr != nil {
			delStatus = "failed"
			errMsg = sendErr.Error()
		}
		_, _ = dao.AlertEvents.Ctx(ctx).Data(do.AlertEvents{
			UserId:         payload.UserID,
			ChannelId:      ch.Id,
			ChannelName:    ch.Name,
			EventType:      payload.EventType,
			Severity:       payload.Severity,
			Title:          payload.Title,
			Content:        payload.Content,
			ResourceId:     payload.ResourceID,
			DeliveryStatus: delStatus,
			HttpStatus:     statusCode,
			ErrorMessage:   errMsg,
		}).Insert()
	}
}

// CheckAndDispatchLowBalance 检查指定用户可用额度是否低于其已订阅渠道的低余额预警线。
func (s *Service) CheckAndDispatchLowBalance(ctx context.Context, userID, availableMicro int64) {
	if userID <= 0 {
		return
	}
	var channels []*entity.AlertChannels
	if err := dao.AlertChannels.Ctx(ctx).Where(do.AlertChannels{
		UserId:  userID,
		Enabled: true,
	}).Scan(&channels); err != nil {
		return
	}
	for _, ch := range channels {
		if ch.LowBalanceMicro <= 0 || availableMicro > ch.LowBalanceMicro {
			continue
		}
		if !channelMatchesEvent(ch.EventsJson, EventBillingLowBalance) {
			continue
		}
		s.Dispatch(ctx, EventPayload{
			UserID:     userID,
			EventType:  EventBillingLowBalance,
			Severity:   SeverityWarning,
			Title:      fmt.Sprintf("个人计费账户可用额度低于预警线（当前 ¥%.4f）", float64(availableMicro)/1e6),
			Content:    fmt.Sprintf("当前可用总额度 ¥%.4f，已低于设定的预警阈值 ¥%.4f，请及时联系管理员调账或关注用量。", float64(availableMicro)/1e6, float64(ch.LowBalanceMicro)/1e6),
			ResourceID: fmt.Sprintf("user:%d:low_balance", userID),
		})
		return
	}
}

// ListChannels 列出当前用户可见的告警渠道（超管可同时查看全局渠道 user_id=0）。
func (s *Service) ListChannels(ctx context.Context, userID int64, isSuperAdmin bool) ([]ChannelView, error) {
	var rows []*entity.AlertChannels
	m := dao.AlertChannels.Ctx(ctx)
	if isSuperAdmin {
		m = m.WhereIn(dao.AlertChannels.Columns().UserId, []int64{0, userID})
	} else {
		m = m.Where(do.AlertChannels{UserId: userID})
	}
	if err := m.OrderDesc(dao.AlertChannels.Columns().Id).Scan(&rows); err != nil {
		return nil, gerror.Wrap(err, "查询告警渠道列表失败")
	}
	out := make([]ChannelView, 0, len(rows))
	for _, r := range rows {
		out = append(out, toChannelView(r))
	}
	return out, nil
}

// CreateChannel 新增告警通知渠道。
func (s *Service) CreateChannel(ctx context.Context, in SaveChannelInput) (*ChannelView, error) {
	if err := validateChannelInput(&in); err != nil {
		return nil, err
	}
	headersCipher, err := encryptHeaders(in.Headers, nil)
	if err != nil {
		return nil, err
	}
	eventsJSON, _ := json.Marshal(in.Events)
	id, err := dao.AlertChannels.Ctx(ctx).Data(do.AlertChannels{
		UserId:          in.UserID,
		Name:            in.Name,
		ChannelType:     in.ChannelType,
		WebhookUrl:      in.WebhookURL,
		HeadersCipher:   headersCipher,
		EventsJson:      string(eventsJSON),
		LowBalanceMicro: in.LowBalanceMicro,
		CooldownMinutes: in.CooldownMinutes,
		Enabled:         in.Enabled,
	}).InsertAndGetId()
	if err != nil {
		return nil, gerror.Wrap(err, "创建告警渠道失败")
	}
	var rec *entity.AlertChannels
	_ = dao.AlertChannels.Ctx(ctx).Where(do.AlertChannels{Id: id}).Scan(&rec)
	audit.Record(ctx, "alert.channel.create", "alert_channel", fmt.Sprintf("#%d(%s)", id, in.Name), map[string]any{
		"channel_type": in.ChannelType,
		"events":       in.Events,
		"is_global":    in.UserID == 0,
	})
	v := toChannelView(rec)
	return &v, nil
}

// UpdateChannel 更新指定告警渠道配置（保留掩码请求头原密文）。
func (s *Service) UpdateChannel(ctx context.Context, id, actorUserID int64, isSuperAdmin bool, in SaveChannelInput) (*ChannelView, error) {
	rec, err := s.requireChannelOwner(ctx, id, actorUserID, isSuperAdmin)
	if err != nil {
		return nil, err
	}
	if err = validateChannelInput(&in); err != nil {
		return nil, err
	}
	prevHeaders := decryptHeaders(rec.HeadersCipher)
	headersCipher, err := encryptHeaders(in.Headers, prevHeaders)
	if err != nil {
		return nil, err
	}
	eventsJSON, _ := json.Marshal(in.Events)
	if _, err = dao.AlertChannels.Ctx(ctx).Where(do.AlertChannels{Id: rec.Id}).Data(do.AlertChannels{
		Name:            in.Name,
		ChannelType:     in.ChannelType,
		WebhookUrl:      in.WebhookURL,
		HeadersCipher:   headersCipher,
		EventsJson:      string(eventsJSON),
		LowBalanceMicro: in.LowBalanceMicro,
		CooldownMinutes: in.CooldownMinutes,
		Enabled:         in.Enabled,
	}).Update(); err != nil {
		return nil, gerror.Wrap(err, "更新告警渠道失败")
	}
	var refreshed *entity.AlertChannels
	_ = dao.AlertChannels.Ctx(ctx).Where(do.AlertChannels{Id: rec.Id}).Scan(&refreshed)
	audit.Record(ctx, "alert.channel.update", "alert_channel", fmt.Sprintf("#%d(%s)", rec.Id, in.Name), map[string]any{
		"enabled": in.Enabled,
		"events":  in.Events,
	})
	v := toChannelView(refreshed)
	return &v, nil
}

// DeleteChannel 删除告警渠道。
func (s *Service) DeleteChannel(ctx context.Context, id, actorUserID int64, isSuperAdmin bool) error {
	rec, err := s.requireChannelOwner(ctx, id, actorUserID, isSuperAdmin)
	if err != nil {
		return err
	}
	if _, err = dao.AlertChannels.Ctx(ctx).Where(do.AlertChannels{Id: rec.Id}).Delete(); err != nil {
		return gerror.Wrap(err, "删除告警渠道失败")
	}
	audit.Record(ctx, "alert.channel.delete", "alert_channel", fmt.Sprintf("#%d(%s)", rec.Id, rec.Name), nil)
	return nil
}

// TestChannel 立即向目标渠道发送一条真实测试告警并返回投递结果。
func (s *Service) TestChannel(ctx context.Context, id, actorUserID int64, isSuperAdmin bool) (*TestResult, error) {
	rec, err := s.requireChannelOwner(ctx, id, actorUserID, isSuperAdmin)
	if err != nil {
		return nil, err
	}
	payload := EventPayload{
		UserID:     rec.UserId,
		EventType:  "alert.test",
		Severity:   SeverityInfo,
		Title:      fmt.Sprintf("fndeck 告警连通测试（%s）", rec.Name),
		Content:    fmt.Sprintf("这是一条来自 fndeck 告警渠道「%s」的测试消息，收到即说明 Webhook 地址与请求头配置正常。", rec.Name),
		ResourceID: fmt.Sprintf("channel:%d", rec.Id),
	}
	statusCode, sendErr := sendWebhook(ctx, rec, payload)
	res := &TestResult{
		Delivered:  sendErr == nil,
		HTTPStatus: statusCode,
	}
	delStatus := "sent"
	if sendErr != nil {
		res.Error = sendErr.Error()
		delStatus = "failed"
	}
	_, _ = dao.AlertEvents.Ctx(ctx).Data(do.AlertEvents{
		UserId:         rec.UserId,
		ChannelId:      rec.Id,
		ChannelName:    rec.Name,
		EventType:      payload.EventType,
		Severity:       payload.Severity,
		Title:          payload.Title,
		Content:        payload.Content,
		ResourceId:     payload.ResourceID,
		DeliveryStatus: delStatus,
		HttpStatus:     statusCode,
		ErrorMessage:   res.Error,
	}).Insert()
	return res, nil
}

// ListEvents 分页查询告警触发与投递审计历史。
func (s *Service) ListEvents(ctx context.Context, userID int64, isSuperAdmin bool, limit, offset int) ([]EventView, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 40
	}
	if offset < 0 {
		offset = 0
	}
	m := dao.AlertEvents.Ctx(ctx)
	if !isSuperAdmin {
		m = m.Where(do.AlertEvents{UserId: userID})
	}
	total, err := m.Count()
	if err != nil {
		return nil, 0, gerror.Wrap(err, "统计告警历史总数失败")
	}
	var rows []*entity.AlertEvents
	if err = m.OrderDesc(dao.AlertEvents.Columns().Id).Limit(limit).Offset(offset).Scan(&rows); err != nil {
		return nil, 0, gerror.Wrap(err, "查询告警历史失败")
	}
	out := make([]EventView, 0, len(rows))
	for _, r := range rows {
		created := ""
		if r.CreatedAt != nil {
			created = r.CreatedAt.Format("Y-m-d H:i:s")
		}
		out = append(out, EventView{
			Id:             r.Id,
			UserID:         r.UserId,
			ChannelID:      r.ChannelId,
			ChannelName:    r.ChannelName,
			EventType:      r.EventType,
			Severity:       r.Severity,
			Title:          r.Title,
			Content:        r.Content,
			ResourceID:     r.ResourceId,
			DeliveryStatus: r.DeliveryStatus,
			HTTPStatus:     r.HttpStatus,
			ErrorMessage:   r.ErrorMessage,
			CreatedAt:      created,
		})
	}
	return out, total, nil
}

func (s *Service) requireChannelOwner(ctx context.Context, id, actorUserID int64, isSuperAdmin bool) (*entity.AlertChannels, error) {
	var rec *entity.AlertChannels
	if err := dao.AlertChannels.Ctx(ctx).Where(do.AlertChannels{Id: id}).Scan(&rec); err != nil || rec == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "告警渠道不存在")
	}
	if !isSuperAdmin && rec.UserId != actorUserID {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "无权操作他人的告警渠道")
	}
	return rec, nil
}

func validateChannelInput(in *SaveChannelInput) error {
	in.Name = strings.TrimSpace(in.Name)
	in.WebhookURL = strings.TrimSpace(in.WebhookURL)
	if in.Name == "" {
		return gerror.NewCode(gcode.CodeValidationFailed, "告警渠道名称不能为空")
	}
	if err := netguard.ValidateOutboundURL(in.WebhookURL); err != nil {
		return err
	}
	if in.ChannelType != ChannelTypeMarkdown {
		in.ChannelType = ChannelTypeWebhook
	}
	if in.CooldownMinutes <= 0 {
		in.CooldownMinutes = 15
	}
	if in.CooldownMinutes > 1440 {
		in.CooldownMinutes = 1440
	}
	if in.LowBalanceMicro < 0 {
		in.LowBalanceMicro = 0
	}
	if in.Events == nil {
		in.Events = []string{}
	}
	return nil
}

// BuildWebhookBody 根据渠道格式类型构造发送给目标接收端的请求体字节。
func BuildWebhookBody(channelType string, payload EventPayload) []byte {
	nowStr := time.Now().Format("2006-01-02 15:04:05")
	if channelType == ChannelTypeMarkdown {
		body := map[string]any{
			"msgtype": "markdown",
			"markdown": map[string]string{
				"title": payload.Title,
				"text": fmt.Sprintf("### [%s] %s\n\n- **事件类型**：`%s`\n- **关联资源**：`%s`\n- **触发时间**：%s\n\n%s",
					strings.ToUpper(payload.Severity), payload.Title, payload.EventType, payload.ResourceID, nowStr, payload.Content),
			},
		}
		b, _ := json.Marshal(body)
		return b
	}
	body := map[string]any{
		"source":      "fndeck",
		"event_type":  payload.EventType,
		"severity":    payload.Severity,
		"title":       payload.Title,
		"content":     payload.Content,
		"resource_id": payload.ResourceID,
		"timestamp":   nowStr,
		"meta":        payload.Meta,
	}
	b, _ := json.Marshal(body)
	return b
}

func sendWebhook(ctx context.Context, ch *entity.AlertChannels, payload EventPayload) (int, error) {
	if err := netguard.ValidateOutboundURL(ch.WebhookUrl); err != nil {
		return 0, err
	}
	body := BuildWebhookBody(ch.ChannelType, payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ch.WebhookUrl, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("User-Agent", "fndeck-alert/1.0")
	for k, v := range decryptHeaders(ch.HeadersCipher) {
		if strings.TrimSpace(k) != "" && v != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		g.Log().Warningf(ctx, "发送告警 Webhook 失败 channel=%s err=%v", ch.Name, err)
		return 0, gerror.New("Webhook 投递失败，请确认目标公网地址可达")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, gerror.Newf("目标接收端返回异常状态码 HTTP %d", resp.StatusCode)
	}
	return resp.StatusCode, nil
}

func channelMatchesEvent(eventsJSON, eventType string) bool {
	var list []string
	if err := json.Unmarshal([]byte(eventsJSON), &list); err != nil || len(list) == 0 {
		return true // 未勾选具体事件时默认订阅全部
	}
	for _, item := range list {
		if item == "*" || item == eventType {
			return true
		}
	}
	return false
}

func claimCooldown(ctx context.Context, key string, ttl time.Duration) bool {
	if rdb := redisclient.Default(); rdb != nil {
		ok, err := rdb.SetNX(ctx, key, "1", ttl).Result()
		if err == nil {
			return ok
		}
	}
	cooldownMu.Lock()
	defer cooldownMu.Unlock()
	now := time.Now()
	for k, exp := range localCooldown {
		if now.After(exp) {
			delete(localCooldown, k)
		}
	}
	if _, exists := localCooldown[key]; exists {
		return false
	}
	localCooldown[key] = now.Add(ttl)
	return true
}

func encryptHeaders(incoming, prev map[string]string) (string, error) {
	if len(incoming) == 0 {
		return "", nil
	}
	merged := make(map[string]string, len(incoming))
	for k, v := range incoming {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		val := strings.TrimSpace(v)
		if (val == "" || val == maskedHeaderPlaceholder) && prev != nil {
			if old, ok := prev[key]; ok {
				val = old
			}
		}
		if val != "" {
			merged[key] = val
		}
	}
	if len(merged) == 0 {
		return "", nil
	}
	raw, _ := json.Marshal(merged)
	return crypto.EncryptSecret(string(raw))
}

func decryptHeaders(cipherText string) map[string]string {
	out := map[string]string{}
	if strings.TrimSpace(cipherText) == "" {
		return out
	}
	plain, err := crypto.DecryptSecret(cipherText)
	if err != nil {
		return out
	}
	_ = json.Unmarshal([]byte(plain), &out)
	return out
}

func toChannelView(r *entity.AlertChannels) ChannelView {
	if r == nil {
		return ChannelView{}
	}
	rawHeaders := decryptHeaders(r.HeadersCipher)
	safeHeaders := make(map[string]string, len(rawHeaders))
	for k, v := range rawHeaders {
		lk := strings.ToLower(k)
		if strings.Contains(lk, "auth") || strings.Contains(lk, "token") || strings.Contains(lk, "key") || strings.Contains(lk, "secret") {
			safeHeaders[k] = maskedHeaderPlaceholder
		} else {
			safeHeaders[k] = v
		}
	}
	var events []string
	_ = json.Unmarshal([]byte(r.EventsJson), &events)
	if events == nil {
		events = []string{}
	}
	v := ChannelView{
		Id:              r.Id,
		UserID:          r.UserId,
		IsGlobal:        r.UserId == 0,
		Name:            r.Name,
		ChannelType:     r.ChannelType,
		WebhookURL:      r.WebhookUrl,
		Headers:         safeHeaders,
		Events:          events,
		LowBalanceMicro: r.LowBalanceMicro,
		CooldownMinutes: r.CooldownMinutes,
		Enabled:         r.Enabled,
	}
	if r.CreatedAt != nil {
		v.CreatedAt = r.CreatedAt.Format("Y-m-d H:i:s")
	}
	if r.UpdatedAt != nil {
		v.UpdatedAt = r.UpdatedAt.Format("Y-m-d H:i:s")
	}
	return v
}
