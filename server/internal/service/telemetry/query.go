package telemetry

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
)

// AccessLogItem 是观测台返回的单条网关访问日志。原始字段保留，便于前端后续扩展展示。
type AccessLogItem map[string]any

// QueryAccessLogs 通过服务端凭据查询指定应用的历史访问日志。
// workspace/app/user/appID 均由 Hub 侧解析，不接受浏览器传入的自由过滤条件，避免跨租户查询。
func (m *Manager) QueryAccessLogs(ctx context.Context, workspace, app string, userID, appID int64, from, to time.Time, limit int, keyword string) ([]AccessLogItem, error) {
	cfg := m.CurrentConfig()
	if !cfg.Enabled || !cfg.EnableLogs {
		return nil, gerror.New("应用日志观测未启用")
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(cfg.LogsEndpoint), "/")
	}
	base = strings.TrimSuffix(base, "/v1/logs")
	if base == "" {
		return nil, gerror.New("未配置日志观测查询地址")
	}
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	where := fmt.Sprintf("fndeck_user_id = %d AND fndeck_app_id = %d AND fndeck_workspace = '%s' AND fndeck_app = '%s'", userID, appID, sqlQuote(workspace), sqlQuote(app))
	if strings.TrimSpace(keyword) != "" {
		where += " AND body ILIKE '%" + sqlQuote(keyword) + "%'"
	}
	sql := fmt.Sprintf("SELECT * FROM %s WHERE %s ORDER BY _timestamp DESC LIMIT %d", sqlStreamName(cfg.StreamName), where, limit)
	payload := map[string]any{"query": map[string]any{"sql": sql, "start_time": from.UnixMilli(), "end_time": to.UnixMilli(), "from": 0, "size": limit}}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/_search", strings.NewReader(string(raw)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range cfg.Headers {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			req.Header.Set(k, v)
		}
	}
	if stream := strings.TrimSpace(cfg.StreamName); stream != "" {
		req.Header.Set("stream-name", stream)
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, gerror.Newf("日志观测查询失败（HTTP %d）", resp.StatusCode)
	}
	var decoded struct {
		Hits []AccessLogItem `json:"hits"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, err
	}
	return decoded.Hits, nil
}

func sqlQuote(s string) string { return strings.ReplaceAll(s, "'", "''") }
func sqlStreamName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "default"
	}
	for _, r := range name {
		if !(r == '_' || r == '-' || r == '.' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return "default"
		}
	}
	return `"` + strconv.Quote(name)[1:len(strconv.Quote(name))-1] + `"`
}
