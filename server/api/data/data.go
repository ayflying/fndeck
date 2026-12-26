// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package data

import (
	"context"

	"github.com/ayflying/fndeck/server/api/data/v1"
)

type IDataV1 interface {
	KVGet(ctx context.Context, req *v1.KVGetReq) (res *v1.KVGetRes, err error)
	KVPut(ctx context.Context, req *v1.KVPutReq) (res *v1.KVPutRes, err error)
	KVPatch(ctx context.Context, req *v1.KVPatchReq) (res *v1.KVPatchRes, err error)
	KVIncr(ctx context.Context, req *v1.KVIncrReq) (res *v1.KVIncrRes, err error)
	KVDelete(ctx context.Context, req *v1.KVDeleteReq) (res *v1.KVDeleteRes, err error)
	KVList(ctx context.Context, req *v1.KVListReq) (res *v1.KVListRes, err error)
	CollectionCreate(ctx context.Context, req *v1.CollectionCreateReq) (res *v1.CollectionCreateRes, err error)
	CollectionList(ctx context.Context, req *v1.CollectionListReq) (res *v1.CollectionListRes, err error)
	CollectionPatch(ctx context.Context, req *v1.CollectionPatchReq) (res *v1.CollectionPatchRes, err error)
	CollectionDelete(ctx context.Context, req *v1.CollectionDeleteReq) (res *v1.CollectionDeleteRes, err error)
	SQLQuery(ctx context.Context, req *v1.SQLQueryReq) (res *v1.SQLQueryRes, err error)
	SQLBatch(ctx context.Context, req *v1.SQLBatchReq) (res *v1.SQLBatchRes, err error)
}
