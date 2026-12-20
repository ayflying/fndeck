// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// AppStaticSites is the golang structure of table app_static_sites for DAO operations like Where/Data.
type AppStaticSites struct {
	g.Meta        `orm:"table:app_static_sites, do:true"`
	Id            any         // 静态版本主键 ID
	AppId         any         // 归属应用 ID
	VersionNo     any         // 应用内递增静态版本号（1, 2, 3...）
	StoragePrefix any         // 底层静态文件集合存储前缀（如 static/app_1/v1）
	FileCount     any         // 本版本包含的静态文件总数
	TotalBytes    any         // 本版本静态资源总字节数
	SpaFallback   any         // 未命中路径时是否自动回退至 index.html（适配单页应用路由）
	ManifestJson  any         // 文件路径到元信息（size/content_type/storage_key）的索引映射 JSON
	IsActive      any         // 是否为当前生效对外服务的静态版本
	Note          any         // 本次静态发布备注
	CreatedBy     any         // 发布操作人用户 ID
	CreatedAt     *gtime.Time // 创建时间
	UpdatedAt     *gtime.Time // 更新时间
}
