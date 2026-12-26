package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// TestToolDefinitionsPreciselyTwelve 验证 MCP 工具清单保持精简的 12 个核心工具（含 list_workspaces 与大包短效直传 prepare_deploy_upload），
// 且已移除的创建/高危/低频工具（create_app / delete_app / rollback_app / manage_domain / manage_files）不再暴露。
func TestToolDefinitionsPreciselyTwelve(t *testing.T) {
	defs := toolDefinitions()
	wantNames := []string{
		"list_workspaces",
		"list_nodes",
		"list_apps",
		"prepare_deploy_upload",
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
	seen := make(map[string]map[string]any, len(defs))
	for _, d := range defs {
		name, _ := d["name"].(string)
		seen[name] = d
	}
	for _, name := range wantNames {
		if _, ok := seen[name]; !ok {
			t.Fatalf("缺少应保留的 MCP 工具: %s", name)
		}
	}

	// 验证 deploy_code 与 deploy_static 均已开放 upload_id 入参（与 files 二选一）
	for _, toolName := range []string{"deploy_code", "deploy_static"} {
		schema, _ := seen[toolName]["inputSchema"].(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		if _, ok := props["upload_id"]; !ok {
			t.Fatalf("MCP 工具 %s 缺少 upload_id 参数定义", toolName)
		}
	}

	srv := New()
	for _, removed := range []string{"create_app", "delete_app", "rollback_app", "manage_domain", "manage_files"} {
		if _, ok := seen[removed]; ok {
			t.Fatalf("已移除的 MCP 工具不应继续暴露: %s", removed)
		}
		_, err := srv.executeTool(context.Background(), removed, json.RawMessage(`{}`))
		if err == nil || !strings.Contains(err.Error(), "未知 MCP 工具") {
			t.Fatalf("调用已移除工具 %s 应返回未知工具错误，实际 err=%v", removed, err)
		}
	}
}
