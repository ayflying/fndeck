package datapool

import "testing"

func TestReplaceHostPortInDSN(t *testing.T) {
	cases := []struct {
		name    string
		dsn     string
		oldHost string
		oldPort int
		newHost string
		newPort int
		want    string
	}{
		{
			name:    "替换 PG 连接串中的主机 IP",
			dsn:     "postgres://fndeck_apps:Secret123@10.200.20.1:5435/fndeck_apps?sslmode=disable",
			oldHost: "10.200.20.1",
			oldPort: 5435,
			newHost: "10.7.122.184",
			newPort: 5435,
			want:    "postgres://fndeck_apps:Secret123@10.7.122.184:5435/fndeck_apps?sslmode=disable",
		},
		{
			name:    "替换 Redis 单机连接串中的错误域名",
			dsn:     "redis://:Pass456@fn.yunloli.cn:6380/0",
			oldHost: "fn.yunloli.cn",
			oldPort: 6380,
			newHost: "10.7.122.184",
			newPort: 6380,
			want:    "redis://:Pass456@10.7.122.184:6380/0",
		},
		{
			name:    "仅替换 Redis Cluster 中匹配的目标节点",
			dsn:     "redis://:Pass456@10.7.107.102:6380,redis://:Pass456@10.7.166.87:6380",
			oldHost: "10.7.166.87",
			oldPort: 6380,
			newHost: "192.168.50.243",
			newPort: 6380,
			want:    "redis://:Pass456@10.7.107.102:6380,redis://:Pass456@192.168.50.243:6380",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := replaceHostPortInDSN(tc.dsn, tc.oldHost, tc.oldPort, tc.newHost, tc.newPort)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
