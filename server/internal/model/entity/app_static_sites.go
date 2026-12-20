// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// AppStaticSites is the golang structure for table app_static_sites.
type AppStaticSites struct {
	Id            int64       `json:"id"             orm:"id"             description:"静态版本主键 ID"`                                         // 静态版本主键 ID
	AppId         int64       `json:"app_id"         orm:"app_id"         description:"归属应用 ID"`                                           // 归属应用 ID
	VersionNo     int         `json:"version_no"     orm:"version_no"     description:"应用内递增静态版本号（1, 2, 3...）"`                            // 应用内递增静态版本号（1, 2, 3...）
	StoragePrefix string      `json:"storage_prefix" orm:"storage_prefix" description:"底层静态文件集合存储前缀（如 static/app_1/v1）"`                   // 底层静态文件集合存储前缀（如 static/app_1/v1）
	FileCount     int         `json:"file_count"     orm:"file_count"     description:"本版本包含的静态文件总数"`                                      // 本版本包含的静态文件总数
	TotalBytes    int64       `json:"total_bytes"    orm:"total_bytes"    description:"本版本静态资源总字节数"`                                       // 本版本静态资源总字节数
	SpaFallback   bool        `json:"spa_fallback"   orm:"spa_fallback"   description:"未命中路径时是否自动回退至 index.html（适配单页应用路由）"`                // 未命中路径时是否自动回退至 index.html（适配单页应用路由）
	ManifestJson  string      `json:"manifest_json"  orm:"manifest_json"  description:"文件路径到元信息（size/content_type/storage_key）的索引映射 JSON"` // 文件路径到元信息（size/content_type/storage_key）的索引映射 JSON
	IsActive      bool        `json:"is_active"      orm:"is_active"      description:"是否为当前生效对外服务的静态版本"`                                  // 是否为当前生效对外服务的静态版本
	Note          string      `json:"note"           orm:"note"           description:"本次静态发布备注"`                                          // 本次静态发布备注
	CreatedBy     int64       `json:"created_by"     orm:"created_by"     description:"发布操作人用户 ID"`                                        // 发布操作人用户 ID
	CreatedAt     *gtime.Time `json:"created_at"     orm:"created_at"     description:"创建时间"`                                              // 创建时间
	UpdatedAt     *gtime.Time `json:"updated_at"     orm:"updated_at"     description:"更新时间"`                                              // 更新时间
}
