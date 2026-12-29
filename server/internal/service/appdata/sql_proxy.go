package appdata

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/data/v1"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/pgschema"
)

const (
	defaultSQLTimeoutMs      = 5000
	maxSQLTimeoutMs          = 30000
	defaultSQLMaxRows        = 1000
	defaultSQLMaxConcurrency = 10
)

var (
	// 禁止在代理事务中切换/重置角色、篡改超时/搜索路径、通过 set_config 或 DO 匿名块绕过限制、
	// 执行服务端文件读写/外部程序/跨库连接或修改全局实例参数，与底层独立低权限租户角色连接池构成双层纵深防御。
	forbiddenSQLPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\bRESET\s+(ROLE|ALL|STATEMENT_TIMEOUT|LOCK_TIMEOUT|SEARCH_PATH)\b`),
		regexp.MustCompile(`(?i)\bSET\s+(LOCAL\s+|SESSION\s+)?ROLE\b`),
		regexp.MustCompile(`(?i)\bSET\s+(LOCAL\s+|SESSION\s+)?SESSION\s+AUTHORIZATION\b`),
		regexp.MustCompile(`(?i)\bSET\s+(LOCAL\s+|SESSION\s+)?(STATEMENT_TIMEOUT|LOCK_TIMEOUT|IDLE_IN_TRANSACTION_SESSION_TIMEOUT|SEARCH_PATH)\b`),
		regexp.MustCompile(`(?i)\bSET_CONFIG\s*\(`),
		regexp.MustCompile(`(?i)^\s*DO\b`),
		regexp.MustCompile(`(?i)\bCOPY\b[\s\S]*\bPROGRAM\b`),
		regexp.MustCompile(`(?i)\bALTER\s+SYSTEM\b`),
		regexp.MustCompile(`(?i)\bDISCARD\s+ALL\b`),
		regexp.MustCompile(`(?i)\bCREATE\s+EXTENSION\b`),
		regexp.MustCompile(`(?i)\b(PG_READ_FILE|PG_READ_BINARY_FILE|PG_LS_DIR|PG_STAT_FILE|LO_IMPORT|LO_EXPORT|DBLINK|DBLINK_EXEC|DBLINK_CONNECT|PG_TERMINATE_BACKEND|PG_CANCEL_BACKEND|PG_SLEEP)\s*\(`),
	}
	returningClauseRe = regexp.MustCompile(`(?i)\bRETURNING\b`)
	writeKeywordRe    = regexp.MustCompile(`(?i)\b(INSERT|UPDATE|DELETE|CREATE|ALTER|DROP|TRUNCATE|GRANT|REVOKE|LOCK|FOR\s+UPDATE|FOR\s+SHARE|NEXTVAl|SETVAL)\b`)
	createTableRe     = regexp.MustCompile(`(?i)\bCREATE\s+(?:UNLOGGED\s+|TEMP\s+|TEMPORARY\s+)?TABLE\b`)
	createIndexRe     = regexp.MustCompile(`(?i)\bCREATE\s+(?:UNIQUE\s+)?INDEX\b`)

	// 按应用 ID 隔离的 SQL 并发信号量，防止单一异常应用耗尽 Hub 共享数据库连接池。
	appSQLSemMu   sync.Mutex
	appSQLSemPool = make(map[int64]chan struct{})

	// loadAppForSQL 短 TTL 内存缓存，避免高频 /data/v1/sql 每次穿透查 Hub 主库 apps 表。
	appSQLCacheMu sync.RWMutex
	appSQLCache   = make(map[int64]appSQLCacheEntry)
)

const appSQLCacheTTL = 30 * time.Second

type appSQLCacheEntry struct {
	app      *entity.Apps
	cachedAt time.Time
}

// InvalidateAppSQLCache 主动失效指定应用的 SQL 元信息内存缓存（补开 PG、迁移切流或删应用时调用）。
func InvalidateAppSQLCache(appID int64) {
	if appID <= 0 {
		return
	}
	appSQLCacheMu.Lock()
	delete(appSQLCache, appID)
	appSQLCacheMu.Unlock()
}

// sqlExecutor 抽象单条直跑（*sql.DB）与多语句事务（*sql.Tx）共用接口，避免重复代码。
type sqlExecutor interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// SQLQuery 在当前 FNDECK_DATA_TOKEN 对应应用的独立 PostgreSQL Schema 内执行单条参数化 SQL。
func (s *Service) SQLQuery(ctx context.Context, req *v1.SQLQueryReq) (*v1.SQLQueryRes, error) {
	appID, err := MustDataAppID(ctx)
	if err != nil {
		return nil, err
	}
	appRec, err := loadAppForSQL(ctx, appID)
	if err != nil {
		return nil, err
	}
	return s.SQLQueryByApp(ctx, appRec, req.Sql, req.Params)
}

// SQLBatch 在同一 PostgreSQL 事务内原子执行多条参数化 SQL（任一条失败整事务回滚）。
func (s *Service) SQLBatch(ctx context.Context, req *v1.SQLBatchReq) (*v1.SQLBatchRes, error) {
	appID, err := MustDataAppID(ctx)
	if err != nil {
		return nil, err
	}
	appRec, err := loadAppForSQL(ctx, appID)
	if err != nil {
		return nil, err
	}
	results, err := s.SQLBatchByApp(ctx, appRec, req.Statements)
	if err != nil {
		return nil, err
	}
	return &v1.SQLBatchRes{Results: results}, nil
}

// SQLQueryByApp 供 Data API 与 MCP query_app_sql 共用的单条 SQL 执行入口。
func (s *Service) SQLQueryByApp(ctx context.Context, appRec *entity.Apps, rawSQL string, params []any) (*v1.SQLQueryRes, error) {
	results, err := s.SQLBatchByApp(ctx, appRec, []v1.SQLBatchStatement{{
		Sql:    rawSQL,
		Params: params,
	}})
	if err != nil {
		return nil, err
	}
	return &results[0], nil
}

// SQLBatchByApp 在 Hub 共享连接池上开启事务，通过 SET LOCAL ROLE 与 search_path 强隔离执行多条参数化 SQL。
func (s *Service) SQLBatchByApp(ctx context.Context, appRec *entity.Apps, stmts []v1.SQLBatchStatement) ([]v1.SQLQueryRes, error) {
	return s.sqlBatchByAppWithMaxRows(ctx, appRec, stmts, sqlMaxRows())
}

// sqlBatchByAppWithMaxRows 内部统一执行入口，允许网页预览入口传入更严格的行数上限（如 50 行），
// 而不影响运行时 /data/v1/sql 与 MCP 的默认行数配置。
func (s *Service) sqlBatchByAppWithMaxRows(ctx context.Context, appRec *entity.Apps, stmts []v1.SQLBatchStatement, maxRows int) ([]v1.SQLQueryRes, error) {
	if maxRows <= 0 {
		maxRows = sqlMaxRows()
	}
	if appRec == nil || !appRec.EnablePostgres || strings.TrimSpace(appRec.PgSchemaName) == "" {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "当前应用尚未开启独立 PostgreSQL 数据库，请先在创建或更新应用时设置 enable_postgres=true")
	}
	if len(stmts) == 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "statements 不能为空")
	}
	if len(stmts) > 50 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "单次事务批处理最多允许 50 条 SQL 语句")
	}

	schemaName := strings.TrimSpace(appRec.PgSchemaName)
	roleName := pgschema.RoleNameForApp(appRec.WorkspaceId, appRec.Id)
	if !pgschema.IsSafeIdentifier(schemaName) || !pgschema.IsSafeIdentifier(roleName) {
		return nil, gerror.NewCode(gcode.CodeInternalError, "应用数据库隔离标识不合法")
	}

	// 预先校验全部语句，任一条不合规直接拒绝，不占用数据库连接
	cleanedStmts := make([]string, len(stmts))
	var addsTable, addsIndex bool
	for i, st := range stmts {
		stripped, err := validateSingleSQLStatement(st.Sql)
		if err != nil {
			return nil, gerror.Wrapf(err, "第 %d 条 SQL 校验未通过", i+1)
		}
		cleanedStmts[i] = stripped
		if createTableRe.MatchString(stripped) {
			addsTable = true
		}
		if createIndexRe.MatchString(stripped) {
			addsIndex = true
		}
	}
	if addsTable || addsIndex {
		if meta, _ := billing.DefaultMeter().ResolveAppOwnerMeta(ctx, appRec.Id); meta != nil {
			if reason := billing.DefaultMeter().CheckDBObjectLimit(ctx, meta.OwnerUserID, appRec.Id, addsTable, addsIndex); reason != nil {
				return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, reason.Message)
			}
		}
	}

	release, err := acquireAppSQLSlot(ctx, appRec.Id)
	if err != nil {
		return nil, err
	}
	defer release()

	// 仅当为单条纯只读 SELECT 时允许路由至可选只读副本，写操作及批处理事务强制走主库；
	// 无论主库还是只读副本，均直接使用该应用的低权限角色（fnd_app_<ws>_<app>）独立连接，绝不在管理员连接上执行租户 SQL。
	canUseReplica := len(stmts) == 1 && isPureReadOnlySelect(cleanedStmts[0])
	primaryDB, _, err := pgschema.ResolveTenantExecPool(ctx, appRec.PgNodeId, appRec.PgDsnCipher, false)
	if err != nil {
		return nil, gerror.Wrap(err, "获取应用独立 PostgreSQL 隔离连接池失败")
	}
	var replicaDB *sql.DB
	if canUseReplica {
		if rep, isRep, rErr := pgschema.ResolveTenantExecPool(ctx, appRec.PgNodeId, appRec.PgDsnCipher, true); rErr == nil && isRep && rep != nil {
			replicaDB = rep
		}
	}
	return execValidatedSQL(ctx, primaryDB, replicaDB, stmts, cleanedStmts, maxRows)
}

// ExecDirectSQL 在已建立的低权限租户 PG 连接池上执行完整安全护栏校验与单条直跑/多语句原子事务，
// 供 Hub SQL 代理与 Agent 本地就近数据代理共享同一套校验与执行引擎，杜绝逻辑分叉。
func ExecDirectSQL(
	ctx context.Context,
	primaryDB *sql.DB,
	replicaDB *sql.DB,
	appID int64,
	stmts []v1.SQLBatchStatement,
	maxRows int,
) ([]v1.SQLQueryRes, error) {
	if maxRows <= 0 {
		maxRows = sqlMaxRows()
	}
	if primaryDB == nil {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "当前应用尚未配置独立 PostgreSQL 连接")
	}
	if len(stmts) == 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "statements 不能为空")
	}
	if len(stmts) > 50 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "单次事务批处理最多允许 50 条 SQL 语句")
	}
	cleanedStmts := make([]string, len(stmts))
	for i, st := range stmts {
		stripped, err := validateSingleSQLStatement(st.Sql)
		if err != nil {
			return nil, gerror.Wrapf(err, "第 %d 条 SQL 校验未通过", i+1)
		}
		cleanedStmts[i] = stripped
	}
	release, err := acquireAppSQLSlot(ctx, appID)
	if err != nil {
		return nil, err
	}
	defer release()
	if !(len(stmts) == 1 && isPureReadOnlySelect(cleanedStmts[0])) {
		replicaDB = nil
	}
	return execValidatedSQL(ctx, primaryDB, replicaDB, stmts, cleanedStmts, maxRows)
}

func execValidatedSQL(
	ctx context.Context,
	primaryDB *sql.DB,
	replicaDB *sql.DB,
	stmts []v1.SQLBatchStatement,
	cleanedStmts []string,
	maxRows int,
) ([]v1.SQLQueryRes, error) {
	timeoutMs := sqlTimeoutMs()
	// 单条 SQL 免开显式事务与 SET LOCAL，直接利用已绑定低权限角色与 search_path 的隔离连接池一次往返完成，
	// 将 5 次 PG 往返压降至 1 次；通过 context.WithTimeout 严格控制单条查询超时。
	if len(stmts) == 1 {
		singleCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
		defer cancel()
		targetDB := primaryDB
		usedReplica := false
		if replicaDB != nil {
			targetDB = replicaDB
			usedReplica = true
		}
		res, execErr := execOneStatement(singleCtx, targetDB, strings.TrimSpace(stmts[0].Sql), cleanedStmts[0], stmts[0].Params, maxRows)
		if execErr != nil && usedReplica && primaryDB != nil && primaryDB != targetDB {
			// 若只读副本存在复制延迟（如刚建应用角色尚未同步）或短暂断联，自动回落至主库重试一次
			if retryRes, retryErr := execOneStatement(singleCtx, primaryDB, strings.TrimSpace(stmts[0].Sql), cleanedStmts[0], stmts[0].Params, maxRows); retryErr == nil {
				return []v1.SQLQueryRes{retryRes}, nil
			}
		}
		if execErr != nil {
			return nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "第 1 条 SQL 执行失败: %v", execErr)
		}
		return []v1.SQLQueryRes{res}, nil
	}

	execCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs+2000)*time.Millisecond)
	defer cancel()

	tx, err := primaryDB.BeginTx(execCtx, nil)
	if err != nil {
		return nil, gerror.Wrap(err, "开启数据库事务失败")
	}
	// 租户连接已在角色级与 DSN 参数绑定 search_path，批处理事务内仅补充事务级 statement_timeout 兜底
	if _, gErr := tx.ExecContext(execCtx, fmt.Sprintf("SET LOCAL statement_timeout = '%dms'", timeoutMs)); gErr != nil {
		_ = tx.Rollback()
		return nil, gerror.Wrap(gErr, "初始化租户数据库事务超时失败")
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	results := make([]v1.SQLQueryRes, 0, len(stmts))
	for i, st := range stmts {
		res, execErr := execOneStatement(execCtx, tx, strings.TrimSpace(st.Sql), cleanedStmts[i], st.Params, maxRows)
		if execErr != nil {
			return nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "第 %d 条 SQL 执行失败（事务已回滚）: %v", i+1, execErr)
		}
		results = append(results, res)
	}

	if err = tx.Commit(); err != nil {
		return nil, gerror.Wrap(err, "提交数据库事务失败")
	}
	committed = true
	return results, nil
}

func execOneStatement(
	ctx context.Context,
	exec sqlExecutor,
	rawSQL string,
	strippedSQL string,
	params []any,
	maxRows int,
) (v1.SQLQueryRes, error) {
	if expectsResultRows(strippedSQL) {
		rows, err := exec.QueryContext(ctx, rawSQL, params...)
		if err != nil {
			return v1.SQLQueryRes{}, err
		}
		defer rows.Close()

		cols, err := rows.Columns()
		if err != nil {
			return v1.SQLQueryRes{}, err
		}
		colTypes, _ := rows.ColumnTypes()

		outRows := make([]map[string]any, 0)
		truncated := false
		for rows.Next() {
			if len(outRows) >= maxRows {
				truncated = true
				break
			}
			dest := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range dest {
				ptrs[i] = &dest[i]
			}
			if err = rows.Scan(ptrs...); err != nil {
				return v1.SQLQueryRes{}, err
			}
			rowMap := make(map[string]any, len(cols))
			for i, name := range cols {
				dbType := ""
				if i < len(colTypes) && colTypes[i] != nil {
					dbType = strings.ToUpper(colTypes[i].DatabaseTypeName())
				}
				rowMap[name] = normalizePGValue(dest[i], dbType)
			}
			outRows = append(outRows, rowMap)
		}
		if err = rows.Err(); err != nil {
			return v1.SQLQueryRes{}, err
		}
		return v1.SQLQueryRes{
			Columns:      cols,
			Rows:         outRows,
			RowsAffected: int64(len(outRows)),
			Truncated:    truncated,
		}, nil
	}

	execRes, err := exec.ExecContext(ctx, rawSQL, params...)
	if err != nil {
		return v1.SQLQueryRes{}, err
	}
	affected, _ := execRes.RowsAffected()
	return v1.SQLQueryRes{
		Columns:      []string{},
		Rows:         []map[string]any{},
		RowsAffected: affected,
		Truncated:    false,
	}, nil
}

// normalizePGValue 将 lib/pq 扫描出的动态值转换为友好的 JSON 值，避免 JSONB/NUMERIC/TEXT 变成 base64。
func normalizePGValue(v any, dbType string) any {
	switch x := v.(type) {
	case nil:
		return nil
	case time.Time:
		return x.Format(time.RFC3339Nano)
	case []byte:
		switch dbType {
		case "JSON", "JSONB":
			var parsed any
			if err := json.Unmarshal(x, &parsed); err == nil {
				return parsed
			}
			return string(x)
		case "NUMERIC", "DECIMAL":
			s := string(x)
			if _, err := strconv.ParseFloat(s, 64); err == nil {
				return json.Number(s)
			}
			return s
		case "BYTEA":
			return x
		default:
			if utf8.Valid(x) {
				return string(x)
			}
			return x
		}
	default:
		return x
	}
}

// validateSingleSQLStatement 剥离字面量与注释后校验单条语句约束和危险会话指令拦截。
func validateSingleSQLStatement(rawSQL string) (string, error) {
	trimmed := strings.TrimSpace(rawSQL)
	if trimmed == "" {
		return "", gerror.NewCode(gcode.CodeValidationFailed, "sql 不能为空")
	}
	stripped := strings.TrimSpace(stripSQLLiteralsAndComments(trimmed))
	stripped = strings.TrimRight(stripped, "; \t\r\n")
	if stripped == "" {
		return "", gerror.NewCode(gcode.CodeValidationFailed, "sql 不包含可执行语句")
	}
	if strings.Contains(stripped, ";") {
		return "", gerror.NewCode(gcode.CodeValidationFailed, "单条 sql 不允许多语句拼接，请改用 /data/v1/sql/batch")
	}
	for _, re := range forbiddenSQLPatterns {
		if re.MatchString(stripped) {
			return "", gerror.NewCode(gcode.CodeNotAuthorized, "SQL 包含禁止执行的会话权限或系统指令")
		}
	}
	return stripped, nil
}

func isPureReadOnlySelect(strippedSQL string) bool {
	upper := strings.ToUpper(strings.TrimSpace(strippedSQL))
	if !(strings.HasPrefix(upper, "SELECT ") || strings.HasPrefix(upper, "SELECT\n") || strings.HasPrefix(upper, "SELECT\t") || strings.HasPrefix(upper, "WITH ")) {
		return false
	}
	return !writeKeywordRe.MatchString(strippedSQL)
}

func expectsResultRows(strippedSQL string) bool {
	upper := strings.ToUpper(strings.TrimSpace(strippedSQL))
	for _, prefix := range []string{"SELECT", "WITH", "VALUES", "TABLE", "SHOW", "EXPLAIN"} {
		if upper == prefix || strings.HasPrefix(upper, prefix+" ") || strings.HasPrefix(upper, prefix+"\n") || strings.HasPrefix(upper, prefix+"\t") || strings.HasPrefix(upper, prefix+"(") {
			return true
		}
	}
	return returningClauseRe.MatchString(strippedSQL)
}

// stripSQLLiteralsAndComments 词法级剥离单/双引号字面量、美元符引用块与 SQL 注释，避免误判字符串中的分号或关键字。
func stripSQLLiteralsAndComments(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	n := len(s)
	for i := 0; i < n; {
		// 单行注释 -- ...
		if s[i] == '-' && i+1 < n && s[i+1] == '-' {
			i += 2
			for i < n && s[i] != '\n' {
				i++
			}
			b.WriteByte(' ')
			continue
		}
		// 块注释 /* ... */
		if s[i] == '/' && i+1 < n && s[i+1] == '*' {
			i += 2
			for i+1 < n && !(s[i] == '*' && s[i+1] == '/') {
				i++
			}
			if i+1 < n {
				i += 2
			}
			b.WriteByte(' ')
			continue
		}
		// 单引号字符串 '...'
		if s[i] == '\'' {
			i++
			for i < n {
				if s[i] == '\'' {
					if i+1 < n && s[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			b.WriteString("''")
			continue
		}
		// 双引号标识符 "..."
		if s[i] == '"' {
			i++
			for i < n {
				if s[i] == '"' {
					if i+1 < n && s[i+1] == '"' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			b.WriteString(`""`)
			continue
		}
		// PostgreSQL 美元引用 $$...$$ 或 $tag$...$tag$
		if s[i] == '$' {
			if tag, ok := matchDollarTag(s[i:]); ok {
				i += len(tag)
				endIdx := strings.Index(s[i:], tag)
				if endIdx >= 0 {
					i += endIdx + len(tag)
				} else {
					i = n
				}
				b.WriteString("''")
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func matchDollarTag(s string) (string, bool) {
	if len(s) < 2 || s[0] != '$' {
		return "", false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c == '$' {
			return s[:i+1], true
		}
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
		if !isAlphaNum || (i == 1 && c >= '0' && c <= '9') {
			return "", false
		}
	}
	return "", false
}

func loadAppForSQL(ctx context.Context, appID int64) (*entity.Apps, error) {
	now := time.Now()
	appSQLCacheMu.RLock()
	if ent, ok := appSQLCache[appID]; ok && ent.app != nil && now.Sub(ent.cachedAt) < appSQLCacheTTL {
		cp := *ent.app
		appSQLCacheMu.RUnlock()
		return &cp, nil
	}
	appSQLCacheMu.RUnlock()

	var appRec *entity.Apps
	err := dao.Apps.Ctx(ctx).Where(do.Apps{Id: appID}).Scan(&appRec)
	if err != nil {
		return nil, gerror.Wrap(err, "加载应用数据库配置失败")
	}
	if appRec == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "应用不存在")
	}
	cp := *appRec
	appSQLCacheMu.Lock()
	appSQLCache[appID] = appSQLCacheEntry{app: &cp, cachedAt: now}
	appSQLCacheMu.Unlock()
	return appRec, nil
}

func acquireAppSQLSlot(ctx context.Context, appID int64) (func(), error) {
	maxConc := sqlMaxConcurrency()
	appSQLSemMu.Lock()
	sem, ok := appSQLSemPool[appID]
	if !ok || cap(sem) != maxConc {
		sem = make(chan struct{}, maxConc)
		appSQLSemPool[appID] = sem
	}
	appSQLSemMu.Unlock()

	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	case <-ctx.Done():
		return nil, gerror.NewCode(gcode.CodeOperationFailed, "等待数据库并发槽位超时")
	default:
		return nil, gerror.NewCodef(gcode.CodeOperationFailed, "当前应用 SQL 并发数已达上限（最大 %d），请稍后重试", maxConc)
	}
}

func sqlTimeoutMs() int {
	if raw := strings.TrimSpace(os.Getenv("FNDECK_SQL_TIMEOUT_MS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 500 && n <= maxSQLTimeoutMs {
			return n
		}
	}
	return defaultSQLTimeoutMs
}

func sqlMaxRows() int {
	if raw := strings.TrimSpace(os.Getenv("FNDECK_SQL_MAX_ROWS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 10000 {
			return n
		}
	}
	return defaultSQLMaxRows
}

func sqlMaxConcurrency() int {
	if raw := strings.TrimSpace(os.Getenv("FNDECK_SQL_MAX_CONCURRENCY")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 100 {
			return n
		}
	}
	return defaultSQLMaxConcurrency
}
