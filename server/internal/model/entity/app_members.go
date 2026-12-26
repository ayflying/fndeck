// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// AppMembers is the golang structure for table app_members.
type AppMembers struct {
	Id        int64       `json:"id"         orm:"id"         description:"主键 ID"`                                 // 主键 ID
	AppId     int64       `json:"app_id"     orm:"app_id"     description:"关联应用 ID（apps.id）"`                      // 关联应用 ID（apps.id）
	UserId    int64       `json:"user_id"    orm:"user_id"    description:"协作者用户 ID（users.id）"`                    // 协作者用户 ID（users.id）
	Role      string      `json:"role"       orm:"role"       description:"应用协作角色：developer（开发与发版）/ viewer（只读查看）"` // 应用协作角色：developer（开发与发版）/ viewer（只读查看）
	CreatedBy int64       `json:"created_by" orm:"created_by" description:"添加该协作者的操作人用户 ID"`                       // 添加该协作者的操作人用户 ID
	CreatedAt *gtime.Time `json:"created_at" orm:"created_at" description:"创建时间"`                                  // 创建时间
	UpdatedAt *gtime.Time `json:"updated_at" orm:"updated_at" description:"更新时间"`                                  // 更新时间
	DeletedAt *gtime.Time `json:"deleted_at" orm:"deleted_at" description:"软删除时间"`                                 // 软删除时间
}
