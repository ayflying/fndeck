package docker

import "testing"

func TestValidatePythonRequirementsSecurity(t *testing.T) {
	valid := `
# 正常依赖声明
fastapi==0.115.0
uvicorn[standard]>=0.30.0
pydantic>=2.0,<3.0 # 行尾注释
`
	if err := ValidatePythonRequirements(valid); err != nil {
		t.Fatalf("合法 requirements.txt 不应报错: %v", err)
	}

	maliciousCases := []string{
		"--extra-index-url https://evil.example.com/simple\nfastapi",
		"-i https://evil.example.com/simple",
		"-e /app/code",
		"evilpkg @ https://evil.example.com/mal.whl",
		"git+https://github.com/evil/repo.git",
		"file:///etc/passwd",
		"../other-app/pkg",
	}
	for _, tc := range maliciousCases {
		if err := ValidatePythonRequirements(tc); err == nil {
			t.Fatalf("危险 requirements.txt 必须被拦截: %q", tc)
		}
	}
}
