package pgschema

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	_ "github.com/lib/pq"

	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/datapool"
)

var (
	poolMu        sync.RWMutex
	extDBPools    = make(map[string]*sql.DB) // key 为规范化 admin DSN
	tenantPoolMu  sync.Mutex
	tenantDBPools = make(map[string]*tenantPoolEntry) // key 为低权限租户 DSN
)

const maxCachedTenantPools = 256

type tenantPoolEntry struct {
	db       *sql.DB
	lastUsed time.Time
}

// TenantAdminDSNs 返回配置的租户 PG 管理连接串列表；未配置 FNDECK_PG_TENANT_DSNS 时回落为单库 FNDECK_DB_DSN。
func TenantAdminDSNs() []string {
	if raw := strings.TrimSpace(os.Getenv("FNDECK_PG_TENANT_DSNS")); raw != "" {
		parts := strings.Split(raw, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if t := strings.TrimSpace(p); t != "" {
				out = append(out, t)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if base := strings.TrimSpace(os.Getenv("FNDECK_DB_DSN")); base != "" {
		return []string{base}
	}
	return nil
}

// SelectAdminDSNForApp 按应用 ID 确定性分配目标 PG 实例（支持多 PG 实例水平分散）。
func SelectAdminDSNForApp(appID int64) (string, error) {
	dsns := TenantAdminDSNs()
	if len(dsns) == 0 {
		return "", gerror.New("未配置环境变量 FNDECK_DB_DSN 或 FNDECK_PG_TENANT_DSNS")
	}
	idx := int(appID % int64(len(dsns)))
	if idx < 0 {
		idx = -idx
	}
	return dsns[idx], nil
}

// ResolveExecPoolWithNodeID 优先按应用绑定的 PG 数据节点（支持主从读写分离）解析执行池，
// 未绑定数据池节点时回落到 ResolveExecPool（多实例环境变量池 / 只读从库 / Hub 主库）。
func ResolveExecPoolWithNodeID(ctx context.Context, pgNodeID int64, pgDsnCipher string, readOnly bool) (db *sql.DB, isReadReplica bool, err error) {
	if pgNodeID > 0 {
		if writeDSN, readDSN, ok := datapool.ResolvePGNodeDSNs(ctx, pgNodeID); ok {
			if readOnly && readDSN != "" {
				if repDB, repErr := getOrOpenExtPG(readDSN); repErr == nil {
					return repDB, true, nil
				}
			}
			extDB, openErr := openAdminPoolForDSN(writeDSN)
			if openErr != nil {
				return nil, false, openErr
			}
			return extDB, false, nil
		}
	}
	return ResolveExecPool(pgDsnCipher, readOnly)
}

// ResolveExecPool 解析应用实际所在的 PostgreSQL 共享连接池：
// 1. 若配置了多实例池（FNDECK_PG_TENANT_DSNS），根据应用加密 DSN 的 host/db 定位所属 PG 实例管理连接池；
// 2. 若当前是单库且允许只读分流（readOnly=true）且配置了 FNDECK_PG_READ_REPLICA_DSN，则路由至只读副本连接池；
// 3. 默认直接复用 Hub 主库连接池 g.DB().Master()，不产生额外连接开销。
func ResolveExecPool(pgDsnCipher string, readOnly bool) (db *sql.DB, isReadReplica bool, err error) {
	if targetHostDB := extractHostAndDB(pgDsnCipher); targetHostDB != "" {
		// 优先在多 PG 实例池中匹配目标实例管理连接串
		if raw := strings.TrimSpace(os.Getenv("FNDECK_PG_TENANT_DSNS")); raw != "" {
			for _, adminDSN := range TenantAdminDSNs() {
				if hostAndDBOfDSN(adminDSN) == targetHostDB {
					extDB, openErr := getOrOpenExtPG(adminDSN)
					if openErr != nil {
						return nil, false, openErr
					}
					return extDB, false, nil
				}
			}
		}
	}

	if readOnly {
		if replicaDSN := strings.TrimSpace(os.Getenv("FNDECK_PG_READ_REPLICA_DSN")); replicaDSN != "" {
			repDB, openErr := getOrOpenExtPG(replicaDSN)
			if openErr == nil {
				return repDB, true, nil
			}
		}
	}

	masterDB, err := g.DB().Master()
	if err != nil {
		return nil, false, gerror.Wrap(err, "获取主库 PostgreSQL 共享连接池失败")
	}
	return masterDB, false, nil
}

// ResolveTenantExecPool 以应用专属低权限角色（fnd_app_<ws>_<app>）直接建立隔离连接池，
// 从根源杜绝“管理员连接 + SET LOCAL ROLE”被 PL/pgSQL DO 块或存储函数执行 RESET ROLE 提权至平台主库角色。
// 当 readOnly=true 且存在只读副本配置时，仅替换目标 Host 仍保持低权限租户凭据连接从库。
func ResolveTenantExecPool(ctx context.Context, pgNodeID int64, pgDsnCipher string, readOnly bool) (db *sql.DB, isReadReplica bool, err error) {
	cipher := strings.TrimSpace(pgDsnCipher)
	if cipher == "" {
		return nil, false, gerror.New("应用独立 PostgreSQL 隔离凭据缺失，拒绝在管理员连接上执行租户 SQL")
	}
	tenantDSN, decErr := crypto.DecryptSecret(cipher)
	if decErr != nil {
		return nil, false, gerror.Wrap(decErr, "解密应用独立 PostgreSQL 凭据失败")
	}
	tenantDSN = strings.TrimSpace(tenantDSN)
	if tenantDSN == "" {
		return nil, false, gerror.New("应用独立 PostgreSQL 连接串为空")
	}

	if readOnly {
		var replicaAdminDSN string
		if pgNodeID > 0 {
			if _, readDSN, ok := datapool.ResolvePGNodeDSNs(ctx, pgNodeID); ok && strings.TrimSpace(readDSN) != "" {
				replicaAdminDSN = strings.TrimSpace(readDSN)
			}
		} else {
			replicaAdminDSN = strings.TrimSpace(os.Getenv("FNDECK_PG_READ_REPLICA_DSN"))
		}
		if replicaAdminDSN != "" {
			if replicaTenantDSN, rwErr := rewriteTenantDSNHost(tenantDSN, replicaAdminDSN); rwErr == nil && replicaTenantDSN != "" {
				if repDB, openErr := getOrOpenTenantPG(replicaTenantDSN); openErr == nil {
					return repDB, true, nil
				}
			}
		}
	}

	tDB, openErr := getOrOpenTenantPG(tenantDSN)
	if openErr != nil {
		return nil, false, openErr
	}
	return tDB, false, nil
}

// CloseTenantPool 关闭并移除指定应用加密 DSN 对应的低权限租户连接池（应用删除或迁移时调用）。
func CloseTenantPool(pgDsnCipher string) {
	cipher := strings.TrimSpace(pgDsnCipher)
	if cipher == "" {
		return
	}
	plain, err := crypto.DecryptSecret(cipher)
	if err != nil || strings.TrimSpace(plain) == "" {
		return
	}
	u, parseErr := url.Parse(strings.TrimSpace(plain))
	userName := ""
	if parseErr == nil && u.User != nil {
		userName = u.User.Username()
	}

	tenantPoolMu.Lock()
	var toClose []*sql.DB
	for dsnKey, ent := range tenantDBPools {
		if dsnKey == plain || (userName != "" && strings.Contains(dsnKey, "://"+userName+":")) {
			toClose = append(toClose, ent.db)
			delete(tenantDBPools, dsnKey)
		}
	}
	tenantPoolMu.Unlock()

	for _, db := range toClose {
		_ = db.Close()
	}
}

func getOrOpenTenantPG(tenantDSN string) (*sql.DB, error) {
	now := time.Now()
	tenantPoolMu.Lock()
	if ent, ok := tenantDBPools[tenantDSN]; ok {
		ent.lastUsed = now
		db := ent.db
		tenantPoolMu.Unlock()
		return db, nil
	}

	// 超过缓存上限时淘汰最久未使用的低权限连接池，防止大量休眠应用堆积连接
	var evicted *sql.DB
	if len(tenantDBPools) >= maxCachedTenantPools {
		var oldestKey string
		var oldestTime time.Time
		for k, ent := range tenantDBPools {
			if oldestKey == "" || ent.lastUsed.Before(oldestTime) {
				oldestKey = k
				oldestTime = ent.lastUsed
			}
		}
		if oldestKey != "" {
			evicted = tenantDBPools[oldestKey].db
			delete(tenantDBPools, oldestKey)
		}
	}

	db, err := sql.Open("postgres", tenantDSN)
	if err != nil {
		tenantPoolMu.Unlock()
		if evicted != nil {
			_ = evicted.Close()
		}
		return nil, gerror.Wrap(err, "初始化租户 PostgreSQL 隔离连接池失败")
	}
	db.SetMaxOpenConns(6)
	db.SetMaxIdleConns(1)
	db.SetConnMaxIdleTime(2 * time.Minute)
	db.SetConnMaxLifetime(15 * time.Minute)
	tenantDBPools[tenantDSN] = &tenantPoolEntry{
		db:       db,
		lastUsed: now,
	}
	tenantPoolMu.Unlock()

	if evicted != nil {
		_ = evicted.Close()
	}
	return db, nil
}

// rewriteTenantDSNHost 保留租户低权限账号密码与 search_path，仅切换目标主机到只读副本地址。
func rewriteTenantDSNHost(tenantDSN, replicaAdminDSN string) (string, error) {
	tu, err := url.Parse(strings.TrimSpace(tenantDSN))
	if err != nil || tu.Host == "" {
		return "", gerror.New("租户 DSN 格式不合法")
	}
	ru, err := url.Parse(strings.TrimSpace(replicaAdminDSN))
	if err != nil || ru.Host == "" {
		return "", gerror.New("只读副本 DSN 格式不合法")
	}
	tu.Host = ru.Host
	if sslMode := ru.Query().Get("sslmode"); sslMode != "" {
		q := tu.Query()
		q.Set("sslmode", sslMode)
		tu.RawQuery = q.Encode()
	}
	return tu.String(), nil
}

// openAdminPoolForDSN 获取目标管理 DSN 对应的 *sql.DB（若与主库同源则直接复用 g.DB().Master()）。
func openAdminPoolForDSN(adminDSN string) (*sql.DB, error) {
	baseDSN := strings.TrimSpace(os.Getenv("FNDECK_DB_DSN"))
	if baseDSN != "" && hostAndDBOfDSN(adminDSN) == hostAndDBOfDSN(baseDSN) {
		return g.DB().Master()
	}
	return getOrOpenExtPG(adminDSN)
}

func getOrOpenExtPG(dsn string) (*sql.DB, error) {
	poolMu.RLock()
	if db, ok := extDBPools[dsn]; ok {
		poolMu.RUnlock()
		return db, nil
	}
	poolMu.RUnlock()

	poolMu.Lock()
	defer poolMu.Unlock()
	if db, ok := extDBPools[dsn]; ok {
		return db, nil
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, gerror.Wrap(err, "初始化扩展 PostgreSQL 连接池失败")
	}
	db.SetMaxOpenConns(32)
	db.SetMaxIdleConns(8)
	db.SetConnMaxLifetime(30 * time.Minute)
	extDBPools[dsn] = db
	return db, nil
}

func extractHostAndDB(pgDsnCipher string) string {
	if strings.TrimSpace(pgDsnCipher) == "" {
		return ""
	}
	plain, err := crypto.DecryptSecret(pgDsnCipher)
	if err != nil {
		return ""
	}
	return hostAndDBOfDSN(plain)
}

// RewriteTenantReadDSN 保持应用专属低权限角色凭据不变，仅替换目标 Host 与 sslmode 为只读副本地址，
// 供 Hub 与 Agent 就近数据代理构造隔离的只读连接池。
func RewriteTenantReadDSN(tenantDSN, replicaAdminDSN string) (string, error) {
	return rewriteTenantDSNHost(tenantDSN, replicaAdminDSN)
}

// HostAndDBOfDSN 提取 PostgreSQL 连接串的规范化 host/dbname 标识，用于跨节点池迁移判断是否跨物理实例。
func HostAndDBOfDSN(dsn string) string {
	return hostAndDBOfDSN(dsn)
}

func hostAndDBOfDSN(dsn string) string {
	u, err := url.Parse(strings.TrimSpace(dsn))
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Host) + "/" + strings.Trim(u.Path, "/")
}
