// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// AppCollectionItems is the golang structure of table app_collection_items for DAO operations like Where/Data.
type AppCollectionItems struct {
	g.Meta         `orm:"table:app_collection_items, do:true"`
	Id             any         // 文档主键 ID
	AppId          any         // 所属应用 ID（强隔离命名空间）
	CollectionName any         // 集合/表名称
	Doc            any         // 文档 JSONB 数据内容
	CreatedAt      *gtime.Time // 创建时间
	UpdatedAt      *gtime.Time // 更新时间
}
