// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// AppKv is the golang structure of table app_kv for DAO operations like Where/Data.
type AppKv struct {
	g.Meta    `orm:"table:app_kv, do:true"`
	AppId     any         // 所属应用 ID（强隔离命名空间）
	KvKey     any         // 键名（支持按前缀查询）
	KvValue   any         // JSONB 格式键值内容
	ExpiresAt *gtime.Time // 过期时间（NULL 表示永不过期）
	CreatedAt *gtime.Time // 创建时间
	UpdatedAt *gtime.Time // 更新时间
	Version   any         // 记录版本号（每次写入/局部合并/原子增减自动递增，用于乐观锁 CAS 与安全解锁）
}
