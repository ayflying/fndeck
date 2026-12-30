package node

import (
	"context"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/hubjoin"
)

func (c *ControllerV1) IssueHubJoinToken(ctx context.Context, req *v1.IssueHubJoinTokenReq) (res *v1.IssueHubJoinTokenRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if !u.IsSuperAdmin() {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可签发 Hub 集群加入令牌")
	}
	out, err := hubjoin.IssueJoinToken(ctx, u.UserId, hubjoin.IssueJoinTokenInput{
		TTLSec:            req.TtlSec,
		PGHostOverride:    req.PgHostOverride,
		RedisHostOverride: req.RedisHostOverride,
	})
	if err != nil {
		return nil, err
	}
	return &v1.IssueHubJoinTokenRes{
		JoinToken:        out.JoinToken,
		ExpiresAt:        out.ExpiresAt,
		TtlSec:           out.TTLSec,
		BootstrapHubs:    out.BootstrapHubs,
		ExpectedReplicas: out.ExpectedReplicas,
	}, nil
}
