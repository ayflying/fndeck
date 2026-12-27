package app

import (
	"context"
	"net/url"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// ListEndpoints 查询指定应用的跨节点多实例分布与实时容器实例清单，
// 供管理台可视化展示，也供多实例服务发现各健康实例入口。
func (s *Service) ListEndpoints(ctx context.Context, req *v1.ListEndpointsReq) (*v1.ListEndpointsRes, error) {
	_, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeAppsRead)
	if err != nil {
		return nil, err
	}
	return s.BuildEndpointsResponse(ctx, appRec), nil
}

// BuildEndpointsByAppID 供运行期 /data/v1/endpoints 按 FNDECK_DATA_TOKEN 归属应用 ID 查询本应用健康实例分布。
func (s *Service) BuildEndpointsByAppID(ctx context.Context, appID int64) (*v1.ListEndpointsRes, error) {
	var appRec *entity.Apps
	if err := dao.Apps.Ctx(ctx).Where(do.Apps{Id: appID}).Scan(&appRec); err != nil || appRec == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标应用不存在")
	}
	return s.BuildEndpointsResponse(ctx, appRec), nil
}

// BuildEndpointsResponse 按应用记录构建端点发现响应（复用给 /data/v1/endpoints 运行期内部接口）。
func (s *Service) BuildEndpointsResponse(ctx context.Context, appRec *entity.Apps) *v1.ListEndpointsRes {
	strategy := strings.TrimSpace(appRec.RoutingStrategy)
	if strategy == "" {
		strategy = consts.RoutingLeastConn
	}
	return &v1.ListEndpointsRes{
		RoutingStrategy: strategy,
		StickyKey:       appRec.StickyKey,
		Deployments:     s.loadAppDeploymentItems(ctx, appRec.Id),
		GatewayHosts:    s.listOnlineGatewayHosts(ctx),
	}
}

func (s *Service) listOnlineGatewayHosts(ctx context.Context) []string {
	onlineUIDs := tunnel.DefaultGatewayHub().OnlineGatewayUIDs()
	if len(onlineUIDs) == 0 {
		return nil
	}
	seen := make(map[string]struct{})
	out := make([]string, 0, len(onlineUIDs))
	for _, uid := range onlineUIDs {
		effWS, _, _, repPub, _, ok := tunnel.DefaultGatewayHub().EffectiveEndpoint(uid)
		if !ok {
			continue
		}
		candidate := repPub
		if candidate == "" {
			candidate = effWS
		}
		if u, err := url.Parse(candidate); err == nil && u.Hostname() != "" {
			host := u.Hostname()
			if _, dup := seen[host]; !dup {
				seen[host] = struct{}{}
				out = append(out, host)
			}
		}
	}
	return out
}
