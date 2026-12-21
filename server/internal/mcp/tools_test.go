package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// TestToolDefinitionsPreciselyEleven 验证 MCP 工具清单保持精简的 11 个核心工具，
// 且已移除的高危/低频工具（delete_app / rollback_app / manage_domain / manage_files）不再暴露。
func TestToolDefinitionsPreciselyEleven(t *testing.T) {
	defs := toolDefinitions()
	wantNames := []string{
		"list_nodes",
		"create_app",
		"list_apps",
		"deploy_code",
		"deploy_image",
		"set_env",
		"query_kv",
		"query_app_sql",
		"get_logs",
		"manage_cron",
		"deploy_static",
	}
	if len(defs) != len(wantNames) {
		t.Fatalf("MCP 工具数量应为 %d，实际=%d", len(wantNames), len(defs))
	}
	seen := make(map[string]bool, len(defs))
	for _, d := range defs {
		name, _ := d["name"].(string)
		seen[name] = true
	}
	for _, name := range wantNames {
		if !seen[name] {
			t.Fatalf("缺少应保留的 MCP 工具: %s", name)
		}
	}

	srv := New()
	for _, removed := range []string{"delete_app", "rollback_app", "manage_domain", "manage_files"} {
		if seen[removed] {
			t.Fatalf("已移除的 MCP 工具不应继续暴露: %s", removed)
		}
		_, err := srv.executeTool(context.Background(), removed, json.RawMessage(`{}`))
		if err == nil || !strings.Contains(err.Error(), "未知 MCP 工具") {
			t.Fatalf("调用已移除工具 %s 应返回未知工具错误，实际 err=%v", removed, err)
		}
	}
}
