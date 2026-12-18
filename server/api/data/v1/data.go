package v1

import (
	"encoding/json"

	"github.com/gogf/gf/v2/frame/g"
)

// KVItem 单个键值记录。
type KVItem struct {
	Key       string          `json:"key"        dc:"键名"`
	Value     json.RawMessage `json:"value"      dc:"JSON 值"`
	ExpiresAt string          `json:"expires_at" dc:"过期时间（空表示永不过期）"`
	UpdatedAt string          `json:"updated_at" dc:"更新时间"`
}

// KVGetReq 读取单个 KV 键。
type KVGetReq struct {
	g.Meta `path:"/kv/{key}" method:"get" tags:"内置数据层" summary:"读取单个 KV 键"`
	Key    string `in:"path" v:"required|max-length:255" dc:"键名"`
}

// KVGetRes 读取单个 KV 响应。
type KVGetRes struct {
	Item KVItem `json:"item" dc:"KV 记录"`
}

// KVPutReq 写入或覆盖单个 KV 键。
type KVPutReq struct {
	g.Meta     `path:"/kv/{key}" method:"put" tags:"内置数据层" summary:"写入 KV 键"`
	Key        string          `in:"path" v:"required|max-length:255" dc:"键名"`
	Value      json.RawMessage `json:"value" v:"required"             dc:"JSON 格式值"`
	TTLSeconds int             `json:"ttl_seconds" v:"min:0"          dc:"可选过期秒数（0 表示永不过期）"`
}

// KVPutRes 写入 KV 响应。
type KVPutRes struct {
	Item KVItem `json:"item" dc:"写入后的 KV 记录"`
}

// KVDeleteReq 删除单个 KV 键。
type KVDeleteReq struct {
	g.Meta `path:"/kv/{key}" method:"delete" tags:"内置数据层" summary:"删除 KV 键"`
	Key    string `in:"path" v:"required|max-length:255" dc:"键名"`
}

// KVDeleteRes 删除 KV 响应。
type KVDeleteRes struct {
	Deleted bool `json:"deleted" dc:"是否删除成功"`
}

// KVListReq 按前缀列举 KV 键。
type KVListReq struct {
	g.Meta `path:"/kv" method:"get" tags:"内置数据层" summary:"按前缀列举 KV"`
	Prefix string `in:"query" json:"prefix" dc:"可选前缀过滤"`
	Limit  int    `in:"query" json:"limit"  v:"min:0|max:500" dc:"返回数量上限（默认 50）"`
}

// KVListRes KV 列表响应。
type KVListRes struct {
	Items []KVItem `json:"items" dc:"KV 列表"`
}

// CollectionItem 轻量集合文档结构。
type CollectionItem struct {
	Id         int64           `json:"id"         dc:"文档主键 ID"`
	Collection string          `json:"collection" dc:"集合名称"`
	Doc        json.RawMessage `json:"doc"        dc:"文档 JSON 数据"`
	CreatedAt  string          `json:"created_at" dc:"创建时间"`
	UpdatedAt  string          `json:"updated_at" dc:"更新时间"`
}

// CollectionCreateReq 插入集合文档。
type CollectionCreateReq struct {
	g.Meta `path:"/collections/{col}/items" method:"post" tags:"内置数据层" summary:"插入集合文档"`
	Col    string          `in:"path" v:"required|length:1,64|regex:^[a-zA-Z0-9_-]+$" dc:"集合名称"`
	Doc    json.RawMessage `json:"doc" v:"required"                                   dc:"JSON 文档正文"`
}

// CollectionCreateRes 插入集合文档响应。
type CollectionCreateRes struct {
	Item CollectionItem `json:"item" dc:"新建文档"`
}

// CollectionListReq 分页查询集合文档。
type CollectionListReq struct {
	g.Meta `path:"/collections/{col}/items" method:"get" tags:"内置数据层" summary:"查询集合文档列表"`
	Col    string `in:"path"  v:"required|length:1,64|regex:^[a-zA-Z0-9_-]+$" dc:"集合名称"`
	Limit  int    `in:"query" json:"limit"  v:"min:0|max:200" dc:"每页条数（默认 20）"`
	Offset int    `in:"query" json:"offset" v:"min:0"         dc:"偏移量"`
	Order  string `in:"query" json:"order"  v:"in:asc,desc,"  dc:"排序方向（默认 desc）"`
	Filter string `in:"query" json:"filter"                   dc:"可选 JSON 等值筛选对象，如 {\"status\":\"ok\"}"`
}

// CollectionListRes 集合文档列表响应。
type CollectionListRes struct {
	Items []CollectionItem `json:"items" dc:"文档列表"`
	Total int              `json:"total" dc:"满足条件的文档总数"`
}

// CollectionPatchReq 更新集合文档。
type CollectionPatchReq struct {
	g.Meta `path:"/collections/{col}/items/{id}" method:"patch" tags:"内置数据层" summary:"更新集合文档"`
	Col    string          `in:"path" v:"required|length:1,64|regex:^[a-zA-Z0-9_-]+$" dc:"集合名称"`
	Id     int64           `in:"path" v:"required|min:1"                              dc:"文档主键 ID"`
	Doc    json.RawMessage `json:"doc" v:"required"                                   dc:"更新后的 JSON 文档"`
}

// CollectionPatchRes 更新集合文档响应。
type CollectionPatchRes struct {
	Item CollectionItem `json:"item" dc:"更新后的文档"`
}

// CollectionDeleteReq 删除集合文档。
type CollectionDeleteReq struct {
	g.Meta `path:"/collections/{col}/items/{id}" method:"delete" tags:"内置数据层" summary:"删除集合文档"`
	Col    string `in:"path" v:"required|length:1,64|regex:^[a-zA-Z0-9_-]+$" dc:"集合名称"`
	Id     int64  `in:"path" v:"required|min:1"                              dc:"文档主键 ID"`
}

// CollectionDeleteRes 删除集合文档响应。
type CollectionDeleteRes struct {
	Deleted bool `json:"deleted" dc:"是否删除成功"`
}

// SQLQueryReq 在应用专属 PostgreSQL Schema 内执行单条参数化 SQL。
type SQLQueryReq struct {
	g.Meta `path:"/sql" method:"post" tags:"内置数据层" summary:"执行单条云关系数据库参数化 SQL"`
	Sql    string `json:"sql"    v:"required|max-length:32768" dc:"单条参数化 PostgreSQL SQL（占位符使用 $1, $2...）"`
	Params []any  `json:"params"                               dc:"可选位置参数数组"`
}

// SQLQueryRes 单条 SQL 执行结果。
type SQLQueryRes struct {
	Columns      []string         `json:"columns"       dc:"返回列名列表（DDL/DML 无结果集时为空）"`
	Rows         []map[string]any `json:"rows"          dc:"结果行列表（受最大返回行数保护）"`
	RowsAffected int64            `json:"rows_affected" dc:"影响行数或返回行数"`
	Truncated    bool             `json:"truncated"     dc:"结果集是否因超过上限而被截断"`
}

// SQLBatchStatement 事务批处理中的单条参数化语句。
type SQLBatchStatement struct {
	Sql    string `json:"sql"    v:"required|max-length:32768" dc:"单条参数化 SQL"`
	Params []any  `json:"params"                               dc:"可选位置参数数组"`
}

// SQLBatchReq 在同一 PostgreSQL 事务内原子执行多条参数化 SQL（任一条失败整事务回滚）。
type SQLBatchReq struct {
	g.Meta     `path:"/sql/batch" method:"post" tags:"内置数据层" summary:"事务批量执行云关系数据库 SQL"`
	Statements []SQLBatchStatement `json:"statements" v:"required|min-length:1|max-length:50" dc:"按顺序执行的语句列表（最多 50 条）"`
}

// SQLBatchRes 事务批处理响应。
type SQLBatchRes struct {
	Results []SQLQueryRes `json:"results" dc:"按语句顺序对应的执行结果列表"`
}
