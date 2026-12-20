package alert

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestChannelMatchesEventAndWebhookPayload(t *testing.T) {
	if !channelMatchesEvent("[]", EventBillingOverdue) {
		t.Fatal("空事件列表应默认匹配全部事件")
	}
	if !channelMatchesEvent(`["billing.overdue","cron.failed"]`, EventCronFailed) {
		t.Fatal("已勾选事件应匹配成功")
	}
	if channelMatchesEvent(`["billing.overdue"]`, EventNodeOffline) {
		t.Fatal("未勾选事件不应匹配")
	}

	raw := BuildWebhookBody(ChannelTypeMarkdown, EventPayload{
		EventType:  EventBillingOverdue,
		Severity:   SeverityCritical,
		Title:      "测试欠费告警",
		Content:    "余额不足",
		ResourceID: "user:1",
	})
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("解析 markdown webhook 载荷失败: %v", err)
	}
	if parsed["msgtype"] != "markdown" {
		t.Fatalf("markdown 模板 msgtype 异常: %v", parsed["msgtype"])
	}
	md := parsed["markdown"].(map[string]any)
	if !strings.Contains(md["text"].(string), "测试欠费告警") {
		t.Fatalf("markdown 文本未包含标题: %v", md["text"])
	}
}
