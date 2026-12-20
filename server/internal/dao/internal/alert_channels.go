// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// AlertChannelsDao is the data access object for the table alert_channels.
type AlertChannelsDao struct {
	table    string               // table is the underlying table name of the DAO.
	group    string               // group is the database configuration group name of the current DAO.
	columns  AlertChannelsColumns // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler   // handlers for customized model modification.
}

// AlertChannelsColumns defines and stores column names for the table alert_channels.
type AlertChannelsColumns struct {
	Id              string // 告警渠道主键 ID
	UserId          string // 所属用户 ID（0 表示平台超管全局渠道）
	Name            string // 渠道备注名称
	ChannelType     string // 推送格式类型：webhook（标准 JSON）/ markdown（群机器人 Markdown 文本）
	WebhookUrl      string // 目标 Webhook 接收地址（HTTPS/HTTP）
	HeadersCipher   string // AES-256-GCM 加密的自定义 HTTP 请求头 JSON
	EventsJson      string // 订阅的告警事件类型数组 JSON
	LowBalanceMicro string // 低余额预警阈值（微元，0 表示不启用低余额预警）
	CooldownMinutes string // 同事件同资源告警冷却时间（分钟，防止告警风暴）
	Enabled         string // 是否启用该告警渠道
	CreatedAt       string // 创建时间
	UpdatedAt       string // 更新时间
	DeletedAt       string // 软删除时间
}

// alertChannelsColumns holds the columns for the table alert_channels.
var alertChannelsColumns = AlertChannelsColumns{
	Id:              "id",
	UserId:          "user_id",
	Name:            "name",
	ChannelType:     "channel_type",
	WebhookUrl:      "webhook_url",
	HeadersCipher:   "headers_cipher",
	EventsJson:      "events_json",
	LowBalanceMicro: "low_balance_micro",
	CooldownMinutes: "cooldown_minutes",
	Enabled:         "enabled",
	CreatedAt:       "created_at",
	UpdatedAt:       "updated_at",
	DeletedAt:       "deleted_at",
}

// NewAlertChannelsDao creates and returns a new DAO object for table data access.
func NewAlertChannelsDao(handlers ...gdb.ModelHandler) *AlertChannelsDao {
	return &AlertChannelsDao{
		group:    "default",
		table:    "alert_channels",
		columns:  alertChannelsColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *AlertChannelsDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *AlertChannelsDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *AlertChannelsDao) Columns() AlertChannelsColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *AlertChannelsDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *AlertChannelsDao) Ctx(ctx context.Context) *gdb.Model {
	model := dao.DB().Model(dao.table)
	for _, handler := range dao.handlers {
		model = handler(model)
	}
	return model.Safe().Ctx(ctx)
}

// Transaction wraps the transaction logic using function f.
// It rolls back the transaction and returns the error if function f returns a non-nil error.
// It commits the transaction and returns nil if function f returns nil.
//
// Note: Do not commit or roll back the transaction in function f,
// as it is automatically handled by this function.
func (dao *AlertChannelsDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
