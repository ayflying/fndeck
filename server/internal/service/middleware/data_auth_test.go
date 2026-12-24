package middleware

import (
	"net/http"
	"strings"
	"testing"
)

func TestDescribeDataOperationSanitizesSQLParams(t *testing.T) {
	body := []byte(`{"sql":"SELECT  id, name\nFROM users WHERE token = $1","params":["super-secret-token"]}`)
	op, target := describeDataOperation(http.MethodPost, "/data/v1/sql", body, true)
	if op != "sql_read" {
		t.Fatalf("期望 sql_read，实际 %q", op)
	}
	if strings.Contains(target, "super-secret-token") {
		t.Fatalf("SQL 摘要绝不能包含参数值: %q", target)
	}
	if target != "SELECT id, name FROM users WHERE token = $1" {
		t.Fatalf("SQL 摘要不符合预期: %q", target)
	}

	op, target = describeDataOperation(http.MethodPut, "/data/v1/kv/user:profile", nil, false)
	if op != "kv_write" || target != "kv:user:profile" {
		t.Fatalf("KV 写摘要异常: op=%q target=%q", op, target)
	}

	op, target = describeDataOperation(http.MethodGet, "/data/v1/collections/scores/items", nil, true)
	if op != "collection_read" || target != "col:scores" {
		t.Fatalf("集合读摘要异常: op=%q target=%q", op, target)
	}

	if !isStorageFileTransferPath(http.MethodPut, "/data/v1/files") || !isStorageFileTransferPath(http.MethodGet, "/data/v1/files/download") {
		t.Fatalf("应识别 /data/v1/files 的上传与下载路径以防重复上报")
	}
	if isStorageFileTransferPath(http.MethodGet, "/data/v1/files") {
		t.Fatalf("文件列表接口不应跳过数据读写统计")
	}
}
