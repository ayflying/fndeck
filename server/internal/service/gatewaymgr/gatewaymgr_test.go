package gatewaymgr

import (
	"context"
	"strings"
	"testing"

	_ "github.com/gogf/gf/contrib/drivers/pgsql/v2"
	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/bootstrap"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
)

func TestGatewayManagerCRUDAndSnapshot(t *testing.T) {
	if node, ok := bootstrap.BuildConfigNodeFromEnv(); ok {
		gdb.SetConfigGroup("default", gdb.ConfigGroup{node})
	} else {
		t.Skip("未配置 GF_DATABASE_DEFAULT_LINK，跳过边缘网关数据库集成测试")
	}
	if _, err := g.DB().GetValue(context.Background(), "SELECT 1"); err != nil {
		t.Skipf("PostgreSQL 不可达，跳过集成测试: %v", err)
	}

	ctx := bizctx.WithAuthUser(context.Background(), &bizctx.AuthUser{
		UserId:     1,
		Username:   "test-superadmin",
		SystemRole: consts.SystemRoleSuperAdmin,
		AuthType:   consts.AuthTypeJWT,
	})

	svc := Default()
	view, token, err := svc.Create(ctx, CreateInput{
		Name:       "集成测试边缘网关",
		Region:     "cn-test",
		PublicUrl:  "https://gw-test.fn.local.test",
		AgentWsUrl: "ws://127.0.0.1:18080/agent/connect",
		PeerUrl:    "http://127.0.0.1:18080",
		Weight:     120,
		MaxAgents:  8,
	})
	if err != nil {
		t.Fatalf("创建边缘网关失败: %v", err)
	}
	t.Cleanup(func() {
		_ = svc.Delete(ctx, view.Id)
	})
	if !strings.HasPrefix(token, consts.GatewayTokenPrefix) || !strings.HasPrefix(view.GatewayUid, "gw-") {
		t.Fatalf("网关 UID 或令牌前缀异常: uid=%s token=%s", view.GatewayUid, token)
	}

	// 验证令牌鉴权成功 & 错令牌拒绝
	meta, draining, err := svc.VerifyGatewayCredentials(ctx, view.GatewayUid, token)
	if err != nil || meta == nil || draining {
		t.Fatalf("合法网关令牌校验失败: meta=%+v draining=%v err=%v", meta, draining, err)
	}
	if _, _, err = svc.VerifyGatewayCredentials(ctx, view.GatewayUid, "fng_wrong_token"); err == nil {
		t.Fatalf("错误网关令牌理应被拒绝")
	}

	// 验证排空切换与快照构建
	updated, err := svc.SetDraining(ctx, view.Id, true)
	if err != nil || !updated.Draining {
		t.Fatalf("切换排空维护状态失败: updated=%+v err=%v", updated, err)
	}
	snap, err := svc.BuildEdgeSnapshot(view.GatewayUid)
	if err != nil || snap == nil || !snap.Draining {
		t.Fatalf("构建边缘快照失败: snap=%+v err=%v", snap, err)
	}

	// 验证令牌重置后旧令牌失效、新令牌生效
	uid, newToken, err := svc.RegenerateToken(ctx, view.Id)
	if err != nil || uid != view.GatewayUid || crypto.SHA256Hex(newToken) == crypto.SHA256Hex(token) {
		t.Fatalf("重置令牌结果异常: uid=%s err=%v", uid, err)
	}
	if _, _, err = svc.VerifyGatewayCredentials(ctx, view.GatewayUid, token); err == nil {
		t.Fatalf("重置后旧令牌理应失效")
	}
	if _, _, err = svc.VerifyGatewayCredentials(ctx, view.GatewayUid, newToken); err != nil {
		t.Fatalf("重置后新令牌理应生效: %v", err)
	}

	// 验证普通用户无权访问
	userCtx := bizctx.WithAuthUser(context.Background(), &bizctx.AuthUser{
		UserId:     2,
		Username:   "normal-user",
		SystemRole: consts.SystemRoleUser,
	})
	if _, err = svc.List(userCtx); err == nil {
		t.Fatalf("普通用户不应有权限列出边缘网关")
	}
}
