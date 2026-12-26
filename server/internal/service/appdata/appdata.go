// Package appdata 实现面向迷你应用运行期的内置轻量 KV 与 JSONB 集合/文档存储服务。
// 所有操作强制按 app_id 隔离命名空间，杜绝跨应用数据串读与越权篡改。
package appdata

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/os/gtime"

	v1 "github.com/ayflying/fndeck/server/api/data/v1"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
)

type appDataCtxKeyType struct{}

var appIDCtxKey = appDataCtxKeyType{}

// WithDataAppID 将通过 FNDECK_DATA_TOKEN 认证的应用主键 ID 写入请求上下文。
func WithDataAppID(ctx context.Context, appID int64) context.Context {
	return context.WithValue(ctx, appIDCtxKey, appID)
}

// MustDataAppID 读取当前内置数据 API 绑定的应用 ID。
func MustDataAppID(ctx context.Context) (int64, error) {
	if ctx != nil {
		if id, ok := ctx.Value(appIDCtxKey).(int64); ok && id > 0 {
			return id, nil
		}
	}
	return 0, gerror.NewCode(gcode.CodeNotAuthorized, "缺少有效的应用数据令牌 FNDECK_DATA_TOKEN")
}

// Service 提供按应用隔离的 KV（支持 Redis / PG 双后端）、轻量集合与云关系数据库 SQL 代理能力。
type Service struct {
	kvStore KVStore
}

// New 创建内置数据服务实例，默认挂载全局自适应 KV 后端。
func New() *Service {
	return &Service{
		kvStore: DefaultKVStore(),
	}
}

// KVBackend 返回当前生效的 KV 存储后端名称（redis 或 postgres）。
func (s *Service) KVBackend() string {
	return s.kvStore.Backend()
}

// KVPurgeByApp 清理指定应用的全部 KV 数据（供删除应用且 keep_data=false 时调用）。
func (s *Service) KVPurgeByApp(ctx context.Context, appID int64) error {
	return s.kvStore.PurgeApp(ctx, appID)
}

// AuthenticateDataToken 通过 FNDECK_DATA_TOKEN 校验并返回绑定的应用主键 ID。
// 优先命中 60 秒本机内存 TTL 缓存（零 PG 查询），删除应用时通过 clusterbus 跨副本秒级驱逐。
func (s *Service) AuthenticateDataToken(ctx context.Context, plainToken string) (int64, error) {
	token := strings.TrimSpace(plainToken)
	if token == "" {
		return 0, gerror.NewCode(gcode.CodeNotAuthorized, "缺少应用数据令牌")
	}
	tokenHash := crypto.SHA256Hex(token)
	if cachedID, ok := getCachedDataTokenAppID(tokenHash); ok {
		return cachedID, nil
	}

	var appRec *entity.Apps
	err := dao.Apps.Ctx(ctx).
		Where(do.Apps{DataTokenHash: tokenHash}).
		Scan(&appRec)
	if err != nil {
		return 0, gerror.Wrap(err, "校验应用数据令牌失败")
	}
	if appRec == nil {
		return 0, gerror.NewCode(gcode.CodeNotAuthorized, "应用数据令牌无效")
	}
	setCachedDataTokenAppID(tokenHash, appRec.Id)
	return appRec.Id, nil
}

// KVGetByApp 按应用 ID 读取单个未过期的 KV 键（供 Data API 与 MCP query_kv 共用）。
func (s *Service) KVGetByApp(ctx context.Context, appID int64, key string) (*v1.KVItem, error) {
	return s.kvStore.Get(ctx, appID, key)
}

// KVPutByApp 按应用 ID 写入或覆盖单个 KV 键。
func (s *Service) KVPutByApp(ctx context.Context, appID int64, key string, val json.RawMessage, ttlSec int) (*v1.KVItem, error) {
	return s.kvStore.Put(ctx, appID, key, val, ttlSec)
}

// KVPutWithOptsByApp 按应用 ID 写入单个 KV 键（支持 NX 租约锁与 expected_version 乐观锁 CAS）。
func (s *Service) KVPutWithOptsByApp(ctx context.Context, appID int64, key string, val json.RawMessage, opts KVPutOptions) (*v1.KVItem, error) {
	return s.kvStore.PutWithOpts(ctx, appID, key, val, opts)
}

// KVPatchByApp 按应用 ID 原子合并或移除 JSON 对象键中的顶层字段。
func (s *Service) KVPatchByApp(ctx context.Context, appID int64, key string, opts KVPatchOptions) (*v1.KVItem, error) {
	return s.kvStore.Patch(ctx, appID, key, opts)
}

// KVIncrByApp 按应用 ID 对数值键执行原子整数增减。
func (s *Service) KVIncrByApp(ctx context.Context, appID int64, key string, opts KVIncrOptions) (*v1.KVItem, int64, error) {
	return s.kvStore.Incr(ctx, appID, key, opts)
}

// KVDeleteByApp 删除指定应用的 KV 键。
func (s *Service) KVDeleteByApp(ctx context.Context, appID int64, key string) error {
	return s.kvStore.Delete(ctx, appID, key)
}

// KVDeleteWithOptsByApp 删除指定应用的 KV 键（支持 expected_version 安全解锁）。
func (s *Service) KVDeleteWithOptsByApp(ctx context.Context, appID int64, key string, opts KVDeleteOptions) (bool, error) {
	return s.kvStore.DeleteWithOpts(ctx, appID, key, opts)
}

// KVListByApp 按前缀列举未过期的 KV 记录。
func (s *Service) KVListByApp(ctx context.Context, appID int64, prefix string, limit int) ([]v1.KVItem, error) {
	return s.kvStore.List(ctx, appID, prefix, limit)
}

// CollectionCreate 向应用专属集合插入一条 JSON 文档。
func (s *Service) CollectionCreate(ctx context.Context, req *v1.CollectionCreateReq) (*v1.CollectionCreateRes, error) {
	appID, err := MustDataAppID(ctx)
	if err != nil {
		return nil, err
	}
	if !json.Valid(req.Doc) {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "doc 必须是合法的 JSON 文档")
	}
	// 若当前集合尚不存在，则校验云数据库集合数量防刷上限
	if cnt, cErr := dao.AppCollectionItems.Ctx(ctx).Where(do.AppCollectionItems{
		AppId:          appID,
		CollectionName: req.Col,
	}).Count(); cErr == nil && cnt == 0 {
		if meta, _ := billing.DefaultMeter().ResolveAppOwnerMeta(ctx, appID); meta != nil {
			if reason := billing.DefaultMeter().CheckDBObjectLimit(ctx, meta.OwnerUserID, appID, true, false); reason != nil {
				return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, reason.Message)
			}
		}
	}
	id, err := dao.AppCollectionItems.Ctx(ctx).Data(do.AppCollectionItems{
		AppId:          appID,
		CollectionName: req.Col,
		Doc:            string(req.Doc),
	}).InsertAndGetId()
	if err != nil {
		return nil, gerror.Wrap(err, "插入集合文档失败")
	}
	var rec *entity.AppCollectionItems
	if err = dao.AppCollectionItems.Ctx(ctx).Where(do.AppCollectionItems{Id: id, AppId: appID}).Scan(&rec); err != nil {
		return nil, gerror.Wrap(err, "读取新建文档失败")
	}
	return &v1.CollectionCreateRes{Item: toCollectionItem(rec)}, nil
}

// CollectionList 分页查询集合文档，支持 PostgreSQL JSONB @> 简单等值过滤。
func (s *Service) CollectionList(ctx context.Context, req *v1.CollectionListReq) (*v1.CollectionListRes, error) {
	appID, err := MustDataAppID(ctx)
	if err != nil {
		return nil, err
	}
	limit := req.Limit
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	cols := dao.AppCollectionItems.Columns()
	m := dao.AppCollectionItems.Ctx(ctx).Where(do.AppCollectionItems{
		AppId:          appID,
		CollectionName: req.Col,
	})
	if filter := strings.TrimSpace(req.Filter); filter != "" {
		if !json.Valid([]byte(filter)) {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "filter 必须是合法的 JSON 对象")
		}
		m = m.Wheref("%s @> ?::jsonb", cols.Doc, filter)
	}

	total, err := m.Count()
	if err != nil {
		return nil, gerror.Wrap(err, "统计集合文档数失败")
	}

	orderDir := strings.ToLower(strings.TrimSpace(req.Order))
	if orderDir == "asc" {
		m = m.OrderAsc(cols.Id)
	} else {
		m = m.OrderDesc(cols.Id)
	}

	var recs []*entity.AppCollectionItems
	if err = m.Offset(req.Offset).Limit(limit).Scan(&recs); err != nil {
		return nil, gerror.Wrap(err, "查询集合文档列表失败")
	}
	items := make([]v1.CollectionItem, 0, len(recs))
	for _, r := range recs {
		items = append(items, toCollectionItem(r))
	}
	return &v1.CollectionListRes{Items: items, Total: total}, nil
}

// CollectionPatch 更新应用专属集合中的指定文档。
func (s *Service) CollectionPatch(ctx context.Context, req *v1.CollectionPatchReq) (*v1.CollectionPatchRes, error) {
	appID, err := MustDataAppID(ctx)
	if err != nil {
		return nil, err
	}
	if !json.Valid(req.Doc) {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "doc 必须是合法的 JSON 文档")
	}
	var existing *entity.AppCollectionItems
	err = dao.AppCollectionItems.Ctx(ctx).Where(do.AppCollectionItems{
		Id:             req.Id,
		AppId:          appID,
		CollectionName: req.Col,
	}).Scan(&existing)
	if err != nil {
		return nil, gerror.Wrap(err, "查询待更新文档失败")
	}
	if existing == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "文档不存在")
	}
	_, err = dao.AppCollectionItems.Ctx(ctx).
		Where(do.AppCollectionItems{Id: req.Id, AppId: appID}).
		Data(do.AppCollectionItems{Doc: string(req.Doc)}).
		Update()
	if err != nil {
		return nil, gerror.Wrap(err, "更新集合文档失败")
	}
	if err = dao.AppCollectionItems.Ctx(ctx).Where(do.AppCollectionItems{Id: req.Id, AppId: appID}).Scan(&existing); err != nil {
		return nil, gerror.Wrap(err, "读取更新后文档失败")
	}
	return &v1.CollectionPatchRes{Item: toCollectionItem(existing)}, nil
}

// CollectionDelete 删除应用专属集合中的指定文档。
func (s *Service) CollectionDelete(ctx context.Context, req *v1.CollectionDeleteReq) (*v1.CollectionDeleteRes, error) {
	appID, err := MustDataAppID(ctx)
	if err != nil {
		return nil, err
	}
	_, err = dao.AppCollectionItems.Ctx(ctx).Where(do.AppCollectionItems{
		Id:             req.Id,
		AppId:          appID,
		CollectionName: req.Col,
	}).Delete()
	if err != nil {
		return nil, gerror.Wrap(err, "删除集合文档失败")
	}
	return &v1.CollectionDeleteRes{Deleted: true}, nil
}

func isExpired(t *gtime.Time) bool {
	return t != nil && !t.IsZero() && t.Time.Before(time.Now())
}

func toKVItem(r *entity.AppKv) v1.KVItem {
	exp := ""
	if r.ExpiresAt != nil && !r.ExpiresAt.IsZero() {
		exp = r.ExpiresAt.Time.Format(time.RFC3339)
	}
	upd := ""
	if r.UpdatedAt != nil && !r.UpdatedAt.IsZero() {
		upd = r.UpdatedAt.Time.Format(time.RFC3339)
	}
	ver := r.Version
	if ver <= 0 {
		ver = 1
	}
	return v1.KVItem{
		Key:       r.KvKey,
		Value:     json.RawMessage(r.KvValue),
		Version:   ver,
		ExpiresAt: exp,
		UpdatedAt: upd,
	}
}

func toCollectionItem(r *entity.AppCollectionItems) v1.CollectionItem {
	crt, upd := "", ""
	if r.CreatedAt != nil && !r.CreatedAt.IsZero() {
		crt = r.CreatedAt.Time.Format(time.RFC3339)
	}
	if r.UpdatedAt != nil && !r.UpdatedAt.IsZero() {
		upd = r.UpdatedAt.Time.Format(time.RFC3339)
	}
	return v1.CollectionItem{
		Id:         r.Id,
		Collection: r.CollectionName,
		Doc:        json.RawMessage(r.Doc),
		CreatedAt:  crt,
		UpdatedAt:  upd,
	}
}
