package appdata

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"

	v1 "github.com/ayflying/fndeck/server/api/data/v1"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
)

// pgKVStore 是未配置 Redis 时的 PostgreSQL app_kv 表降级实现。
// 与 Redis 后端保持一致的容量上限（按字节）、NX 租约锁、乐观锁 CAS、字段级原子合并与原子增减语义。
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
	return p.PutWithOpts(ctx, appID, key, val, KVPutOptions{TTLSeconds: ttlSec})
}

func (p *pgKVStore) checkPGAppBytesQuota(ctx context.Context, appID int64, deltaBytes int64) error {
	maxBytes := kvMaxBytesPerApp()
	if maxBytes <= 0 || deltaBytes <= 0 {
		return nil
	}
	var row struct {
		Total int64 `json:"total"`
	}
	err := g.DB().Ctx(ctx).Raw(
		"SELECT COALESCE(SUM(OCTET_LENGTH(kv_value::text)), 0) AS total FROM app_kv WHERE app_id = $1 AND (expires_at IS NULL OR expires_at > NOW())",
		appID,
	).Scan(&row)
	if err == nil && row.Total+deltaBytes > maxBytes {
		return gerror.NewCodef(gcode.CodeBusinessValidationFailed, "应用 KV 总容量已达上限（最大 %s）", formatBytesHuman(maxBytes))
	}
	return nil
}

func (p *pgKVStore) PutWithOpts(ctx context.Context, appID int64, key string, val json.RawMessage, opts KVPutOptions) (*v1.KVItem, error) {
	if err := validateKVPayload(val); err != nil {
		return nil, err
	}
	var expiresAt *gtime.Time
	if opts.TTLSeconds > 0 {
		expiresAt = gtime.NewFromTime(time.Now().Add(time.Duration(opts.TTLSeconds) * time.Second))
	}

	var resultItem *v1.KVItem
	txErr := dao.AppKv.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		// 使用行级锁或原子插入确保并发 NX / CAS 严格串行一致
		var existing *entity.AppKv
		err := tx.Model(dao.AppKv.Table()).Ctx(ctx).
			Where(do.AppKv{AppId: appID, KvKey: key}).
			LockUpdate().
			Scan(&existing)
		if err != nil {
			return gerror.Wrap(err, "查询 KV 记录失败")
		}

		alive := existing != nil && !isExpired(existing.ExpiresAt)
		if opts.Nx && alive {
			return gerror.NewCodef(CodeKVConflict, "键 %q 已存在，NX 写入冲突", key)
		}
		if opts.ExpectedVersion > 0 {
			if !alive || existing.Version != opts.ExpectedVersion {
				curVer := int64(0)
				if alive {
					curVer = existing.Version
				}
				return gerror.NewCodef(CodeKVConflict, "乐观锁版本冲突（期望 version=%d，当前 version=%d）", opts.ExpectedVersion, curVer)
			}
		}

		oldLen := int64(0)
		if alive {
			oldLen = int64(len(existing.KvValue))
		}
		if err := p.checkPGAppBytesQuota(ctx, appID, int64(len(val))-oldLen); err != nil {
			return err
		}

		if existing == nil {
			// 并发首次插入同一键时通过 ON CONFLICT 防竞态
			if opts.Nx {
				res, insErr := tx.Exec(
					`INSERT INTO app_kv (app_id, kv_key, kv_value, version, expires_at, created_at, updated_at)
					 VALUES ($1, $2, $3::jsonb, 1, $4, NOW(), NOW())
					 ON CONFLICT (app_id, kv_key) DO NOTHING`,
					appID, key, string(val), timePtrOrNil(expiresAt),
				)
				if insErr != nil {
					return gerror.Wrap(insErr, "写入 KV 失败")
				}
				if aff, _ := res.RowsAffected(); aff == 0 {
					return gerror.NewCodef(CodeKVConflict, "键 %q 已存在，NX 写入冲突", key)
				}
			} else {
				_, err = tx.Model(dao.AppKv.Table()).Ctx(ctx).Data(do.AppKv{
					AppId:     appID,
					KvKey:     key,
					KvValue:   string(val),
					Version:   1,
					ExpiresAt: expiresAt,
				}).Insert()
				if err != nil {
					return gerror.Wrap(err, "保存 KV 失败")
				}
			}
		} else {
			nextVer := existing.Version + 1
			if !alive {
				nextVer = 1
			}
			_, err = tx.Model(dao.AppKv.Table()).Ctx(ctx).
				Where(do.AppKv{AppId: appID, KvKey: key}).
				Data(do.AppKv{
					KvValue:   string(val),
					Version:   nextVer,
					ExpiresAt: expiresAt,
				}).Update()
			if err != nil {
				return gerror.Wrap(err, "更新 KV 失败")
			}
		}

		var saved *entity.AppKv
		if err = tx.Model(dao.AppKv.Table()).Ctx(ctx).Where(do.AppKv{AppId: appID, KvKey: key}).Scan(&saved); err != nil || saved == nil {
			return gerror.Wrap(err, "回读 KV 记录失败")
		}
		item := toKVItem(saved)
		resultItem = &item
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}
	return resultItem, nil
}

func (p *pgKVStore) Patch(ctx context.Context, appID int64, key string, opts KVPatchOptions) (*v1.KVItem, error) {
	if len(opts.Fields) == 0 && len(opts.RemoveFields) == 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "fields 与 remove_fields 不能同时为空")
	}

	var resultItem *v1.KVItem
	txErr := dao.AppKv.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		var existing *entity.AppKv
		err := tx.Model(dao.AppKv.Table()).Ctx(ctx).
			Where(do.AppKv{AppId: appID, KvKey: key}).
			LockUpdate().
			Scan(&existing)
		if err != nil {
			return gerror.Wrap(err, "查询 KV 记录失败")
		}

		alive := existing != nil && !isExpired(existing.ExpiresAt)
		if opts.ExpectedVersion > 0 {
			if !alive || existing.Version != opts.ExpectedVersion {
				curVer := int64(0)
				if alive {
					curVer = existing.Version
				}
				return gerror.NewCodef(CodeKVConflict, "乐观锁版本冲突（期望 version=%d，当前 version=%d）", opts.ExpectedVersion, curVer)
			}
		}

		obj := make(map[string]any)
		oldLen := int64(0)
		var nextExpires *gtime.Time
		if alive {
			oldLen = int64(len(existing.KvValue))
			nextExpires = existing.ExpiresAt
			if err := json.Unmarshal([]byte(existing.KvValue), &obj); err != nil {
				return gerror.NewCode(gcode.CodeBusinessValidationFailed, "当前键值不是 JSON 对象，无法执行字段级合并")
			}
		}
		for k, v := range opts.Fields {
			obj[k] = v
		}
		for _, rk := range opts.RemoveFields {
			delete(obj, rk)
		}
		mergedBytes, err := json.Marshal(obj)
		if err != nil {
			return gerror.Wrap(err, "序列化合并后 JSON 失败")
		}
		if err := validateKVPayload(mergedBytes); err != nil {
			return err
		}
		if err := p.checkPGAppBytesQuota(ctx, appID, int64(len(mergedBytes))-oldLen); err != nil {
			return err
		}
		if opts.TTLSeconds > 0 {
			nextExpires = gtime.NewFromTime(time.Now().Add(time.Duration(opts.TTLSeconds) * time.Second))
		}

		if existing == nil {
			_, err = tx.Model(dao.AppKv.Table()).Ctx(ctx).Data(do.AppKv{
				AppId:     appID,
				KvKey:     key,
				KvValue:   string(mergedBytes),
				Version:   1,
				ExpiresAt: nextExpires,
			}).Insert()
		} else {
			nextVer := existing.Version + 1
			if !alive {
				nextVer = 1
			}
			_, err = tx.Model(dao.AppKv.Table()).Ctx(ctx).
				Where(do.AppKv{AppId: appID, KvKey: key}).
				Data(do.AppKv{
					KvValue:   string(mergedBytes),
					Version:   nextVer,
					ExpiresAt: nextExpires,
				}).Update()
		}
		if err != nil {
			return gerror.Wrap(err, "原子合并 KV 字段失败")
		}
		var saved *entity.AppKv
		if err = tx.Model(dao.AppKv.Table()).Ctx(ctx).Where(do.AppKv{AppId: appID, KvKey: key}).Scan(&saved); err != nil || saved == nil {
			return gerror.Wrap(err, "回读 KV 记录失败")
		}
		item := toKVItem(saved)
		resultItem = &item
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}
	return resultItem, nil
}

func (p *pgKVStore) Incr(ctx context.Context, appID int64, key string, opts KVIncrOptions) (*v1.KVItem, int64, error) {
	delta := opts.Delta
	if delta == 0 {
		delta = 1
	}

	var (
		resultItem *v1.KVItem
		resultVal  int64
	)
	txErr := dao.AppKv.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		var existing *entity.AppKv
		err := tx.Model(dao.AppKv.Table()).Ctx(ctx).
			Where(do.AppKv{AppId: appID, KvKey: key}).
			LockUpdate().
			Scan(&existing)
		if err != nil {
			return gerror.Wrap(err, "查询 KV 计数器失败")
		}

		alive := existing != nil && !isExpired(existing.ExpiresAt)
		var curVal int64
		var oldLen int64
		var nextExpires *gtime.Time
		if alive {
			oldLen = int64(len(existing.KvValue))
			nextExpires = existing.ExpiresAt
			raw := strings.TrimSpace(existing.KvValue)
			n, pErr := strconv.ParseInt(raw, 10, 64)
			if pErr != nil {
				return gerror.NewCode(gcode.CodeBusinessValidationFailed, "当前键值不是数字类型，无法执行原子增减")
			}
			curVal = n
		}
		nextVal := curVal + delta
		valStr := strconv.FormatInt(nextVal, 10)
		if err := p.checkPGAppBytesQuota(ctx, appID, int64(len(valStr))-oldLen); err != nil {
			return err
		}
		if opts.TTLSeconds > 0 {
			nextExpires = gtime.NewFromTime(time.Now().Add(time.Duration(opts.TTLSeconds) * time.Second))
		}

		if existing == nil {
			_, err = tx.Model(dao.AppKv.Table()).Ctx(ctx).Data(do.AppKv{
				AppId:     appID,
				KvKey:     key,
				KvValue:   valStr,
				Version:   1,
				ExpiresAt: nextExpires,
			}).Insert()
		} else {
			nextVer := existing.Version + 1
			if !alive {
				nextVer = 1
			}
			_, err = tx.Model(dao.AppKv.Table()).Ctx(ctx).
				Where(do.AppKv{AppId: appID, KvKey: key}).
				Data(do.AppKv{
					KvValue:   valStr,
					Version:   nextVer,
					ExpiresAt: nextExpires,
				}).Update()
		}
		if err != nil {
			return gerror.Wrap(err, "保存 KV 计数器失败")
		}
		var saved *entity.AppKv
		if err = tx.Model(dao.AppKv.Table()).Ctx(ctx).Where(do.AppKv{AppId: appID, KvKey: key}).Scan(&saved); err != nil || saved == nil {
			return gerror.Wrap(err, "回读 KV 计数器失败")
		}
		item := toKVItem(saved)
		resultItem = &item
		resultVal = nextVal
		return nil
	})
	if txErr != nil {
		return nil, 0, txErr
	}
	return resultItem, resultVal, nil
}

func (p *pgKVStore) Delete(ctx context.Context, appID int64, key string) error {
	_, err := p.DeleteWithOpts(ctx, appID, key, KVDeleteOptions{})
	return err
}

func (p *pgKVStore) DeleteWithOpts(ctx context.Context, appID int64, key string, opts KVDeleteOptions) (bool, error) {
	if opts.ExpectedVersion > 0 {
		res, err := dao.AppKv.Ctx(ctx).
			Where(do.AppKv{AppId: appID, KvKey: key, Version: opts.ExpectedVersion}).
			Wheref("(%s IS NULL OR %s > NOW())", dao.AppKv.Columns().ExpiresAt, dao.AppKv.Columns().ExpiresAt).
			Delete()
		if err != nil {
			return false, gerror.Wrap(err, "删除 KV 失败")
		}
		if aff, _ := res.RowsAffected(); aff == 0 {
			return false, gerror.NewCodef(CodeKVConflict, "安全解锁版本冲突（期望 version=%d 不匹配或键已过期）", opts.ExpectedVersion)
		}
		return true, nil
	}
	res, err := dao.AppKv.Ctx(ctx).
		Where(do.AppKv{AppId: appID, KvKey: key}).
		Delete()
	if err != nil {
		return false, gerror.Wrap(err, "删除 KV 失败")
	}
	aff, _ := res.RowsAffected()
	return aff > 0, nil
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

func timePtrOrNil(t *gtime.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return t.Time
}
