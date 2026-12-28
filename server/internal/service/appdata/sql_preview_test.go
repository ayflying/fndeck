package appdata

import "testing"

func TestClampPreviewSQLLimit(t *testing.T) {
	cases := []struct {
		name        string
		sql         string
		params      []any
		wantSQL     string
		wantClamped bool
	}{
		{
			name:        "explicit_limit_over_50_clamped",
			sql:         `SELECT * FROM users ORDER BY id DESC LIMIT 500;`,
			wantSQL:     `SELECT * FROM users ORDER BY id DESC LIMIT 50;`,
			wantClamped: true,
		},
		{
			name:        "explicit_limit_under_50_preserved",
			sql:         `SELECT * FROM users LIMIT 20;`,
			wantSQL:     `SELECT * FROM users LIMIT 20;`,
			wantClamped: false,
		},
		{
			name:        "explicit_limit_exact_50_preserved",
			sql:         `SELECT * FROM users LIMIT 50`,
			wantSQL:     `SELECT * FROM users LIMIT 50`,
			wantClamped: false,
		},
		{
			name:        "limit_all_clamped_to_50",
			sql:         `SELECT * FROM orders LIMIT ALL;`,
			wantSQL:     `SELECT * FROM orders LIMIT 50;`,
			wantClamped: true,
		},
		{
			name:        "missing_limit_appends_50",
			sql:         `SELECT id, name FROM players ORDER BY score DESC;`,
			wantSQL:     `SELECT id, name FROM players ORDER BY score DESC LIMIT 50;`,
			wantClamped: true,
		},
		{
			name:        "subquery_limit_untouched_outer_clamped",
			sql:         `SELECT * FROM (SELECT * FROM logs LIMIT 1000) t LIMIT 200`,
			wantSQL:     `SELECT * FROM (SELECT * FROM logs LIMIT 1000) t LIMIT 50`,
			wantClamped: true,
		},
		{
			name:        "subquery_limit_untouched_outer_appended",
			sql:         `SELECT * FROM (SELECT * FROM logs LIMIT 1000) t`,
			wantSQL:     `SELECT * FROM (SELECT * FROM logs LIMIT 1000) t LIMIT 50`,
			wantClamped: true,
		},
		{
			name:        "string_literal_limit_ignored",
			sql:         `SELECT 'LIMIT 999' AS txt FROM users LIMIT 100`,
			wantSQL:     `SELECT 'LIMIT 999' AS txt FROM users LIMIT 50`,
			wantClamped: true,
		},
		{
			name:        "fetch_first_over_50_clamped",
			sql:         `SELECT * FROM items FETCH FIRST 300 ROWS ONLY;`,
			wantSQL:     `SELECT * FROM items FETCH FIRST 50 ROWS ONLY;`,
			wantClamped: true,
		},
		{
			name:        "with_cte_select_clamped",
			sql:         `WITH recent AS (SELECT * FROM events LIMIT 500) SELECT * FROM recent LIMIT 99`,
			wantSQL:     `WITH recent AS (SELECT * FROM events LIMIT 500) SELECT * FROM recent LIMIT 50`,
			wantClamped: true,
		},
		{
			name:        "insert_statement_not_modified",
			sql:         `INSERT INTO users (name) VALUES ('alice') RETURNING id`,
			wantSQL:     `INSERT INTO users (name) VALUES ('alice') RETURNING id`,
			wantClamped: false,
		},
		{
			name:        "create_table_not_modified",
			sql:         `CREATE TABLE t (id SERIAL PRIMARY KEY)`,
			wantSQL:     `CREATE TABLE t (id SERIAL PRIMARY KEY)`,
			wantClamped: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotSQL, _, gotClamped := ClampPreviewSQLLimit(tc.sql, tc.params, WebSQLPreviewMaxRows)
			if gotSQL != tc.wantSQL || gotClamped != tc.wantClamped {
				t.Fatalf("ClampPreviewSQLLimit(%q) = (%q, %v), want (%q, %v)",
					tc.sql, gotSQL, gotClamped, tc.wantSQL, tc.wantClamped)
			}
		})
	}
}

func TestClampPreviewSQLLimitParameterized(t *testing.T) {
	origParams := []any{"alice", 500}
	gotSQL, gotParams, gotClamped := ClampPreviewSQLLimit(`SELECT * FROM scores WHERE name = $1 LIMIT $2`, origParams, WebSQLPreviewMaxRows)
	if !gotClamped {
		t.Fatalf("参数化 LIMIT $2=500 应触发强制封顶")
	}
	if gotSQL != `SELECT * FROM scores WHERE name = $1 LIMIT $2` {
		t.Fatalf("参数化 SQL 文本不应被破坏: %q", gotSQL)
	}
	if gotParams[1] != 50 {
		t.Fatalf("参数副本第 2 项应被封顶为 50，实际=%v", gotParams[1])
	}
	if origParams[1] != 500 {
		t.Fatalf("不应原地修改调用方原始参数切片")
	}
}
