package appdata

import (
	"context"
	"encoding/json"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/os/gtime"

	v1 "github.com/ayflying/fndeck/server/api/data/v1"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
)

// pgKVStore 是未配置 Redis 时的 PostgreSQL app_kv 表降级实现。
type pgKVStore struct{}

func newPGKVStore() KVStore {
	return &pgKVStore{}
}

func (p *pgKVStore) Backend() string {
	return KVBackendPostgres
}

func (p *pgKVStore) Get(ctx context.Context, appID int64, key string) (*v1.KVItem, error) {
	var rec *entity.AppKv
	err := dao.AppKv.Ctx(ctx).
		Where(do.AppKv{AppId: appID, KvKey: key}).
		Scan(&rec)
	if err != nil {
		return nil, gerror.Wrap(err, "读取 KV 失败")
	}
	if rec == nil || isExpired(rec.ExpiresAt) {
		return nil, gerror.NewCode(gcode.CodeNotFound, "指定的键不存在或已过期")
	}
	item := toKVItem(rec)
	return &item, nil
}

func (p *pgKVStore) Put(ctx context.Context, appID int64, key string, val json.RawMessage, ttlSec int) (*v1.KVItem, error) {
	if err := validateKVPayload(val); err != nil {
		return nil, err
	}
	var expiresAt *gtime.Time
	if ttlSec > 0 {
		expiresAt = gtime.NewFromTime(time.Now().Add(time.Duration(ttlSec) * time.Second))
	}

	var existing *entity.AppKv
	err := dao.AppKv.Ctx(ctx).
		Where(do.AppKv{AppId: appID, KvKey: key}).
		Scan(&existing)
	if err != nil {
		return nil, gerror.Wrap(err, "查询 KV 记录失败")
	}

	if existing == nil {
		cols := dao.AppKv.Columns()
		cnt, cntErr := dao.AppKv.Ctx(ctx).
			Where(do.AppKv{AppId: appID}).
			Wheref("(%s IS NULL OR %s > NOW())", cols.ExpiresAt, cols.ExpiresAt).
			Count()
		if cntErr == nil && cnt >= kvMaxKeysPerApp() {
			return nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "应用 KV 键数已达上限（最大 %d 个）", kvMaxKeysPerApp())
		}
		_, err = dao.AppKv.Ctx(ctx).Data(do.AppKv{
			AppId:     appID,
			KvKey:     key,
			KvValue:   string(val),
			ExpiresAt: expiresAt,
		}).Insert()
	} else {
		_, err = dao.AppKv.Ctx(ctx).
			Where(do.AppKv{AppId: appID, KvKey: key}).
			Data(do.AppKv{
				KvValue:   string(val),
				ExpiresAt: expiresAt,
			}).Update()
	}
	if err != nil {
		return nil, gerror.Wrap(err, "保存 KV 失败")
	}
	return p.Get(ctx, appID, key)
}

func (p *pgKVStore) Delete(ctx context.Context, appID int64, key string) error {
	_, err := dao.AppKv.Ctx(ctx).
		Where(do.AppKv{AppId: appID, KvKey: key}).
		Delete()
	if err != nil {
		return gerror.Wrap(err, "删除 KV 失败")
	}
	return nil
}

func (p *pgKVStore) List(ctx context.Context, appID int64, prefix string, limit int) ([]v1.KVItem, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	cols := dao.AppKv.Columns()
	m := dao.AppKv.Ctx(ctx).Where(do.AppKv{AppId: appID})
	if prefix != "" {
		m = m.WhereLike(cols.KvKey, prefix+"%")
	}
	m = m.Wheref("(%s IS NULL OR %s > NOW())", cols.ExpiresAt, cols.ExpiresAt).
		OrderAsc(cols.KvKey).
		Limit(limit)

	var recs []*entity.AppKv
	if err := m.Scan(&recs); err != nil {
		return nil, gerror.Wrap(err, "列举 KV 失败")
	}
	items := make([]v1.KVItem, 0, len(recs))
	for _, r := range recs {
		items = append(items, toKVItem(r))
	}
	return items, nil
}

func (p *pgKVStore) PurgeApp(ctx context.Context, appID int64) error {
	_, err := dao.AppKv.Ctx(ctx).Where(do.AppKv{AppId: appID}).Delete()
	if err != nil {
		return gerror.Wrap(err, "清理应用 KV 失败")
	}
	return nil
}
