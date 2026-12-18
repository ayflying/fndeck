// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// AppCollectionItems is the golang structure for table app_collection_items.
type AppCollectionItems struct {
	Id             int64       `json:"id"             orm:"id"              ` // 文档主键 ID
	AppId          int64       `json:"appId"          orm:"app_id"          ` // 所属应用 ID（强隔离命名空间）
	CollectionName string      `json:"collectionName" orm:"collection_name" ` // 集合/表名称
	Doc            string      `json:"doc"            orm:"doc"             ` // 文档 JSONB 数据内容
	CreatedAt      *gtime.Time `json:"createdAt"      orm:"created_at"      ` // 创建时间
	UpdatedAt      *gtime.Time `json:"updatedAt"      orm:"updated_at"      ` // 更新时间
}
