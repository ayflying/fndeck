package agentdata

import (
	"database/sql"
	"strings"
	"sync"
	"time"

	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

// poolManager 负责在 Agent 本地按 DSN 复用 PostgreSQL 低权限租户连接池与 Redis 客户端，
// 并在快照更新时回收不再使用的过期连接池，避免连接泄漏或连接数膨胀。
type poolManager struct {
	mu      sync.Mutex
	pgPools map[string]*sql.DB
	rdPools map[string]redis.UniversalClient
}

func newPoolManager() *poolManager {
	return &poolManager{
		pgPools: make(map[string]*sql.DB),
		rdPools: make(map[string]redis.UniversalClient),
	}
}

func (p *poolManager) getPG(dsn string) (*sql.DB, error) {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return nil, nil
	}
	p.mu.Lock()
	if db, ok := p.pgPools[dsn]; ok && db != nil {
		p.mu.Unlock()
		return db, nil
	}
	p.mu.Unlock()

	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	// 单应用低权限角色在 PG 侧受 CONNECTION LIMIT 10 限制，本地连接池严格控制上限防止占满
	db.SetMaxOpenConns(6)
	db.SetMaxIdleConns(2)
	db.SetConnMaxIdleTime(3 * time.Minute)
	db.SetConnMaxLifetime(30 * time.Minute)

	p.mu.Lock()
	defer p.mu.Unlock()
	if existing, ok := p.pgPools[dsn]; ok && existing != nil {
		_ = db.Close()
		return existing, nil
	}
	p.pgPools[dsn] = db
	return db, nil
}

func redisPoolKey(dsn, master string) string {
	return strings.TrimSpace(dsn) + "|" + strings.TrimSpace(master)
}

func (p *poolManager) getRedis(dsn, master string) (redis.UniversalClient, error) {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return nil, nil
	}
	key := redisPoolKey(dsn, master)
	p.mu.Lock()
	if rc, ok := p.rdPools[key]; ok && rc != nil {
		p.mu.Unlock()
		return rc, nil
	}
	p.mu.Unlock()

	opts, err := redisclient.ParseUniversalOptions(dsn, master)
	if err != nil {
		return nil, err
	}
	client := redis.NewUniversalClient(opts)

	p.mu.Lock()
	defer p.mu.Unlock()
	if existing, ok := p.rdPools[key]; ok && existing != nil {
		_ = client.Close()
		return existing, nil
	}
	p.rdPools[key] = client
	return client, nil
}

// retain 仅保留当前快照仍在使用的 PG / Redis 连接池，其余旧连接池立即关闭释放。
func (p *poolManager) retain(activePG map[string]struct{}, activeRedis map[string]struct{}) {
	p.mu.Lock()
	var stalePG []*sql.DB
	for k, db := range p.pgPools {
		if _, keep := activePG[k]; !keep {
			stalePG = append(stalePG, db)
			delete(p.pgPools, k)
		}
	}
	var staleRD []redis.UniversalClient
	for k, rc := range p.rdPools {
		if _, keep := activeRedis[k]; !keep {
			staleRD = append(staleRD, rc)
			delete(p.rdPools, k)
		}
	}
	p.mu.Unlock()

	for _, db := range stalePG {
		_ = db.Close()
	}
	for _, rc := range staleRD {
		_ = rc.Close()
	}
}

func (p *poolManager) closeAll() {
	p.retain(nil, nil)
}
