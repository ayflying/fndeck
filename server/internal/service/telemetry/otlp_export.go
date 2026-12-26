package telemetry

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
)

func resolveOTLPEndpoints(cfg OTLPConfig) (logsURL, metricsURL string) {
	base := strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	logsURL = strings.TrimSpace(cfg.LogsEndpoint)
	metricsURL = strings.TrimSpace(cfg.MetricsEndpoint)
	if logsURL == "" && base != "" {
		if strings.HasSuffix(base, "/v1/logs") {
			logsURL = base
		} else {
			logsURL = base + "/v1/logs"
		}
	}
	if metricsURL == "" && base != "" {
		if strings.HasSuffix(base, "/v1/metrics") {
			metricsURL = base
		} else {
			metricsURL = base + "/v1/metrics"
		}
	}
	return logsURL, metricsURL
}

// resolveLogStreamName 统一解析 OTLP 日志目标流名：优先独立 StreamName，其次回落历史 Headers 中的 stream-name。
func resolveLogStreamName(cfg OTLPConfig) string {
	if stream := strings.TrimSpace(cfg.StreamName); stream != "" {
		return stream
	}
	for k, v := range cfg.Headers {
		if strings.EqualFold(strings.TrimSpace(k), "stream-name") && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (m *Manager) pushOTLPLogs(ctx context.Context, cfg OTLPConfig, targetURL string, batch []pendingLog) (int, error) {
	// 日志流名优先于自定义 Headers 中的 stream-name，避免历史配置与新字段冲突；未配置时不覆盖，沿用接收端默认流。
	headers := cloneHeaders(cfg.Headers)
	if stream := strings.TrimSpace(cfg.StreamName); stream != "" {
		headers["stream-name"] = stream
	}
	records := make([]map[string]any, 0, len(batch))
	for _, item := range batch {
		// 统一写入标准化属性（含 0 值数值列），确保可观测平台首次入库即建立完整一致 Schema，避免聚合 SQL 缺列报错。
		attrs := []map[string]any{
			otlpKV("fndeck.category", normalizeCategory(item.category, CategoryFn)),
			otlpKV("fndeck.operation", item.operation),
			otlpKV("fndeck.target", item.target),
			otlpIntKV("fndeck.egress_bytes", maxInt64Zero(item.egressBytes)),
			otlpIntKV("fndeck.db_ru", maxInt64Zero(item.dbRU)),
			otlpIntKV("fndeck.db_wu", maxInt64Zero(item.dbWU)),
			otlpFloatKV("fndeck.latency_ms", item.latencyMs),
		}
		if item.userID > 0 {
			attrs = append(attrs, otlpIntKV("fndeck.user_id", item.userID))
		}
		if item.workspaceID > 0 {
			attrs = append(attrs, otlpIntKV("fndeck.workspace_id", item.workspaceID))
		}
		if item.appID > 0 {
			attrs = append(attrs, otlpIntKV("fndeck.app_id", item.appID))
		}
		if item.app != "" {
			attrs = append(attrs, otlpKV("fndeck.app", item.app))
		}
		if item.status > 0 {
			attrs = append(attrs, otlpIntKV("http.response.status_code", int64(item.status)))
		}
		if item.method != "" {
			attrs = append(attrs, otlpKV("http.request.method", item.method))
		}
		if item.path != "" {
			attrs = append(attrs, otlpKV("url.path", item.path))
		}
		records = append(records, map[string]any{
			"timeUnixNano": strconv.FormatInt(item.tsNano, 10),
			"severityText": item.severity,
			"body":         map[string]any{"stringValue": item.body},
			"attributes":   attrs,
		})
	}
	payload := map[string]any{
		"resourceLogs": []map[string]any{
			{
				"resource": map[string]any{
					"attributes": []map[string]any{otlpKV("service.name", cfg.ServiceName)},
				},
				"scopeLogs": []map[string]any{
					{
						"scope":      map[string]any{"name": "fndeck.gateway"},
						"logRecords": records,
					},
				},
			},
		},
	}
	return m.postOTLPJSON(ctx, targetURL, headers, payload)
}

func (m *Manager) pushOTLPMetrics(ctx context.Context, cfg OTLPConfig, targetURL string, reqDelta, errDelta int64) (int, error) {
	nowNano := strconv.FormatInt(time.Now().UnixNano(), 10)
	payload := map[string]any{
		"resourceMetrics": []map[string]any{
			{
				"resource": map[string]any{
					"attributes": []map[string]any{otlpKV("service.name", cfg.ServiceName)},
				},
				"scopeMetrics": []map[string]any{
					{
						"scope": map[string]any{"name": "fndeck.gateway"},
						"metrics": []map[string]any{
							{
								"name": "fndeck.gateway.requests",
								"sum": map[string]any{
									"aggregationTemporality": 1,
									"isMonotonic":            true,
									"dataPoints": []map[string]any{
										{"timeUnixNano": nowNano, "asInt": strconv.FormatInt(reqDelta, 10)},
									},
								},
							},
							{
								"name": "fndeck.gateway.errors",
								"sum": map[string]any{
									"aggregationTemporality": 1,
									"isMonotonic":            true,
									"dataPoints": []map[string]any{
										{"timeUnixNano": nowNano, "asInt": strconv.FormatInt(errDelta, 10)},
									},
								},
							},
						},
					},
				},
			},
		},
	}
	return m.postOTLPJSON(ctx, targetURL, cfg.Headers, payload)
}

// postOTLPJSON 序列化并发送 OTLP/HTTP JSON 批次，超过 1KB 自动启用 gzip 压缩削减出口带宽。
func (m *Manager) postOTLPJSON(ctx context.Context, targetURL string, headers map[string]string, payload any) (int, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	bodyBytes := raw
	useGzip := false
	if len(raw) >= gzipMinBodyBytes {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		if _, wErr := gz.Write(raw); wErr == nil && gz.Close() == nil && buf.Len() < len(raw) {
			bodyBytes = buf.Bytes()
			useGzip = true
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if useGzip {
		req.Header.Set("Content-Encoding", "gzip")
	}
	for k, v := range headers {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			req.Header.Set(strings.TrimSpace(k), strings.TrimSpace(v))
		}
	}
	client := m.httpClient
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, gerror.Newf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return resp.StatusCode, nil
}

func cloneHeaders(src map[string]string) map[string]string {
	out := make(map[string]string, len(src)+1)
	for k, v := range src {
		out[k] = v
	}
	return out
}

func otlpKV(k, v string) map[string]any {
	return map[string]any{
		"key":   k,
		"value": map[string]any{"stringValue": v},
	}
}

func otlpIntKV(k string, v int64) map[string]any {
	return map[string]any{
		"key":   k,
		"value": map[string]any{"intValue": strconv.FormatInt(v, 10)},
	}
}

func otlpFloatKV(k string, v float64) map[string]any {
	return map[string]any{
		"key":   k,
		"value": map[string]any{"doubleValue": v},
	}
}
