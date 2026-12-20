// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// AlertEventsDao is the data access object for the table alert_events.
type AlertEventsDao struct {
	table    string             // table is the underlying table name of the DAO.
	group    string             // group is the database configuration group name of the current DAO.
	columns  AlertEventsColumns // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler // handlers for customized model modification.
}

// AlertEventsColumns defines and stores column names for the table alert_events.
type AlertEventsColumns struct {
	Id             string // 告警记录主键 ID
	UserId         string // 归属用户 ID（0 表示平台级告警）
	ChannelId      string // 命中的告警渠道 ID
	ChannelName    string // 命中渠道名称快照
	EventType      string // 事件类型标识（如 billing.overdue / node.offline / cron.failed）
	Severity       string // 严重级别：info / warning / critical
	Title          string // 告警标题
	Content        string // 告警详情正文
	ResourceId     string // 关联资源标识（如 app/node/user）
	DeliveryStatus string // 投递状态：sent / failed
	HttpStatus     string // 目标 Webhook 返回的 HTTP 状态码
	ErrorMessage   string // 投递失败原因摘要（成功为空）
	CreatedAt      string // 触发时间
}

// alertEventsColumns holds the columns for the table alert_events.
var alertEventsColumns = AlertEventsColumns{
	Id:             "id",
	UserId:         "user_id",
	ChannelId:      "channel_id",
	ChannelName:    "channel_name",
	EventType:      "event_type",
	Severity:       "severity",
	Title:          "title",
	Content:        "content",
	ResourceId:     "resource_id",
	DeliveryStatus: "delivery_status",
	HttpStatus:     "http_status",
	ErrorMessage:   "error_message",
	CreatedAt:      "created_at",
}

// NewAlertEventsDao creates and returns a new DAO object for table data access.
func NewAlertEventsDao(handlers ...gdb.ModelHandler) *AlertEventsDao {
	return &AlertEventsDao{
		group:    "default",
		table:    "alert_events",
		columns:  alertEventsColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *AlertEventsDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *AlertEventsDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *AlertEventsDao) Columns() AlertEventsColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *AlertEventsDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *AlertEventsDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *AlertEventsDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
