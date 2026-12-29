package app

import (
	"net/url"
	"strings"
)

// PGDirectEnvFields 表示从独立 PostgreSQL 连接串拆解出的结构化连接参数，
// 供容器通过 FNDECK_PG_* 环境变量按各语言/框架所需格式自由拼接（如 GoFrame gdb、JDBC、PDO、SQLAlchemy 等）。
type PGDirectEnvFields struct {
	Host     string
	Port     string
	User     string
	Password string
	Database string
	Schema   string
	SSLMode  string
}

// parsePGDirectEnvFields 从标准 postgres:// / postgresql:// 连接串解析拆散连接参数。
// 若端口缺失默认填充 5432，若 query 未显式指定 search_path 则回退使用应用记录的 fallbackSchema，sslmode 缺省为 disable。
func parsePGDirectEnvFields(rawDSN, fallbackSchema string) (PGDirectEnvFields, bool) {
	rawDSN = strings.TrimSpace(rawDSN)
	if rawDSN == "" {
		return PGDirectEnvFields{}, false
	}
	u, err := url.Parse(rawDSN)
	if err != nil {
		return PGDirectEnvFields{}, false
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" || u.User == nil {
		return PGDirectEnvFields{}, false
	}
	user := strings.TrimSpace(u.User.Username())
	if user == "" {
		return PGDirectEnvFields{}, false
	}
	password, _ := u.User.Password()
	port := strings.TrimSpace(u.Port())
	if port == "" {
		port = "5432"
	}
	database := strings.TrimSpace(strings.TrimPrefix(u.Path, "/"))
	q := u.Query()
	schema := strings.TrimSpace(q.Get("search_path"))
	if schema == "" {
		schema = strings.TrimSpace(fallbackSchema)
	}
	sslMode := strings.TrimSpace(q.Get("sslmode"))
	if sslMode == "" {
		sslMode = "disable"
	}
	return PGDirectEnvFields{
		Host:     host,
		Port:     port,
		User:     user,
		Password: password,
		Database: database,
		Schema:   schema,
		SSLMode:  sslMode,
	}, true
}

// injectPGDirectEnv 向容器运行时环境变量映射同时注入标准 DATABASE_URL 与拆散后的 FNDECK_PG_* 参数，
// 兼顾 Prisma/Drizzle/pg 等原生 URL 驱动及 GoFrame/JDBC/PDO 等自定义格式驱动。
func injectPGDirectEnv(env map[string]string, rawDSN, fallbackSchema string) {
	if env == nil {
		return
	}
	rawDSN = strings.TrimSpace(rawDSN)
	if rawDSN == "" {
		return
	}
	env["DATABASE_URL"] = rawDSN
	fields, ok := parsePGDirectEnvFields(rawDSN, fallbackSchema)
	if !ok {
		return
	}
	env["FNDECK_PG_HOST"] = fields.Host
	env["FNDECK_PG_PORT"] = fields.Port
	env["FNDECK_PG_USER"] = fields.User
	env["FNDECK_PG_PASSWORD"] = fields.Password
	env["FNDECK_PG_DATABASE"] = fields.Database
	env["FNDECK_PG_SCHEMA"] = fields.Schema
	env["FNDECK_PG_SSLMODE"] = fields.SSLMode
}
