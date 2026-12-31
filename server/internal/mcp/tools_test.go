package mcp

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	appv1 "github.com/ayflying/fndeck/server/api/app/v1"
	nodev1 "github.com/ayflying/fndeck/server/api/node/v1"
	wsv1 "github.com/ayflying/fndeck/server/api/workspace/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	svcWorkspace "github.com/ayflying/fndeck/server/internal/service/workspace"
)

// TestToolDefinitionsPreciselyThirteen 验证 MCP 工具清单保持精简的 13 个核心工具（含仅限免费版的 create_app、list_workspaces 与支持全链路分片上传的 prepare_deploy_upload），
// 且高危/低频工具（delete_app / rollback_app / manage_domain / manage_files）仍不暴露。
func TestToolDefinitionsPreciselyThirteen(t *testing.T) {
	defs := toolDefinitions()
	wantNames := []string{
		"list_workspaces",
		"list_nodes",
		"list_apps",
		"create_app",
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

	// 验证 create_app 严格不暴露付费套餐或超额按量参数，仅允许创建免费版应用
	createSchema, _ := seen["create_app"]["inputSchema"].(map[string]any)
	createProps, _ := createSchema["properties"].(map[string]any)
	for _, forbidden := range []string{"plan_id", "overage_payg"} {
		if _, ok := createProps[forbidden]; ok {
			t.Fatalf("MCP create_app 不应暴露计费参数 %s", forbidden)
		}
	}
	if _, ok := createProps["slug"]; !ok {
		t.Fatalf("MCP create_app 缺少 slug 参数定义")
	}

	// 验证 prepare_deploy_upload 原工具直接开放 code / static / file 三类分片上传目标与 action=prepare|upload_part|complete
	prepSchema, _ := seen["prepare_deploy_upload"]["inputSchema"].(map[string]any)
	prepProps, _ := prepSchema["properties"].(map[string]any)
	targetProp, _ := prepProps["target"].(map[string]any)
	enumVals, _ := targetProp["enum"].([]string)
	if joined := strings.Join(enumVals, ","); joined != "code,static,file" {
		t.Fatalf("MCP 工具 prepare_deploy_upload 的 target enum 应为 code,static,file，实际=%q", joined)
	}
	actionProp, _ := prepProps["action"].(map[string]any)
	actionVals, _ := actionProp["enum"].([]string)
	if joined := strings.Join(actionVals, ","); joined != "prepare,upload_part,complete" {
		t.Fatalf("MCP 工具 prepare_deploy_upload 的 action enum 应为 prepare,upload_part,complete，实际=%q", joined)
	}
	for _, field := range []string{"upload_id", "part", "data_base64", "data_text", "total_parts", "sha256"} {
		if _, ok := prepProps[field]; !ok {
			t.Fatalf("MCP 工具 prepare_deploy_upload 缺少分片上传参数 %s", field)
		}
	}

	// 验证 deploy_code 与 deploy_static 均已开放 upload_id 与 file_uploads 入参（全面支持分片归档与分片单文件）
	for _, toolName := range []string{"deploy_code", "deploy_static"} {
		schema, _ := seen[toolName]["inputSchema"].(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		if _, ok := props["upload_id"]; !ok {
			t.Fatalf("MCP 工具 %s 缺少 upload_id 参数定义", toolName)
		}
		if _, ok := props["file_uploads"]; !ok {
			t.Fatalf("MCP 工具 %s 缺少 file_uploads 参数定义", toolName)
		}
	}
	staticSchema, _ := seen["deploy_static"]["inputSchema"].(map[string]any)
	staticProps, _ := staticSchema["properties"].(map[string]any)
	if _, ok := staticProps["patch"]; !ok {
		t.Fatalf("MCP 工具 deploy_static 缺少 patch 增量更新参数定义")
	}

	// 验证 create_app / deploy_code / deploy_image 描述及全局 instructions 均完整说明云存储 /data/v1/files（含分片上传）用法
	if !strings.Contains(mcpServerInstructions, "/data/v1/files") ||
		!strings.Contains(mcpServerInstructions, "/data/v1/files/multipart") ||
		!strings.Contains(mcpServerInstructions, `action="upload_part"`) ||
		!strings.Contains(mcpServerInstructions, "/data/v1/files/sign") {
		t.Fatalf("MCP initialize instructions 缺少云存储或分片上传用法说明")
	}
	for _, toolName := range []string{"create_app", "deploy_code", "deploy_image"} {
		desc, _ := seen[toolName]["description"].(string)
		if !strings.Contains(desc, "/data/v1/files") {
			t.Fatalf("MCP 工具 %s 描述缺少内置云存储 /data/v1/files 说明", toolName)
		}
	}
	// 验证 set_env 暴露 apply 参数并说明默认自动零停机滚动生效
	setEnvSchema, _ := seen["set_env"]["inputSchema"].(map[string]any)
	setEnvProps, _ := setEnvSchema["properties"].(map[string]any)
	if _, ok := setEnvProps["apply"]; !ok {
		t.Fatalf("MCP set_env 缺少 apply 参数定义")
	}
	setEnvDesc, _ := seen["set_env"]["description"].(string)
	if !strings.Contains(setEnvDesc, "零停机滚动生效") {
		t.Fatalf("MCP set_env 描述应注明默认零停机滚动生效")
	}

	srv := New()
	for _, removed := range []string{"delete_app", "rollback_app", "manage_domain", "manage_files"} {
		if _, ok := seen[removed]; ok {
			t.Fatalf("已移除的 MCP 工具不应继续暴露: %s", removed)
		}
		_, err := srv.executeTool(context.Background(), removed, json.RawMessage(`{}`))
		if err == nil || !strings.Contains(err.Error(), "未知 MCP 工具") {
			t.Fatalf("调用已移除工具 %s 应返回未知工具错误，实际 err=%v", removed, err)
		}
	}
}

func TestPickUniqueWorkspaceForApp(t *testing.T) {
	items := []appv1.AppItem{
		{WorkspaceSlug: "bob", Slug: "my-own-app"},
		{WorkspaceSlug: "alice", Slug: "shared-collab-app"},
		{WorkspaceSlug: "bob", Slug: "dup-app"},
		{WorkspaceSlug: "alice", Slug: "dup-app"},
	}

	// 单应用协作者省略 workspace 时应能直接定位到协作空间
	ws, err := pickUniqueWorkspaceForApp(items, "shared-collab-app")
	if err != nil || ws != "alice" {
		t.Fatalf("预期唯一命中协作空间 alice，实际 ws=%q err=%v", ws, err)
	}

	// 跨空间同名应用应返回明确的消歧报错
	ws, err = pickUniqueWorkspaceForApp(items, "dup-app")
	if err == nil || !strings.Contains(err.Error(), "请显式传入 workspace") {
		t.Fatalf("跨空间同名应用应提示指定 workspace，实际 ws=%q err=%v", ws, err)
	}

	// 未命中返回空串与 nil，交由下游标准逻辑处理
	ws, err = pickUniqueWorkspaceForApp(items, "not-exists")
	if err != nil || ws != "" {
		t.Fatalf("未命中时应返回空串，实际 ws=%q err=%v", ws, err)
	}
}

func TestPickWritableWorkspace(t *testing.T) {
	// 跳过仅 app_collaborator / viewer 角色，选择首个 developer+ 空间
	ws, err := pickWritableWorkspace([]wsv1.WorkspaceItem{
		{Slug: "shared-ws", Role: svcWorkspace.RoleAppCollaborator},
		{Slug: "readonly-ws", Role: consts.WorkspaceRoleViewer},
		{Slug: "dev-ws", Role: consts.WorkspaceRoleDev},
		{Slug: "own-ws", Role: consts.WorkspaceRoleOwner},
	}, false)
	if err != nil || ws != "dev-ws" {
		t.Fatalf("预期选择首个 developer+ 空间 dev-ws，实际 ws=%q err=%v", ws, err)
	}

	// 若仅有协作空间和只读空间，应拒绝自动新建
	_, err = pickWritableWorkspace([]wsv1.WorkspaceItem{
		{Slug: "shared-ws", Role: svcWorkspace.RoleAppCollaborator},
		{Slug: "readonly-ws", Role: consts.WorkspaceRoleViewer},
	}, false)
	if err == nil {
		t.Fatalf("无 developer+ 空间时应返回权限错误")
	}
}

func TestPickPreferredPoolSlug(t *testing.T) {
	slug, err := pickPreferredPoolSlug([]nodev1.NodePoolItem{
		{Slug: "offline-pool", OnlineNodes: 0},
		{Slug: "online-pool", OnlineNodes: 2},
	})
	if err != nil || slug != "online-pool" {
		t.Fatalf("预期优先选择在线节点池 online-pool，实际 slug=%q err=%v", slug, err)
	}

	slug, err = pickPreferredPoolSlug([]nodev1.NodePoolItem{
		{Slug: "offline-only", OnlineNodes: 0},
	})
	if err != nil || slug != "offline-only" {
		t.Fatalf("无在线节点时应兜底首个可见池 offline-only，实际 slug=%q err=%v", slug, err)
	}

	if _, err = pickPreferredPoolSlug(nil); err == nil {
		t.Fatalf("空节点池列表应返回错误")
	}
}

func TestBuildPrepareUploadPayloadChunkedExamples(t *testing.T) {
	t.Setenv("FNDECK_JWT_SECRET", "mcp-prepare-upload-test-secret")
	for _, target := range []string{artifact.UploadTargetCode, artifact.UploadTargetStatic, artifact.UploadTargetFile} {
		ticket, err := artifact.IssueUploadTicket(42, target, 5*time.Minute)
		if err != nil {
			t.Fatalf("签发 %s 凭证失败: %v", target, err)
		}
		payload := buildPrepareUploadPayload("demo-app", target, ticket, "https://hub.example.com/internal/deploy-uploads/"+ticket.UploadID+"?app_id=42&target="+target)
		examples, _ := payload["upload_examples"].(map[string]string)
		if !strings.Contains(examples["linux_macos_chunked"], "&part=") || !strings.Contains(examples["linux_macos_chunked"], "&complete=1&total_parts=") {
			t.Fatalf("target=%s 缺少 linux_macos_chunked 分片上传示例", target)
		}
		if !strings.Contains(examples["windows_ps_chunked"], "&part=") || !strings.Contains(examples["windows_ps_chunked"], "&complete=1&total_parts=") {
			t.Fatalf("target=%s 缺少 windows_ps_chunked 分片上传示例", target)
		}
		chunkMeta, _ := payload["chunked_upload"].(map[string]any)
		mcpActions, _ := chunkMeta["mcp_actions"].([]string)
		if strings.Join(mcpActions, ",") != "upload_part,complete" {
			t.Fatalf("target=%s chunked_upload 缺少 mcp_actions=[upload_part,complete] 提示", target)
		}
	}
}

func TestExecuteUploadChunkArchiveAndSingleFile(t *testing.T) {
	t.Setenv("FNDECK_JWT_SECRET", "mcp-upload-chunk-test-secret")
	t.Setenv("FNDECK_ARTIFACT_DIR", t.TempDir())
	artSvc := artifact.New()
	ctx := context.Background()

	// 1. 压缩包目标（static）：使用 data_base64 乱序上传 3 片并重试覆盖第 2 片后合并校验 SHA-256
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	fw, err := zw.Create("dist/index.html")
	if err != nil {
		t.Fatalf("创建测试 zip 失败: %v", err)
	}
	_, _ = fw.Write([]byte("<h1>hello chunked static</h1>" + strings.Repeat("x", 1024)))
	_ = zw.Close()
	zipRaw := zipBuf.Bytes()
	wantZipSHA := sha256.Sum256(zipRaw)
	wantZipSHAHex := hex.EncodeToString(wantZipSHA[:])

	staticTicket, err := artifact.IssueUploadTicket(101, artifact.UploadTargetStatic, 5*time.Minute)
	if err != nil {
		t.Fatalf("签发 static 凭证失败: %v", err)
	}
	cut1 := len(zipRaw) / 3
	cut2 := (len(zipRaw) * 2) / 3
	parts := [][]byte{zipRaw[:cut1], zipRaw[cut1:cut2], zipRaw[cut2:]}

	// 乱序上传：1 -> 3 -> 2(坏片) -> 2(重传覆盖)
	for _, item := range []struct {
		part int
		raw  []byte
	}{
		{1, parts[0]},
		{3, parts[2]},
		{2, []byte("bad-chunk")},
		{2, parts[1]},
	} {
		if _, err := executeUploadChunk(ctx, artSvc, 101, "demo", artifact.UploadTargetStatic, staticTicket.UploadID, uploadChunkInput{
			Action:     "upload_part",
			Part:       item.part,
			DataBase64: base64.StdEncoding.EncodeToString(item.raw),
		}); err != nil {
			t.Fatalf("上传第 %d 片失败: %v", item.part, err)
		}
	}

	compOut, err := executeUploadChunk(ctx, artSvc, 101, "demo", artifact.UploadTargetStatic, staticTicket.UploadID, uploadChunkInput{
		Action:     "complete",
		TotalParts: 3,
		SHA256:     wantZipSHAHex,
	})
	if err != nil {
		t.Fatalf("合并 static 分片失败: %v", err)
	}
	compMap := compOut.(map[string]any)
	if compMap["format"] != "zip" || compMap["sha256"] != wantZipSHAHex {
		t.Fatalf("static 合并回执异常: %+v", compMap)
	}
	loadedZip, relZip, err := artSvc.LoadUploadedArchive(ctx, 101, artifact.UploadTargetStatic, staticTicket.UploadID)
	if err != nil || !bytes.Equal(loadedZip, zipRaw) {
		t.Fatalf("回读合并后 static 归档不匹配: err=%v len=%d/%d", err, len(loadedZip), len(zipRaw))
	}
	artSvc.DeleteUploadedArchive(ctx, relZip)

	// 2. 普通单文件目标（file）：使用 data_text 分片上传并合并
	fileTicket, err := artifact.IssueUploadTicket(101, artifact.UploadTargetFile, 5*time.Minute)
	if err != nil {
		t.Fatalf("签发 file 凭证失败: %v", err)
	}
	if _, err := executeUploadChunk(ctx, artSvc, 101, "demo", artifact.UploadTargetFile, fileTicket.UploadID, uploadChunkInput{
		Action:   "upload_part",
		Part:     1,
		DataText: "part-one-",
	}); err != nil {
		t.Fatalf("上传文本第 1 片失败: %v", err)
	}
	if _, err := executeUploadChunk(ctx, artSvc, 101, "demo", artifact.UploadTargetFile, fileTicket.UploadID, uploadChunkInput{
		Action:   "upload_part",
		Part:     2,
		DataText: "part-two",
	}); err != nil {
		t.Fatalf("上传文本第 2 片失败: %v", err)
	}
	if _, err := executeUploadChunk(ctx, artSvc, 101, "demo", artifact.UploadTargetFile, fileTicket.UploadID, uploadChunkInput{
		Action:     "complete",
		TotalParts: 2,
	}); err != nil {
		t.Fatalf("合并 file 文本分片失败: %v", err)
	}
	loadedFile, relFile, err := artSvc.LoadUploadedArchive(ctx, 101, artifact.UploadTargetFile, fileTicket.UploadID)
	if err != nil || string(loadedFile) != "part-one-part-two" {
		t.Fatalf("回读合并后 file 内容异常: err=%v got=%q", err, string(loadedFile))
	}
	artSvc.DeleteUploadedArchive(ctx, relFile)

	// 3. 参数互斥校验：同时传 data_base64 与 data_text 应报错
	if _, err := executeUploadChunk(ctx, artSvc, 101, "demo", artifact.UploadTargetFile, fileTicket.UploadID, uploadChunkInput{
		Action:     "upload_part",
		Part:       1,
		DataBase64: base64.StdEncoding.EncodeToString([]byte("a")),
		DataText:   "a",
	}); err == nil {
		t.Fatalf("同时传入 data_base64 与 data_text 应返回校验错误")
	}
}
