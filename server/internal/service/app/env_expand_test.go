package app

import "testing"

func TestExpandUserEnvTemplates(t *testing.T) {
	sys := map[string]string{
		"PORT":               "8080",
		"FNDECK_PG_HOST":     "10.7.166.87",
		"FNDECK_PG_PORT":     "15432",
		"FNDECK_PG_USER":     "fnd_app_1_17",
		"FNDECK_PG_PASS":     "fndat_secret_token",
		"FNDECK_PG_DATABASE": "app_1_17",
		"FNDECK_REDIS_HOST":  "10.7.107.102",
		"FNDECK_REDIS_PORT":  "16379",
		"FNDECK_REDIS_PASS":  "fndat_secret_token",
	}
	user := map[string]string{
		"DB_HOST":                  "${FNDECK_PG_HOST}",
		"GF_DATABASE_DEFAULT_LINK": "pgsql:${FNDECK_PG_USER}:${FNDECK_PG_PASS}@tcp(${FNDECK_PG_HOST}:${FNDECK_PG_PORT})/${FNDECK_PG_DATABASE}",
		"REDIS_ADDR":               "${FNDECK_REDIS_HOST}:${FNDECK_REDIS_PORT}",
		"CHAINED":                  "host=${DB_HOST}",
		"KEEP_UNKNOWN":             "prefix-${NOT_EXISTS}-suffix",
		"ESCAPED_DOLLAR":           "price=$$100-${FNDECK_PG_PORT}",
		"CYCLE_A":                  "${CYCLE_B}",
		"CYCLE_B":                  "${CYCLE_A}",
	}

	got := expandUserEnvTemplates(sys, user)

	if got["DB_HOST"] != "10.7.166.87" {
		t.Fatalf("别名展开失败: got=%q", got["DB_HOST"])
	}
	wantGF := "pgsql:fnd_app_1_17:fndat_secret_token@tcp(10.7.166.87:15432)/app_1_17"
	if got["GF_DATABASE_DEFAULT_LINK"] != wantGF {
		t.Fatalf("自定义拼接展开失败:\n got=%q\nwant=%q", got["GF_DATABASE_DEFAULT_LINK"], wantGF)
	}
	if got["REDIS_ADDR"] != "10.7.107.102:16379" {
		t.Fatalf("Redis 拼接失败: got=%q", got["REDIS_ADDR"])
	}
	if got["CHAINED"] != "host=10.7.166.87" {
		t.Fatalf("链式别名展开失败: got=%q", got["CHAINED"])
	}
	if got["KEEP_UNKNOWN"] != "prefix-${NOT_EXISTS}-suffix" {
		t.Fatalf("未定义变量应原样保留: got=%q", got["KEEP_UNKNOWN"])
	}
	if got["ESCAPED_DOLLAR"] != "price=$100-15432" {
		t.Fatalf("$$ 转义失败: got=%q", got["ESCAPED_DOLLAR"])
	}
	// 自引用环不崩溃且返回有限结果
	if got["CYCLE_A"] == "" || got["CYCLE_B"] == "" {
		t.Fatalf("环引用展开不应为空: a=%q b=%q", got["CYCLE_A"], got["CYCLE_B"])
	}
}
