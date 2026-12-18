package artifact

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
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
