package app

import "testing"

func TestValidateUserEnvKey(t *testing.T) {
	blocked := []string{
		"",
		"PORT",
		"port",
		"FNDECK_DATA_TOKEN",
		"FNDECK_ARTIFACT_URL",
		"FNDECK_CODE_DIR",
		"FNDECK_PG_HOST",
		"FNDECK_PG_PASSWORD",
		"DATABASE_URL",
		"LD_PRELOAD",
		"LD_LIBRARY_PATH",
		"NODE_OPTIONS",
		"PYTHONPATH",
		"PATH",
		"HOME",
		"123ABC",
		"BAD=KEY",
		"BAD KEY",
	}
	for _, k := range blocked {
		if err := ValidateUserEnvKey(k); err == nil {
			t.Fatalf("预期拒绝非法或保留环境变量键 %q，但被放行", k)
		}
	}

	allowed := []string{
		"OPENAI_API_KEY",
		"APP_ENV",
		"_CUSTOM_FLAG_1",
		"WECHAT_APP_SECRET",
	}
	for _, k := range allowed {
		if err := ValidateUserEnvKey(k); err != nil {
			t.Fatalf("预期放行合法业务环境变量键 %q，但报错: %v", k, err)
		}
	}
}
