package artifact

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestS3StoreAutoCreateBucketAndPutGet(t *testing.T) {
	var (
		bucketCreated bool
		objects       = make(map[string][]byte)
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=testkey/") || r.Header.Get("X-Amz-Date") == "" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("missing sigv4"))
			return
		}
		if r.Method == http.MethodPut && r.URL.Path == "/my-bucket" {
			bucketCreated = true
			w.WriteHeader(http.StatusOK)
			return
		}
		if !bucketCreated {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("<Error><Code>NoSuchBucket</Code></Error>"))
			return
		}
		switch r.Method {
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			objects[r.URL.Path] = body
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			data, ok := objects[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	t.Setenv("FNDECK_S3_ENDPOINT", srv.URL)
	t.Setenv("FNDECK_S3_BUCKET", "my-bucket")
	t.Setenv("FNDECK_S3_ACCESS_KEY", "testkey")
	t.Setenv("FNDECK_S3_SECRET_KEY", "testsecret")
	ResetDefaultStore()
	defer ResetDefaultStore()

	st := DefaultStore()
	if st.Backend() != BackendS3 {
		t.Fatalf("期望后端为 s3，实际为 %q", st.Backend())
	}

	payload := []byte("hello-s3-tar-gz")
	if err := st.Put(context.Background(), "app-7/v1-abcdef.tar.gz", payload); err != nil {
		t.Fatalf("S3 Put 失败: %v", err)
	}
	if !bucketCreated {
		t.Fatalf("期望触发自动创建 Bucket")
	}
	got, err := st.Get(context.Background(), "app-7/v1-abcdef.tar.gz")
	if err != nil || string(got) != string(payload) {
		t.Fatalf("S3 Get 结果异常: got=%q err=%v", string(got), err)
	}
}

func TestS3NativeMultipartUploadAndDirectAssemble(t *testing.T) {
	var (
		partsStore = make(map[string][]byte)
		finalObjs  = make(map[string][]byte)
		abortedID  string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=testkey/") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		q := r.URL.Query()
		switch {
		case r.Method == http.MethodPost && q.Has("uploads"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`<InitiateMultipartUploadResult><UploadId>s3-uid-999</UploadId></InitiateMultipartUploadResult>`))
		case r.Method == http.MethodPut && q.Get("uploadId") == "s3-uid-999" && q.Get("partNumber") != "":
			body, _ := io.ReadAll(r.Body)
			partsStore[q.Get("partNumber")] = body
			w.Header().Set("ETag", `"etag-p`+q.Get("partNumber")+`"`)
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && q.Get("uploadId") == "s3-uid-999":
			xmlBody, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(xmlBody), `<PartNumber>1</PartNumber>`) || !strings.Contains(string(xmlBody), `<PartNumber>2</PartNumber>`) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			merged := append(append([]byte{}, partsStore["1"]...), partsStore["2"]...)
			finalObjs[r.URL.Path] = merged
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`<CompleteMultipartUploadResult><ETag>"final-etag"</ETag></CompleteMultipartUploadResult>`))
		case r.Method == http.MethodDelete && q.Get("uploadId") != "":
			abortedID = q.Get("uploadId")
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			finalObjs[r.URL.Path] = body
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodHead:
			data, ok := finalObjs[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet:
			data, ok := finalObjs[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		case r.Method == http.MethodDelete:
			delete(finalObjs, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	t.Setenv("FNDECK_S3_ENDPOINT", srv.URL)
	t.Setenv("FNDECK_S3_BUCKET", "my-bucket")
	t.Setenv("FNDECK_S3_ACCESS_KEY", "testkey")
	t.Setenv("FNDECK_S3_SECRET_KEY", "testsecret")
	t.Setenv("FNDECK_MASTER_KEY", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	t.Setenv("FNDECK_JWT_SECRET", "s3-multipart-jwt-secret")
	ResetDefaultStore()
	defer ResetDefaultStore()

	ctx := context.Background()
	if !SupportsS3NativeMultipart() {
		t.Fatal("S3 后端必须声明支持原生 Multipart")
	}

	// 1. S3 原生零拷贝 Multipart 全流程
	tk, err := InitS3NativeMultipart(ctx, 18, "videos/demo.mp4", "files/app_18/videos/demo.mp4", "video/mp4", true, 0)
	if err != nil || !IsS3NativeUploadID(tk.UploadID) {
		t.Fatalf("初始化 S3 原生分片失败: tk=%+v err=%v", tk, err)
	}
	r1, err := UploadS3NativePart(ctx, 18, tk.UploadID, 1, []byte("hello-"))
	if err != nil || r1.ETag != `"etag-p1"` {
		t.Fatalf("上传 S3 分片 1 失败: r1=%+v err=%v", r1, err)
	}
	r2, err := UploadS3NativePart(ctx, 18, tk.UploadID, 2, []byte("s3-native"))
	if err != nil || r2.ETag != `"etag-p2"` {
		t.Fatalf("上传 S3 分片 2 失败: r2=%+v err=%v", r2, err)
	}
	destKey, err := CompleteS3NativeMultipart(ctx, 18, tk.UploadID, []S3CompletedPart{
		{PartNumber: 2, ETag: r2.ETag},
		{PartNumber: 1, ETag: r1.ETag},
	})
	if err != nil || destKey != "files/app_18/videos/demo.mp4" {
		t.Fatalf("完成 S3 原生合并失败: key=%q err=%v", destKey, err)
	}
	got, err := DefaultStore().Get(ctx, destKey)
	if err != nil || string(got) != "hello-s3-native" {
		t.Fatalf("校验 S3 合并结果异常: got=%q err=%v", string(got), err)
	}
	if statSz, statErr := StatObjectSize(ctx, destKey); statErr != nil || statSz != int64(len("hello-s3-native")) {
		t.Fatalf("S3 HeadObject Stat 校验异常: sz=%d err=%v", statSz, statErr)
	}

	// 2. Abort 清理验证
	if err := AbortS3NativeMultipart(ctx, 18, tk.UploadID); err != nil || abortedID != "s3-uid-999" {
		t.Fatalf("Abort S3 原生分片失败: abortedID=%q err=%v", abortedID, err)
	}

	// 3. 小分片并发直写目标键（无 tmp 中转二次写读）
	artSvc := New()
	smallTk, err := IssueUploadTicket(18, UploadTargetFile, 0)
	if err != nil {
		t.Fatalf("签发普通分片凭证失败: %v", err)
	}
	if _, err := artSvc.SaveUploadPart(ctx, 18, UploadTargetFile, smallTk.UploadID, 1, []byte("chunk-a-")); err != nil {
		t.Fatalf("保存小分片 1 失败: %v", err)
	}
	if _, err := artSvc.SaveUploadPart(ctx, 18, UploadTargetFile, smallTk.UploadID, 2, []byte("chunk-b")); err != nil {
		t.Fatalf("保存小分片 2 失败: %v", err)
	}
	sz, sumHex, err := artSvc.AssembleFileUploadDirect(ctx, 18, smallTk.UploadID, 2, "", "files/app_18/direct.bin", 10<<20)
	if err != nil || sz != 15 || sumHex == "" {
		t.Fatalf("并发直写目标键失败: sz=%d sha=%q err=%v", sz, sumHex, err)
	}
	gotDirect, err := DefaultStore().Get(ctx, "files/app_18/direct.bin")
	if err != nil || string(gotDirect) != "chunk-a-chunk-b" {
		t.Fatalf("并发直写回读内容不符: got=%q err=%v", string(gotDirect), err)
	}

	// 4. 本地流式 Range 读取校验（206 Partial Content）
	localSt := newLocalStore(t.TempDir())
	if err := localSt.Put(ctx, "files/app_1/video.bin", []byte("0123456789abcdef")); err != nil {
		t.Fatalf("写入本地测试对象失败: %v", err)
	}
	stream, err := localSt.(StreamReadStore).OpenStream(ctx, "files/app_1/video.bin", "bytes=4-9")
	if err != nil {
		t.Fatalf("本地流式 Range 读取失败: %v", err)
	}
	defer stream.Body.Close()
	chunk, _ := io.ReadAll(stream.Body)
	if stream.StatusCode != http.StatusPartialContent || string(chunk) != "456789" || stream.ContentRange != "bytes 4-9/16" {
		t.Fatalf("本地流式 Range 响应异常: status=%d range=%q body=%q", stream.StatusCode, stream.ContentRange, string(chunk))
	}
	if lsz, lerr := localSt.(StatStore).Stat(ctx, "files/app_1/video.bin"); lerr != nil || lsz != 16 {
		t.Fatalf("本地 Stat 校验异常: sz=%d err=%v", lsz, lerr)
	}

	// 5. 分片累计预算追踪与幂等重传防超传校验
	uid := "upl_budget_test_001"
	ClearUploadPartTracker(ctx, uid)
	if _, err := CheckUploadPartBudget(ctx, uid, 1, 60, 100); err != nil {
		t.Fatalf("分片 1（60/100）应放行，实际报错: %v", err)
	}
	RecordUploadPartSize(ctx, uid, 1, 60)
	// 同分片号重传 70 字节（替换而非累加）仍 <= 100，应放行
	if _, err := CheckUploadPartBudget(ctx, uid, 1, 70, 100); err != nil {
		t.Fatalf("分片 1 幂等重传（70/100）应放行，实际报错: %v", err)
	}
	RecordUploadPartSize(ctx, uid, 1, 70)
	// 分片 2 传 40 字节将达到 110 > 100，必须立即拦截
	if _, err := CheckUploadPartBudget(ctx, uid, 2, 40, 100); err == nil {
		t.Fatal("分片累计体积 110 > 100 必须拦截")
	}
	ClearUploadPartTracker(ctx, uid)
	if _, err := CheckUploadPartBudget(ctx, uid, 2, 40, 100); err != nil {
		t.Fatalf("清理追踪后分片 2 应放行，实际报错: %v", err)
	}
}
