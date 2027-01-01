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

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPut, "/data/v1/files"},
		{http.MethodGet, "/data/v1/files/download"},
		{http.MethodPost, "/data/v1/files/multipart"},
		{http.MethodPut, "/data/v1/files/multipart"},
		{http.MethodDelete, "/data/v1/files/multipart"},
		{http.MethodPost, "/data/v1/files/multipart/complete"},
		{http.MethodPost, "/data/v1/files/presign"},
	} {
		if !isStorageFileTransferPath(tc.method, tc.path) {
			t.Fatalf("应识别云存储传输/分片路径 %s %s 以免误计数据库写操作/WU", tc.method, tc.path)
		}
	}
	if _, needCheck := storageTransferCheckKind(http.MethodDelete, "/data/v1/files/multipart"); needCheck {
		t.Fatalf("取消分片清理不应受上传配额拦截")
	}
	if !isDataReadRequest(http.MethodPost, "/data/v1/files/sign", nil) {
		t.Fatalf("/data/v1/files/sign 签发下载链接应归为只读操作")
	}
	if isStorageFileTransferPath(http.MethodGet, "/data/v1/files") {
		t.Fatalf("文件列表接口不应跳过数据读写统计")
	}
}
