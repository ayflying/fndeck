// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// AppCollectionItems is the golang structure for table app_collection_items.
type AppCollectionItems struct {
	Id             int64       `json:"id"              orm:"id"              description:"文档主键 ID"`          // 文档主键 ID
	AppId          int64       `json:"app_id"          orm:"app_id"          description:"所属应用 ID（强隔离命名空间）"` // 所属应用 ID（强隔离命名空间）
	CollectionName string      `json:"collection_name" orm:"collection_name" description:"集合/表名称"`           // 集合/表名称
	Doc            string      `json:"doc"             orm:"doc"             description:"文档 JSONB 数据内容"`    // 文档 JSONB 数据内容
	CreatedAt      *gtime.Time `json:"created_at"      orm:"created_at"      description:"创建时间"`             // 创建时间
	UpdatedAt      *gtime.Time `json:"updated_at"      orm:"updated_at"      description:"更新时间"`             // 更新时间
}
