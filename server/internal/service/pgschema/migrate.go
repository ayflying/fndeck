package pgschema

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/lib/pq"
)

// MigrateSummary 记录一次独立 PostgreSQL Schema 跨实例搬迁的汇总结果。
type MigrateSummary struct {
	TablesCopied int
	RowsCopied   int64
	EnumsCopied  int
	ViewsCopied  int
}

// GetRoleCanLogin 查询目标 PG 实例中指定专属角色是否存在及其当前 rolcanlogin 状态。
func GetRoleCanLogin(ctx context.Context, sqlDB *sql.DB, roleName string) (canLogin bool, exists bool, err error) {
	if sqlDB == nil || strings.TrimSpace(roleName) == "" {
		return false, false, nil
	}
	if !IsSafeIdentifier(roleName) {
		return false, false, gerror.New("数据库角色标识符不合法")
	}
	err = sqlDB.QueryRowContext(ctx, `SELECT rolcanlogin FROM pg_roles WHERE rolname = $1`, roleName).Scan(&canLogin)
	if err == sql.ErrNoRows {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return canLogin, true, nil
}

// SetRoleLoginOnDB 在已解析的管理连接池上切换应用专属 PG 角色的登录权限；
// 关闭登录时会主动终止该角色残留连接，供数据搬迁冻结窗口与计费欠费/超限自动封号共用。
func SetRoleLoginOnDB(ctx context.Context, sqlDB *sql.DB, roleName string, allowLogin bool) error {
	if sqlDB == nil || strings.TrimSpace(roleName) == "" {
		return nil
	}
	if !IsSafeIdentifier(roleName) {
		return gerror.New("数据库角色标识符不合法")
	}
	if !allowLogin {
		if _, err := sqlDB.ExecContext(ctx, fmt.Sprintf(`ALTER ROLE %s NOLOGIN`, roleName)); err != nil {
			// 若角色尚未存在则忽略
			if !strings.Contains(strings.ToLower(err.Error()), "does not exist") {
				return gerror.Wrap(err, "冻结数据库角色登录失败")
			}
			return nil
		}
		_, _ = sqlDB.ExecContext(ctx,
			`SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename = $1 AND pid <> pg_backend_pid()`,
			roleName,
		)
		return nil
	}
	if _, err := sqlDB.ExecContext(ctx, fmt.Sprintf(`ALTER ROLE %s LOGIN`, roleName)); err != nil {
		if !strings.Contains(strings.ToLower(err.Error()), "does not exist") {
			return gerror.Wrap(err, "恢复数据库角色登录失败")
		}
	}
	return nil
}

// SetRoleLogin 切换应用专属 PG 角色的登录权限；关闭登录时会主动终止该角色残留连接，
// 用于数据搬迁冻结窗口期间防止旧容器经由 DATABASE_URL 继续写入脏数据。
func (s *Service) SetRoleLogin(ctx context.Context, adminDSN, roleName string, allowLogin bool) error {
	if strings.TrimSpace(adminDSN) == "" || strings.TrimSpace(roleName) == "" {
		return nil
	}
	if !IsSafeIdentifier(roleName) {
		return gerror.New("数据库角色标识符不合法")
	}
	sqlDB, err := openAdminPoolForDSN(adminDSN)
	if err != nil {
		return gerror.Wrap(err, "连接 PG 实例切换角色登录状态失败")
	}
	return SetRoleLoginOnDB(ctx, sqlDB, roleName, allowLogin)
}

// DropOnDSN 在指定管理连接串对应的 PG 实例上彻底删除独立 Schema 与专属角色（用于失败回退或切流后清理源实例）。
func (s *Service) DropOnDSN(ctx context.Context, workspaceId, appId int64, schemaName, adminDSN string) error {
	if strings.TrimSpace(schemaName) == "" || strings.TrimSpace(adminDSN) == "" {
		return nil
	}
	roleName := RoleNameForApp(workspaceId, appId)
	if !IsSafeIdentifier(schemaName) || !IsSafeIdentifier(roleName) {
		return gerror.New("待清理的 Schema 或角色标识符不合法")
	}
	sqlDB, err := openAdminPoolForDSN(adminDSN)
	if err != nil {
		return gerror.Wrap(err, "连接目标 PG 实例清理 Schema 失败")
	}
	_, _ = sqlDB.ExecContext(ctx,
		`SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename = $1 AND pid <> pg_backend_pid()`,
		roleName,
	)
	if _, err = sqlDB.ExecContext(ctx, fmt.Sprintf(`DROP SCHEMA IF EXISTS %s CASCADE`, schemaName)); err != nil {
		return gerror.Wrap(err, "清理目标 PG Schema 失败")
	}
	_, _ = sqlDB.ExecContext(ctx, fmt.Sprintf(`DROP OWNED BY %s CASCADE`, roleName))
	if _, err = sqlDB.ExecContext(ctx, fmt.Sprintf(`DROP ROLE IF EXISTS %s`, roleName)); err != nil {
		return gerror.Wrap(err, "清理目标 PG 角色失败")
	}
	return nil
}

// MigrateSchema 采用纯 Go 跨版本（兼容 PG 12–19+ 任意升降级方向）方式，
// 将源 PG 实例指定独立 Schema 内的 ENUM、序列、表结构、全量数据、主键/唯一/检查约束、索引、外键、函数、视图、触发器及序列状态完整复制至目标实例，
// 并将对象所有权授予 targetRoleName，最后逐表做行数强一致性校验。
func (s *Service) MigrateSchema(ctx context.Context, srcAdminDSN, dstAdminDSN, schemaName, targetRoleName string, onProgress func(msg string)) (*MigrateSummary, error) {
	if !IsSafeIdentifier(schemaName) || !IsSafeIdentifier(targetRoleName) {
		return nil, gerror.New("待迁移的 Schema 或角色标识符不合法")
	}
	srcDB, err := openAdminPoolForDSN(srcAdminDSN)
	if err != nil {
		return nil, gerror.Wrap(err, "连接源 PG 实例失败")
	}
	dstDB, err := openAdminPoolForDSN(dstAdminDSN)
	if err != nil {
		return nil, gerror.Wrap(err, "连接目标 PG 实例失败")
	}

	report := func(msg string) {
		if onProgress != nil {
			onProgress(msg)
		}
	}

	summary := &MigrateSummary{}

	// 1. 迁移自定义 ENUM 类型
	enums, err := fetchSchemaEnums(ctx, srcDB, schemaName)
	if err != nil {
		return nil, err
	}
	for _, en := range enums {
		quotedLabels := make([]string, 0, len(en.Labels))
		for _, lbl := range en.Labels {
			quotedLabels = append(quotedLabels, pq.QuoteLiteral(lbl))
		}
		stmt := fmt.Sprintf(`CREATE TYPE %s.%s AS ENUM (%s)`,
			pq.QuoteIdentifier(schemaName), pq.QuoteIdentifier(en.Name), strings.Join(quotedLabels, ", "))
		if _, err = execWithSearchPath(ctx, dstDB, schemaName, stmt); err != nil {
			return nil, gerror.Wrapf(err, "在目标库创建枚举类型 %s 失败", en.Name)
		}
	}
	summary.EnumsCopied = len(enums)

	// 2. 迁移非 IDENTITY 独立序列（先建序列，确保后续建表 DEFAULT nextval(...) 能直接解析）
	seqs, err := fetchStandaloneSequences(ctx, srcDB, schemaName)
	if err != nil {
		return nil, err
	}
	for _, sq := range seqs {
		cycleClause := "NO CYCLE"
		if sq.Cycle {
			cycleClause = "CYCLE"
		}
		stmt := fmt.Sprintf(
			`CREATE SEQUENCE %s.%s INCREMENT BY %d MINVALUE %d MAXVALUE %d START WITH %d CACHE %d %s`,
			pq.QuoteIdentifier(schemaName), pq.QuoteIdentifier(sq.Name),
			sq.Increment, sq.MinValue, sq.MaxValue, sq.StartValue, sq.Cache, cycleClause,
		)
		if _, err = execWithSearchPath(ctx, dstDB, schemaName, stmt); err != nil {
			return nil, gerror.Wrapf(err, "在目标库创建序列 %s 失败", sq.Name)
		}
	}

	// 3. 迁移数据表结构（先不含索引和外键，数据 COPY 完毕后再统一重建以提升速度并避免外键环依赖）
	tables, err := fetchSchemaTables(ctx, srcDB, schemaName)
	if err != nil {
		return nil, err
	}
	report(fmt.Sprintf("源 PG Schema %s 共发现 %d 张数据表，开始同步结构与数据", schemaName, len(tables)))

	for _, tbl := range tables {
		if err = createTableOnTarget(ctx, dstDB, schemaName, tbl); err != nil {
			return nil, err
		}
	}

	// 4. 逐表通过流式查询 + pq.CopyInSchema 高效灌入全量数据
	for idx, tbl := range tables {
		rowsCopied, copyErr := copyTableData(ctx, srcDB, dstDB, schemaName, tbl)
		if copyErr != nil {
			return nil, gerror.Wrapf(copyErr, "迁移数据表 %s 数据失败", tbl.Name)
		}
		summary.TablesCopied++
		summary.RowsCopied += rowsCopied
		report(fmt.Sprintf("已搬迁表 [%d/%d] %s（%d 行）", idx+1, len(tables), tbl.Name, rowsCopied))
	}

	// 5. 迁移主键、唯一约束与 CHECK 约束
	baseCons, err := fetchConstraints(ctx, srcDB, schemaName, false)
	if err != nil {
		return nil, err
	}
	for _, con := range baseCons {
		stmt := fmt.Sprintf(`ALTER TABLE %s.%s ADD CONSTRAINT %s %s`,
			pq.QuoteIdentifier(schemaName), pq.QuoteIdentifier(con.TableName),
			pq.QuoteIdentifier(con.Name), con.Def)
		if _, err = execWithSearchPath(ctx, dstDB, schemaName, stmt); err != nil {
			return nil, gerror.Wrapf(err, "重建约束 %s.%s 失败", con.TableName, con.Name)
		}
	}

	// 6. 迁移非约束普通索引 / 唯一索引 / 表达式索引
	indexDefs, err := fetchNonConstraintIndexes(ctx, srcDB, schemaName)
	if err != nil {
		return nil, err
	}
	for _, idxSQL := range indexDefs {
		if _, err = execWithSearchPath(ctx, dstDB, schemaName, idxSQL); err != nil {
			return nil, gerror.Wrapf(err, "重建索引失败: %s", idxSQL)
		}
	}

	// 7. 迁移外键约束（在所有表、数据与主键/唯一索引就绪后统一创建）
	fkCons, err := fetchConstraints(ctx, srcDB, schemaName, true)
	if err != nil {
		return nil, err
	}
	for _, con := range fkCons {
		stmt := fmt.Sprintf(`ALTER TABLE %s.%s ADD CONSTRAINT %s %s`,
			pq.QuoteIdentifier(schemaName), pq.QuoteIdentifier(con.TableName),
			pq.QuoteIdentifier(con.Name), con.Def)
		if _, err = execWithSearchPath(ctx, dstDB, schemaName, stmt); err != nil {
			return nil, gerror.Wrapf(err, "重建外键约束 %s.%s 失败", con.TableName, con.Name)
		}
	}

	// 8. 迁移自定义函数 / 存储过程
	funcDefs, err := fetchSchemaFunctions(ctx, srcDB, schemaName)
	if err != nil {
		return nil, err
	}
	for _, fnSQL := range funcDefs {
		if err = execFuncDef(ctx, dstDB, schemaName, fnSQL); err != nil {
			return nil, gerror.Wrap(err, "重建数据库函数失败")
		}
	}

	// 9. 迁移视图（多轮拓扑尝试以兼容视图间相互引用）
	views, err := fetchSchemaViews(ctx, srcDB, schemaName)
	if err != nil {
		return nil, err
	}
	if err = createViewsOnTarget(ctx, dstDB, schemaName, views); err != nil {
		return nil, err
	}
	summary.ViewsCopied = len(views)

	// 10. 迁移触发器
	triggerDefs, err := fetchSchemaTriggers(ctx, srcDB, schemaName)
	if err != nil {
		return nil, err
	}
	for _, trigSQL := range triggerDefs {
		if _, err = execWithSearchPath(ctx, dstDB, schemaName, trigSQL); err != nil {
			return nil, gerror.Wrap(err, "重建触发器失败")
		}
	}

	// 11. 还原序列 OWNED BY 归属关系与当前序列值（覆盖 SERIAL 与 IDENTITY 全部序列）
	if err = syncSequenceOwnersAndValues(ctx, srcDB, dstDB, schemaName); err != nil {
		return nil, err
	}

	// 12. 将目标 Schema 内全部对象所有权转移给应用低权限专属角色，保证切流后容器可正常读写和执行 DDL
	if err = transferSchemaOwnership(ctx, dstDB, schemaName, targetRoleName); err != nil {
		return nil, err
	}

	// 13. 严格一致性校验：逐表比对源库与目标库表集合及精确行数
	if err = verifySchemaRowCounts(ctx, srcDB, dstDB, schemaName, tables); err != nil {
		return nil, err
	}
	report(fmt.Sprintf("PG Schema %s 迁移与一致性校验通过（共 %d 张表，%d 行记录）", schemaName, summary.TablesCopied, summary.RowsCopied))
	return summary, nil
}

type pgEnumDef struct {
	Name   string
	Labels []string
}

type pgSeqDef struct {
	Name       string
	StartValue int64
	Increment  int64
	MinValue   int64
	MaxValue   int64
	Cache      int64
	Cycle      bool
}

type pgColumnDef struct {
	Name        string
	DataType    string
	NotNull     bool
	DefaultExpr string
	Identity    string // "" / "a" (ALWAYS) / "d" (BY DEFAULT)
	Generated   string // "" / "s" (STORED)
}

type pgTableDef struct {
	OID     int64
	Name    string
	Columns []pgColumnDef
}

type pgConstraintDef struct {
	TableName string
	Name      string
	Def       string
}

type pgViewDef struct {
	Name string
	Def  string
}

func execWithSearchPath(ctx context.Context, db *sql.DB, schemaName, stmt string) (sql.Result, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err = tx.ExecContext(ctx, fmt.Sprintf(`SET LOCAL search_path TO %s, public`, pq.QuoteIdentifier(schemaName))); err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, stmt)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return res, nil
}

func execFuncDef(ctx context.Context, db *sql.DB, schemaName, fnSQL string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err = tx.ExecContext(ctx, fmt.Sprintf(`SET LOCAL search_path TO %s, public`, pq.QuoteIdentifier(schemaName))); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `SET LOCAL check_function_bodies = off`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, fnSQL); err != nil {
		return err
	}
	return tx.Commit()
}

func fetchSchemaEnums(ctx context.Context, db *sql.DB, schemaName string) ([]pgEnumDef, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT t.typname, e.enumlabel
		FROM pg_type t
		JOIN pg_namespace n ON n.oid = t.typnamespace
		JOIN pg_enum e ON e.enumtypid = t.oid
		WHERE n.nspname = $1 AND t.typtype = 'e'
		ORDER BY t.typname, e.enumsortorder
	`, schemaName)
	if err != nil {
		return nil, gerror.Wrap(err, "读取源库 ENUM 类型定义失败")
	}
	defer rows.Close()

	var out []pgEnumDef
	idxMap := make(map[string]int)
	for rows.Next() {
		var name, label string
		if err = rows.Scan(&name, &label); err != nil {
			return nil, err
		}
		if idx, ok := idxMap[name]; ok {
			out[idx].Labels = append(out[idx].Labels, label)
		} else {
			idxMap[name] = len(out)
			out = append(out, pgEnumDef{Name: name, Labels: []string{label}})
		}
	}
	return out, rows.Err()
}

func fetchStandaloneSequences(ctx context.Context, db *sql.DB, schemaName string) ([]pgSeqDef, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT c.relname, s.seqstart, s.seqincrement, s.seqmin, s.seqmax, s.seqcache, s.seqcycle
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_sequence s ON s.seqrelid = c.oid
		WHERE n.nspname = $1
		  AND c.relkind = 'S'
		  AND NOT EXISTS (
		      SELECT 1 FROM pg_depend d
		      WHERE d.classid = 'pg_class'::regclass
		        AND d.objid = c.oid
		        AND d.deptype = 'i'
		  )
		ORDER BY c.relname
	`, schemaName)
	if err != nil {
		return nil, gerror.Wrap(err, "读取源库独立序列定义失败")
	}
	defer rows.Close()

	var out []pgSeqDef
	for rows.Next() {
		var sq pgSeqDef
		if err = rows.Scan(&sq.Name, &sq.StartValue, &sq.Increment, &sq.MinValue, &sq.MaxValue, &sq.Cache, &sq.Cycle); err != nil {
			return nil, err
		}
		out = append(out, sq)
	}
	return out, rows.Err()
}

func fetchSchemaTables(ctx context.Context, db *sql.DB, schemaName string) ([]pgTableDef, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT c.oid, c.relname
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relkind = 'r'
		ORDER BY c.relname
	`, schemaName)
	if err != nil {
		return nil, gerror.Wrap(err, "读取源库数据表列表失败")
	}
	defer rows.Close()

	var tables []pgTableDef
	for rows.Next() {
		var t pgTableDef
		if err = rows.Scan(&t.OID, &t.Name); err != nil {
			return nil, err
		}
		tables = append(tables, t)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}

	for i := range tables {
		colRows, cErr := db.QueryContext(ctx, `
			SELECT a.attname,
			       format_type(a.atttypid, a.atttypmod) AS data_type,
			       a.attnotnull,
			       COALESCE(pg_get_expr(ad.adbin, ad.adrelid), '') AS default_expr,
			       a.attidentity::text,
			       a.attgenerated::text
			FROM pg_attribute a
			LEFT JOIN pg_attrdef ad ON ad.adrelid = a.attrelid AND ad.adnum = a.attnum
			WHERE a.attrelid = $1 AND a.attnum > 0 AND NOT a.attisdropped
			ORDER BY a.attnum
		`, tables[i].OID)
		if cErr != nil {
			return nil, gerror.Wrapf(cErr, "读取表 %s 字段定义失败", tables[i].Name)
		}
		for colRows.Next() {
			var col pgColumnDef
			if sErr := colRows.Scan(&col.Name, &col.DataType, &col.NotNull, &col.DefaultExpr, &col.Identity, &col.Generated); sErr != nil {
				colRows.Close()
				return nil, sErr
			}
			tables[i].Columns = append(tables[i].Columns, col)
		}
		colRows.Close()
		if err = colRows.Err(); err != nil {
			return nil, err
		}
	}
	return tables, nil
}

func createTableOnTarget(ctx context.Context, dstDB *sql.DB, schemaName string, tbl pgTableDef) error {
	colDefs := make([]string, 0, len(tbl.Columns))
	for _, col := range tbl.Columns {
		var b strings.Builder
		b.WriteString(pq.QuoteIdentifier(col.Name))
		b.WriteByte(' ')
		b.WriteString(col.DataType)
		switch {
		case col.Generated == "s":
			b.WriteString(" GENERATED ALWAYS AS (")
			b.WriteString(col.DefaultExpr)
			b.WriteString(") STORED")
		case col.Identity == "a":
			b.WriteString(" GENERATED ALWAYS AS IDENTITY")
		case col.Identity == "d":
			b.WriteString(" GENERATED BY DEFAULT AS IDENTITY")
		case col.DefaultExpr != "":
			b.WriteString(" DEFAULT ")
			b.WriteString(col.DefaultExpr)
		}
		if col.NotNull {
			b.WriteString(" NOT NULL")
		}
		colDefs = append(colDefs, b.String())
	}
	stmt := fmt.Sprintf(`CREATE TABLE %s.%s (%s)`,
		pq.QuoteIdentifier(schemaName), pq.QuoteIdentifier(tbl.Name), strings.Join(colDefs, ", "))
	if _, err := execWithSearchPath(ctx, dstDB, schemaName, stmt); err != nil {
		return gerror.Wrapf(err, "在目标库创建表 %s 失败", tbl.Name)
	}
	return nil
}

func copyTableData(ctx context.Context, srcDB, dstDB *sql.DB, schemaName string, tbl pgTableDef) (int64, error) {
	copyCols := make([]string, 0, len(tbl.Columns))
	selectExprs := make([]string, 0, len(tbl.Columns))
	for _, col := range tbl.Columns {
		// STORED 生成列由目标库自动计算，禁止显式写入 COPY 列清单
		if col.Generated != "" {
			continue
		}
		copyCols = append(copyCols, col.Name)
		selectExprs = append(selectExprs, pq.QuoteIdentifier(col.Name)+"::text")
	}
	if len(copyCols) == 0 {
		return 0, nil
	}

	// 在源库只读事务内统一 UTC 时区、ISO 日期与 hex bytea 输出，确保文本协议无损往返
	srcTx, err := srcDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, err
	}
	defer func() { _ = srcTx.Rollback() }()
	for _, cfgSQL := range []string{`SET LOCAL TimeZone = 'UTC'`, `SET LOCAL bytea_output = 'hex'`, `SET LOCAL DateStyle = 'ISO, MDY'`} {
		if _, err = srcTx.ExecContext(ctx, cfgSQL); err != nil {
			return 0, err
		}
	}

	query := fmt.Sprintf(`SELECT %s FROM %s.%s`,
		strings.Join(selectExprs, ", "),
		pq.QuoteIdentifier(schemaName),
		pq.QuoteIdentifier(tbl.Name),
	)
	rows, err := srcTx.QueryContext(ctx, query)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	dstTx, err := dstDB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = dstTx.Rollback() }()
	for _, cfgSQL := range []string{
		fmt.Sprintf(`SET LOCAL search_path TO %s, public`, pq.QuoteIdentifier(schemaName)),
		`SET LOCAL TimeZone = 'UTC'`,
		`SET LOCAL DateStyle = 'ISO, MDY'`,
	} {
		if _, err = dstTx.ExecContext(ctx, cfgSQL); err != nil {
			return 0, err
		}
	}

	copyStmt, err := dstTx.PrepareContext(ctx, pq.CopyInSchema(schemaName, tbl.Name, copyCols...))
	if err != nil {
		return 0, err
	}
	defer copyStmt.Close()

	colCount := len(copyCols)
	scanVals := make([]sql.NullString, colCount)
	scanPtrs := make([]any, colCount)
	execArgs := make([]any, colCount)
	for i := range scanVals {
		scanPtrs[i] = &scanVals[i]
	}

	var count int64
	for rows.Next() {
		if err = rows.Scan(scanPtrs...); err != nil {
			return 0, err
		}
		for i, ns := range scanVals {
			if ns.Valid {
				execArgs[i] = ns.String
			} else {
				execArgs[i] = nil
			}
		}
		if _, err = copyStmt.ExecContext(ctx, execArgs...); err != nil {
			return 0, err
		}
		count++
	}
	if err = rows.Err(); err != nil {
		return 0, err
	}
	if _, err = copyStmt.ExecContext(ctx); err != nil {
		return 0, err
	}
	if err = copyStmt.Close(); err != nil {
		return 0, err
	}
	if err = dstTx.Commit(); err != nil {
		return 0, err
	}
	return count, nil
}

func fetchConstraints(ctx context.Context, db *sql.DB, schemaName string, foreignOnly bool) ([]pgConstraintDef, error) {
	filter := `con.contype IN ('p', 'u', 'c')`
	if foreignOnly {
		filter = `con.contype = 'f'`
	}
	rows, err := db.QueryContext(ctx, fmt.Sprintf(`
		SELECT c.relname, con.conname, pg_get_constraintdef(con.oid, true)
		FROM pg_constraint con
		JOIN pg_class c ON c.oid = con.conrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND %s
		ORDER BY CASE con.contype WHEN 'p' THEN 1 WHEN 'u' THEN 2 WHEN 'c' THEN 3 ELSE 4 END, c.relname, con.conname
	`, filter), schemaName)
	if err != nil {
		return nil, gerror.Wrap(err, "读取源库约束定义失败")
	}
	defer rows.Close()

	var out []pgConstraintDef
	for rows.Next() {
		var item pgConstraintDef
		if err = rows.Scan(&item.TableName, &item.Name, &item.Def); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func fetchNonConstraintIndexes(ctx context.Context, db *sql.DB, schemaName string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT pg_get_indexdef(i.indexrelid)
		FROM pg_index i
		JOIN pg_class tbl ON tbl.oid = i.indrelid
		JOIN pg_namespace n ON n.oid = tbl.relnamespace
		LEFT JOIN pg_constraint con ON con.conindid = i.indexrelid
		WHERE n.nspname = $1 AND NOT i.indisprimary AND con.oid IS NULL
		ORDER BY tbl.relname, i.indexrelid
	`, schemaName)
	if err != nil {
		return nil, gerror.Wrap(err, "读取源库索引定义失败")
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var def string
		if err = rows.Scan(&def); err != nil {
			return nil, err
		}
		out = append(out, def)
	}
	return out, rows.Err()
}

func fetchSchemaFunctions(ctx context.Context, db *sql.DB, schemaName string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT pg_get_functiondef(p.oid)
		FROM pg_proc p
		JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE n.nspname = $1 AND p.prokind IN ('f', 'p')
		ORDER BY p.oid
	`, schemaName)
	if err != nil {
		return nil, gerror.Wrap(err, "读取源库函数定义失败")
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var def string
		if err = rows.Scan(&def); err != nil {
			return nil, err
		}
		out = append(out, def)
	}
	return out, rows.Err()
}

func fetchSchemaViews(ctx context.Context, db *sql.DB, schemaName string) ([]pgViewDef, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT c.relname, pg_get_viewdef(c.oid, true)
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relkind = 'v'
		ORDER BY c.oid
	`, schemaName)
	if err != nil {
		return nil, gerror.Wrap(err, "读取源库视图定义失败")
	}
	defer rows.Close()

	var out []pgViewDef
	for rows.Next() {
		var v pgViewDef
		if err = rows.Scan(&v.Name, &v.Def); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func createViewsOnTarget(ctx context.Context, dstDB *sql.DB, schemaName string, views []pgViewDef) error {
	pending := append([]pgViewDef(nil), views...)
	for len(pending) > 0 {
		var next []pgViewDef
		var lastErr error
		progressed := false
		for _, v := range pending {
			stmt := fmt.Sprintf(`CREATE OR REPLACE VIEW %s.%s AS %s`,
				pq.QuoteIdentifier(schemaName), pq.QuoteIdentifier(v.Name), v.Def)
			if _, err := execWithSearchPath(ctx, dstDB, schemaName, stmt); err != nil {
				lastErr = gerror.Wrapf(err, "重建视图 %s 失败", v.Name)
				next = append(next, v)
				continue
			}
			progressed = true
		}
		if !progressed {
			return lastErr
		}
		pending = next
	}
	return nil
}

func fetchSchemaTriggers(ctx context.Context, db *sql.DB, schemaName string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT pg_get_triggerdef(t.oid, true)
		FROM pg_trigger t
		JOIN pg_class c ON c.oid = t.tgrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND NOT t.tgisinternal
		ORDER BY c.relname, t.tgname
	`, schemaName)
	if err != nil {
		return nil, gerror.Wrap(err, "读取源库触发器定义失败")
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var def string
		if err = rows.Scan(&def); err != nil {
			return nil, err
		}
		out = append(out, def)
	}
	return out, rows.Err()
}

func syncSequenceOwnersAndValues(ctx context.Context, srcDB, dstDB *sql.DB, schemaName string) error {
	// 1. 恢复 SERIAL 序列的 OWNED BY 关系
	ownerRows, err := srcDB.QueryContext(ctx, `
		SELECT seq.relname, tbl.relname, att.attname
		FROM pg_depend d
		JOIN pg_class seq ON seq.oid = d.objid AND seq.relkind = 'S'
		JOIN pg_namespace n ON n.oid = seq.relnamespace
		JOIN pg_class tbl ON tbl.oid = d.refobjid AND tbl.relkind = 'r'
		JOIN pg_attribute att ON att.attrelid = tbl.oid AND att.attnum = d.refobjsubid
		WHERE n.nspname = $1 AND d.deptype = 'a'
	`, schemaName)
	if err != nil {
		return gerror.Wrap(err, "读取序列归属关系失败")
	}
	type seqOwner struct{ seq, tbl, col string }
	var owners []seqOwner
	for ownerRows.Next() {
		var o seqOwner
		if err = ownerRows.Scan(&o.seq, &o.tbl, &o.col); err != nil {
			ownerRows.Close()
			return err
		}
		owners = append(owners, o)
	}
	ownerRows.Close()
	for _, o := range owners {
		stmt := fmt.Sprintf(`ALTER SEQUENCE %s.%s OWNED BY %s.%s.%s`,
			pq.QuoteIdentifier(schemaName), pq.QuoteIdentifier(o.seq),
			pq.QuoteIdentifier(schemaName), pq.QuoteIdentifier(o.tbl), pq.QuoteIdentifier(o.col))
		if _, err = dstDB.ExecContext(ctx, stmt); err != nil {
			return gerror.Wrapf(err, "恢复序列 %s 归属字段失败", o.seq)
		}
	}

	// 2. 同步全部序列（含 SERIAL 与 IDENTITY）的当前值与 is_called 状态
	seqRows, err := srcDB.QueryContext(ctx, `
		SELECT c.relname
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relkind = 'S'
		ORDER BY c.relname
	`, schemaName)
	if err != nil {
		return gerror.Wrap(err, "列举源库全部序列失败")
	}
	var seqNames []string
	for seqRows.Next() {
		var name string
		if err = seqRows.Scan(&name); err != nil {
			seqRows.Close()
			return err
		}
		seqNames = append(seqNames, name)
	}
	seqRows.Close()

	for _, name := range seqNames {
		fullIdent := pq.QuoteIdentifier(schemaName) + "." + pq.QuoteIdentifier(name)
		var lastVal int64
		var isCalled bool
		if err = srcDB.QueryRowContext(ctx, fmt.Sprintf(`SELECT last_value, is_called FROM %s`, fullIdent)).Scan(&lastVal, &isCalled); err != nil {
			return gerror.Wrapf(err, "读取序列 %s 当前值失败", name)
		}
		if _, err = dstDB.ExecContext(ctx, `SELECT setval($1::regclass, $2, $3)`, fullIdent, lastVal, isCalled); err != nil {
			return gerror.Wrapf(err, "同步目标库序列 %s 状态失败", name)
		}
	}
	return nil
}

func transferSchemaOwnership(ctx context.Context, dstDB *sql.DB, schemaName, roleName string) error {
	// 使用安全匿名块将目标 Schema 内所有表/视图/独立序列/类型/函数所有权移交给租户专属角色。
	// 注意：PostgreSQL 禁止对已 OWNED BY 表或 IDENTITY 绑定的序列单独执行 ALTER SEQUENCE OWNER TO，
	// 先移交表所有权时 PostgreSQL 会自动联动移交其所属全部序列，随后仅需移交无归属的独立序列。
	block := fmt.Sprintf(`DO $$
	DECLARE r RECORD;
	BEGIN
		FOR r IN SELECT c.relname, c.relkind FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = '%s' AND c.relkind IN ('r','v','m') LOOP
			IF r.relkind = 'v' THEN
				EXECUTE format('ALTER VIEW %%I.%%I OWNER TO %%I', '%s', r.relname, '%s');
			ELSE
				EXECUTE format('ALTER TABLE %%I.%%I OWNER TO %%I', '%s', r.relname, '%s');
			END IF;
		END LOOP;
		FOR r IN SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = '%s' AND c.relkind = 'S' AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype IN ('a','i')) LOOP
			EXECUTE format('ALTER SEQUENCE %%I.%%I OWNER TO %%I', '%s', r.relname, '%s');
		END LOOP;
		FOR r IN SELECT t.typname FROM pg_type t JOIN pg_namespace n ON n.oid = t.typnamespace WHERE n.nspname = '%s' AND t.typtype = 'e' LOOP
			EXECUTE format('ALTER TYPE %%I.%%I OWNER TO %%I', '%s', r.typname, '%s');
		END LOOP;
		FOR r IN SELECT p.oid::regprocedure AS sig FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = '%s' AND p.prokind IN ('f','p') LOOP
			EXECUTE format('ALTER FUNCTION %%s OWNER TO %%I', r.sig, '%s');
		END LOOP;
	END $$;`,
		schemaName,
		schemaName, roleName,
		schemaName, roleName,
		schemaName,
		schemaName, roleName,
		schemaName, schemaName, roleName,
		schemaName, roleName,
	)
	if _, err := dstDB.ExecContext(ctx, block); err != nil {
		return gerror.Wrap(err, "移交目标 Schema 对象所有权给应用角色失败")
	}
	grants := []string{
		fmt.Sprintf(`GRANT ALL PRIVILEGES ON ALL TABLES IN SCHEMA %s TO %s`, schemaName, roleName),
		fmt.Sprintf(`GRANT ALL PRIVILEGES ON ALL SEQUENCES IN SCHEMA %s TO %s`, schemaName, roleName),
		fmt.Sprintf(`GRANT ALL PRIVILEGES ON ALL FUNCTIONS IN SCHEMA %s TO %s`, schemaName, roleName),
	}
	for _, stmt := range grants {
		if _, err := dstDB.ExecContext(ctx, stmt); err != nil {
			return gerror.Wrap(err, "授予应用角色目标 Schema 权限失败")
		}
	}
	return nil
}

func verifySchemaRowCounts(ctx context.Context, srcDB, dstDB *sql.DB, schemaName string, srcTables []pgTableDef) error {
	dstTables, err := fetchSchemaTables(ctx, dstDB, schemaName)
	if err != nil {
		return gerror.Wrap(err, "校验目标库表清单失败")
	}
	if len(dstTables) != len(srcTables) {
		return gerror.Newf("目标库表数量不一致：源库 %d 张，目标库 %d 张", len(srcTables), len(dstTables))
	}
	for _, tbl := range srcTables {
		q := fmt.Sprintf(`SELECT COUNT(*) FROM %s.%s`, pq.QuoteIdentifier(schemaName), pq.QuoteIdentifier(tbl.Name))
		var srcCnt, dstCnt int64
		if err = srcDB.QueryRowContext(ctx, q).Scan(&srcCnt); err != nil {
			return gerror.Wrapf(err, "统计源表 %s 行数失败", tbl.Name)
		}
		if err = dstDB.QueryRowContext(ctx, q).Scan(&dstCnt); err != nil {
			return gerror.Wrapf(err, "统计目标表 %s 行数失败", tbl.Name)
		}
		if srcCnt != dstCnt {
			return gerror.Newf("表 %s 行数校验不一致：源库 %d 行，目标库 %d 行", tbl.Name, srcCnt, dstCnt)
		}
	}
	return nil
}
