package docker

import (
	"testing"

	"github.com/ayflying/fndeck/server/internal/tunnel"
)

func TestValidateDataContainerSpec_MountPaths(t *testing.T) {
	base := tunnel.DataContainerSpec{
		ContainerName: "fndeck-fndeck_apps_pg19",
		VolumeName:    "fndeck_fndeck_apps_pg19_data",
		Image:         "postgres:19-alpine",
		Ports:         []tunnel.DataPortBinding{{HostPort: 15437, ContainerPort: 5432}},
	}

	// PG 18+/19 官方挂载路径 /var/lib/postgresql 必须放行
	pg19 := base
	pg19.MountPath = "/var/lib/postgresql"
	if err := ValidateDataContainerSpec(pg19); err != nil {
		t.Fatalf("expected PG19 mount path /var/lib/postgresql to pass, got %v", err)
	}

	// 存量 PG 16/17 挂载路径 /var/lib/postgresql/data 继续兼容
	pg16 := base
	pg16.Image = "postgres:16-alpine"
	pg16.MountPath = "/var/lib/postgresql/data"
	if err := ValidateDataContainerSpec(pg16); err != nil {
		t.Fatalf("expected PG16 mount path /var/lib/postgresql/data to pass, got %v", err)
	}

	// Redis 挂载路径 /data 放行
	redisSpec := base
	redisSpec.Image = "redis:8-alpine"
	redisSpec.MountPath = "/data"
	if err := ValidateDataContainerSpec(redisSpec); err != nil {
		t.Fatalf("expected Redis mount path /data to pass, got %v", err)
	}

	// 任意宿主机/系统敏感路径一律拦截
	bad := base
	bad.MountPath = "/etc"
	if err := ValidateDataContainerSpec(bad); err == nil {
		t.Fatalf("expected unsafe mount path /etc to be rejected")
	}
}
