package artifact

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
)

const (
	// BackendLocal 表示代码包存储在 Hub 本地挂载卷（默认单机模式）。
	BackendLocal = "local"
	// BackendS3 表示代码包存储在 S3 兼容对象存储（MinIO / RustFS / R2 / OSS，支持多副本 Hub 共享）。
	BackendS3 = "s3"
)

// Store 抽象代码包、应用云存储与静态站点对象的统一存储后端，解耦本地目录与对象存储。
type Store interface {
	Backend() string
	Put(ctx context.Context, relPath string, data []byte) error
	Get(ctx context.Context, relPath string) ([]byte, error)
	Delete(ctx context.Context, relPath string) error
}

type localStore struct {
	baseDir string
}

func newLocalStore(baseDir string) Store {
	return &localStore{baseDir: baseDir}
}

func (l *localStore) Backend() string {
	return BackendLocal
}

func (l *localStore) Put(_ context.Context, relPath string, data []byte) error {
	fullPath := filepath.Join(l.baseDir, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		return gerror.Wrap(err, "创建代码包存储目录失败")
	}
	if err := os.WriteFile(fullPath, data, 0o644); err != nil {
		return gerror.Wrap(err, "写入代码包文件失败")
	}
	return nil
}

func (l *localStore) Get(_ context.Context, relPath string) ([]byte, error) {
	fullPath := filepath.Join(l.baseDir, filepath.FromSlash(relPath))
	data, err := os.ReadFile(fullPath)
	if err != nil {
		return nil, gerror.Wrap(err, "读取代码包文件失败")
	}
	return data, nil
}

func (l *localStore) Delete(_ context.Context, relPath string) error {
	fullPath := filepath.Join(l.baseDir, filepath.FromSlash(relPath))
	if err := os.Remove(fullPath); err != nil && !os.IsNotExist(err) {
		return gerror.Wrap(err, "删除本地存储文件失败")
	}
	// 顺手清理变空的父级版本目录，避免历史版本清理后留下大量空文件夹（绝不删除 baseDir 本身）
	baseClean := filepath.Clean(l.baseDir)
	for dir := filepath.Dir(fullPath); dir != baseClean && dir != "." && dir != string(filepath.Separator); dir = filepath.Dir(dir) {
		if !strings.HasPrefix(dir, baseClean+string(filepath.Separator)) {
			break
		}
		if err := os.Remove(dir); err != nil {
			break
		}
	}
	return nil
}

var (
	defaultStoreMu sync.RWMutex
	defaultStore   Store
)

// DefaultStore 按环境变量返回代码包存储后端：
// 配置完整 FNDECK_S3_* 时使用 S3/MinIO 共享对象存储，否则回落至本地 FNDECK_ARTIFACT_DIR。
func DefaultStore() Store {
	defaultStoreMu.RLock()
	if defaultStore != nil {
		st := defaultStore
		defaultStoreMu.RUnlock()
		return st
	}
	defaultStoreMu.RUnlock()

	defaultStoreMu.Lock()
	defer defaultStoreMu.Unlock()
	if defaultStore != nil {
		return defaultStore
	}

	if s3Store, ok, err := newS3StoreFromEnv(); err != nil {
		g.Log().Warningf(context.Background(), "初始化 S3 代码包存储失败（%v），已降级为本地目录存储", err)
	} else if ok {
		g.Log().Infof(context.Background(), "fndeck 代码包存储已启用 S3 兼容对象存储后端")
		defaultStore = s3Store
		return defaultStore
	}

	dir := strings.TrimSpace(os.Getenv("FNDECK_ARTIFACT_DIR"))
	if dir == "" {
		dir = filepath.Join("data", "artifacts")
	}
	defaultStore = newLocalStore(dir)
	return defaultStore
}

// ApplyDynamicS3Config 支持系统管理后台热切换代码包存储后端（启用 S3 或切回本地目录），无需重启 Hub。
func ApplyDynamicS3Config(cfg S3Config) error {
	defaultStoreMu.Lock()
	defer defaultStoreMu.Unlock()
	if !cfg.Enabled {
		dir := strings.TrimSpace(os.Getenv("FNDECK_ARTIFACT_DIR"))
		if dir == "" {
			dir = filepath.Join("data", "artifacts")
		}
		defaultStore = newLocalStore(dir)
		return nil
	}
	st, err := NewS3StoreFromConfig(cfg)
	if err != nil {
		return err
	}
	defaultStore = st
	return nil
}

// ResetDefaultStore 重置全局存储单例（供单元测试切换环境变量时调用）。
func ResetDefaultStore() {
	defaultStoreMu.Lock()
	defaultStore = nil
	defaultStoreMu.Unlock()
}
