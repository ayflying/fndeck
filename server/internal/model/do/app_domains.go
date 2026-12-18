// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// AppDomains is the golang structure of table app_domains for DAO operations like Where/Data.
type AppDomains struct {
	g.Meta      `orm:"table:app_domains, do:true"`
	Id          any         // 域名绑定主键 ID
	AppId       any         // 归属应用 ID
	Domain      any         // 规范化小写完整域名（如 api.example.com），全局未删除唯一
	Enabled     any         // 是否启用该自定义域名路由
	VerifyToken any         // 可选 DNS TXT 校验令牌
	VerifiedAt  *gtime.Time // 最近一次域名连通或归属校验通过时间
	Note        any         // 备注说明
	CreatedAt   *gtime.Time // 创建时间
	UpdatedAt   *gtime.Time // 更新时间
	DeletedAt   *gtime.Time // 软删除时间
}
