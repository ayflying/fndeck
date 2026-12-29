package app

import (
	"strings"
	"testing"
)

func TestInjectPGDirectEnvAndMasking(t *testing.T) {
	dsn := "postgres://fnd_app_2_18:pg_s3cr%23tPass@10.7.107.102:15432/fndeck?search_path=app_2_18&sslmode=require"
	env := make(map[string]string)
	injectPGDirectEnv(env, dsn, "app_2_18")

	want := map[string]string{
		"DATABASE_URL":       dsn,
		"FNDECK_PG_HOST":     "10.7.107.102",
		"FNDECK_PG_PORT":     "15432",
		"FNDECK_PG_USER":     "fnd_app_2_18",
		"FNDECK_PG_PASSWORD": "pg_s3cr#tPass",
		"FNDECK_PG_DATABASE": "fndeck",
		"FNDECK_PG_SCHEMA":   "app_2_18",
		"FNDECK_PG_SSLMODE":  "require",
	}
	for k, w := range want {
		if got := env[k]; got != w {
			t.Fatalf("环境变量 %s 不匹配: got=%q want=%q", k, got, w)
		}
	}

	// 验证默认端口 5432、fallbackSchema 与默认 sslmode=disable
	envDef := make(map[string]string)
	injectPGDirectEnv(envDef, "postgresql://fnd_app_1_5:pg_abc12345@10.7.0.8/appdb", "app_1_5")
	if envDef["FNDECK_PG_PORT"] != "5432" {
		t.Fatalf("缺省端口应为 5432，实际=%q", envDef["FNDECK_PG_PORT"])
	}
	if envDef["FNDECK_PG_SCHEMA"] != "app_1_5" {
		t.Fatalf("fallbackSchema 未生效，实际=%q", envDef["FNDECK_PG_SCHEMA"])
	}
	if envDef["FNDECK_PG_SSLMODE"] != "disable" {
		t.Fatalf("缺省 sslmode 应为 disable，实际=%q", envDef["FNDECK_PG_SSLMODE"])
	}

	// 验证拆散后的密码明文同样能被 maskSecrets 脱敏
	fields, ok := parsePGDirectEnvFields(dsn, "")
	if !ok {
		t.Fatalf("parsePGDirectEnvFields 应解析成功")
	}
	line := "connect err: pgsql:" + fields.User + ":" + fields.Password + "@tcp(10.7.107.102:15432)/fndeck"
	masked := maskSecrets(line, []string{dsn, fields.Password})
	if strings.Contains(masked, fields.Password) {
		t.Fatalf("日志脱敏未隐藏拆散 PG 密码: %q", masked)
	}
}
