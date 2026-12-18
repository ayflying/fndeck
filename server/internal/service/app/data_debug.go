package app

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/appdata"
)

// AppKVList 管理台按前缀查看指定应用的内置 KV 键值列表（走 Workspace RBAC 鉴权）。
func (s *Service) AppKVList(ctx context.Context, req *v1.AppKVListReq) (*v1.AppKVListRes, error) {
	_, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeKVRead)
	if err != nil {
		return nil, err
	}
	dataSvc := appdata.New()
	items, err := dataSvc.KVListByApp(ctx, appRec.Id, req.Prefix, req.Limit)
	if err != nil {
		return nil, err
	}
	return &v1.AppKVListRes{
		Backend: dataSvc.KVBackend(),
		Items:   items,
	}, nil
}

// AppKVPut 管理台写入或覆盖指定应用的内置 KV 键。
func (s *Service) AppKVPut(ctx context.Context, req *v1.AppKVPutReq) (*v1.AppKVPutRes, error) {
	_, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeKVWrite)
	if err != nil {
		return nil, err
	}
	item, err := appdata.New().KVPutByApp(ctx, appRec.Id, req.Key, req.Value, req.TTLSeconds)
	if err != nil {
		return nil, err
	}
	return &v1.AppKVPutRes{Item: *item}, nil
}

// AppKVDelete 管理台删除指定应用的内置 KV 键。
func (s *Service) AppKVDelete(ctx context.Context, req *v1.AppKVDeleteReq) (*v1.AppKVDeleteRes, error) {
	_, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeKVWrite)
	if err != nil {
		return nil, err
	}
	if err = appdata.New().KVDeleteByApp(ctx, appRec.Id, req.Key); err != nil {
		return nil, err
	}
	return &v1.AppKVDeleteRes{Deleted: true}, nil
}

// AppSQLQuery 管理台在应用独立 PG Schema 中执行参数化 SQL（与 /data/v1/sql 共用同一隔离执行引擎）。
func (s *Service) AppSQLQuery(ctx context.Context, req *v1.AppSQLQueryReq) (*v1.AppSQLQueryRes, error) {
	_, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeSQLWrite)
	if err != nil {
		return nil, err
	}
	return appdata.New().SQLQueryByApp(ctx, appRec, req.Sql, req.Params)
}
