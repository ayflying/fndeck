// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// AppFiles is the golang structure for table app_files.
type AppFiles struct {
	Id          int64       `json:"id"           orm:"id"           description:"文件记录主键 ID"`                              // 文件记录主键 ID
	AppId       int64       `json:"app_id"       orm:"app_id"       description:"归属应用 ID（强隔离命名空间）"`                       // 归属应用 ID（强隔离命名空间）
	FilePath    string      `json:"file_path"    orm:"file_path"    description:"应用内规范化相对路径（如 images/avatar.png，不含前导斜杠）"` // 应用内规范化相对路径（如 images/avatar.png，不含前导斜杠）
	StorageKey  string      `json:"storage_key"  orm:"storage_key"  description:"底层对象存储或本地卷实际相对键名"`                       // 底层对象存储或本地卷实际相对键名
	ContentType string      `json:"content_type" orm:"content_type" description:"文件 MIME 内容类型"`                           // 文件 MIME 内容类型
	SizeBytes   int64       `json:"size_bytes"   orm:"size_bytes"   description:"文件字节大小"`                                 // 文件字节大小
	Sha256      string      `json:"sha_256"      orm:"sha256"       description:"文件内容 SHA-256 校验值"`                       // 文件内容 SHA-256 校验值
	IsPublic    bool        `json:"is_public"    orm:"is_public"    description:"是否允许免鉴权公开直链访问"`                          // 是否允许免鉴权公开直链访问
	CreatedAt   *gtime.Time `json:"created_at"   orm:"created_at"   description:"创建时间"`                                   // 创建时间
	UpdatedAt   *gtime.Time `json:"updated_at"   orm:"updated_at"   description:"更新时间"`                                   // 更新时间
	DeletedAt   *gtime.Time `json:"deleted_at"   orm:"deleted_at"   description:"软删除时间"`                                  // 软删除时间
}
