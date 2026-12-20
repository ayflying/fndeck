// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// AppFiles is the golang structure of table app_files for DAO operations like Where/Data.
type AppFiles struct {
	g.Meta      `orm:"table:app_files, do:true"`
	Id          any         // 文件记录主键 ID
	AppId       any         // 归属应用 ID（强隔离命名空间）
	FilePath    any         // 应用内规范化相对路径（如 images/avatar.png，不含前导斜杠）
	StorageKey  any         // 底层对象存储或本地卷实际相对键名
	ContentType any         // 文件 MIME 内容类型
	SizeBytes   any         // 文件字节大小
	Sha256      any         // 文件内容 SHA-256 校验值
	IsPublic    any         // 是否允许免鉴权公开直链访问
	CreatedAt   *gtime.Time // 创建时间
	UpdatedAt   *gtime.Time // 更新时间
	DeletedAt   *gtime.Time // 软删除时间
}
