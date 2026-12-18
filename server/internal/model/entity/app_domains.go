// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// AppDomains is the golang structure for table app_domains.
type AppDomains struct {
	Id          int64       `json:"id"           orm:"id"           description:"域名绑定主键 ID"`                            // 域名绑定主键 ID
	AppId       int64       `json:"app_id"       orm:"app_id"       description:"归属应用 ID"`                              // 归属应用 ID
	Domain      string      `json:"domain"       orm:"domain"       description:"规范化小写完整域名（如 api.example.com），全局未删除唯一"` // 规范化小写完整域名（如 api.example.com），全局未删除唯一
	Enabled     bool        `json:"enabled"      orm:"enabled"      description:"是否启用该自定义域名路由"`                         // 是否启用该自定义域名路由
	VerifyToken string      `json:"verify_token" orm:"verify_token" description:"可选 DNS TXT 校验令牌"`                      // 可选 DNS TXT 校验令牌
	VerifiedAt  *gtime.Time `json:"verified_at"  orm:"verified_at"  description:"最近一次域名连通或归属校验通过时间"`                    // 最近一次域名连通或归属校验通过时间
	Note        string      `json:"note"         orm:"note"         description:"备注说明"`                                 // 备注说明
	CreatedAt   *gtime.Time `json:"created_at"   orm:"created_at"   description:"创建时间"`                                 // 创建时间
	UpdatedAt   *gtime.Time `json:"updated_at"   orm:"updated_at"   description:"更新时间"`                                 // 更新时间
	DeletedAt   *gtime.Time `json:"deleted_at"   orm:"deleted_at"   description:"软删除时间"`                                // 软删除时间
}
