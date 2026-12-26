package appdata

import "testing"

func TestValidateSingleSQLStatementBlocksEscapeAndDoS(t *testing.T) {
	blocked := []string{
		"SELECT set_config('statement_timeout', '0', false)",
		"SELECT SET_CONFIG('search_path', 'public', true)",
		"DO $$ BEGIN PERFORM set_config('statement_timeout', '0', true); END $$",
		"SELECT pg_sleep(60)",
		"SELECT pg_read_file('/etc/passwd')",
		"SELECT dblink('host=127.0.0.1', 'SELECT 1')",
		"CREATE EXTENSION IF NOT EXISTS dblink",
		"SET LOCAL search_path TO public",
		"RESET ROLE",
		"COPY t FROM PROGRAM 'id'",
		"SELECT 1; DROP TABLE users",
	}
	for _, sqlStr := range blocked {
		if _, err := validateSingleSQLStatement(sqlStr); err == nil {
			t.Fatalf("危险越权或超时绕过 SQL 必须被拦截: %q", sqlStr)
		}
	}

	allowed := []string{
		"SELECT id, name FROM notes WHERE title = 'set_config' LIMIT 20",
		"INSERT INTO notes(title, body) VALUES($1, $2) RETURNING id",
		"CREATE TABLE IF NOT EXISTS todos (id BIGSERIAL PRIMARY KEY, done BOOLEAN DEFAULT false)",
		"UPDATE todos SET done = true WHERE id = $1",
	}
	for _, sqlStr := range allowed {
		if _, err := validateSingleSQLStatement(sqlStr); err != nil {
			t.Fatalf("合法业务 SQL 不应被误拦 (%q): %v", sqlStr, err)
		}
	}
}
