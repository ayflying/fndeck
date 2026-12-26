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
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// ListEndpoints 查询指定应用的跨节点多实例分布、实时容器实例与四层 TCP/UDP 暴露端口，
// 供管理台可视化展示，也供游戏大厅/匹配服发现各健康房间实例入口。
func (s *Service) ListEndpoints(ctx context.Context, req *v1.ListEndpointsReq) (*v1.ListEndpointsRes, error) {
	_, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeAppsRead)
	if err != nil {
		return nil, err
	}
	return s.BuildEndpointsResponse(ctx, appRec), nil
}

// BuildEndpointsByAppID 供运行期 /data/v1/endpoints 按 FNDECK_DATA_TOKEN 归属应用 ID 查询本应用健康实例与四层入口。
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
		Ports:           s.loadAppPortItems(ctx, appRec.Id),
		GatewayHosts:    s.listOnlineGatewayHosts(ctx),
	}
}

// CreatePort 为应用分配并开启一条四层裸 TCP 或 UDP(KCP) 公网端口映射，
// 若应用已有生效版本，自动同步下发到节点并触发边缘网关实时打开监听端口。
func (s *Service) CreatePort(ctx context.Context, req *v1.CreatePortReq) (*v1.CreatePortRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	proto := strings.ToLower(strings.TrimSpace(req.Protocol))
	if proto != consts.ProtocolTCP && proto != consts.ProtocolUDP {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "四层协议仅支持 tcp 或 udp")
	}

	dupCount, err := dao.AppPorts.Ctx(ctx).Where(do.AppPorts{
		AppId:         appRec.Id,
		Protocol:      proto,
		ContainerPort: req.ContainerPort,
	}).Count()
	if err != nil {
		return nil, gerror.Wrap(err, "校验端口映射重复失败")
	}
	if dupCount > 0 {
		return nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "该应用已暴露 %s/%d 端口", strings.ToUpper(proto), req.ContainerPort)
	}

	pubPort := req.PublicPort
	if pubPort > 0 {
		if pubPort < consts.DefaultL4PortMin || pubPort > consts.DefaultL4PortMax {
			return nil, gerror.NewCodef(gcode.CodeValidationFailed, "公网端口必须在平台四层端口池 %d~%d 范围内", consts.DefaultL4PortMin, consts.DefaultL4PortMax)
		}
		usedCount, _ := dao.AppPorts.Ctx(ctx).Where(do.AppPorts{Protocol: proto, PublicPort: pubPort}).Count()
		if usedCount > 0 {
			return nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "公网端口 %s/%d 已被其他应用占用", strings.ToUpper(proto), pubPort)
		}
	} else {
		pubPort, err = allocateFreeL4PublicPort(ctx, proto)
		if err != nil {
			return nil, err
		}
	}

	id, err := dao.AppPorts.Ctx(ctx).Data(do.AppPorts{
		AppId:         appRec.Id,
		Protocol:      proto,
		ContainerPort: req.ContainerPort,
		PublicPort:    pubPort,
		Enabled:       true,
		Note:          strings.TrimSpace(req.Note),
	}).InsertAndGetId()
	if err != nil {
		return nil, gerror.Wrap(err, "保存四层端口映射失败")
	}

	// 若应用已有生效版本，异步重新下发容器以绑定新端口并推送边缘网关打开公网监听
	if appRec.ActiveReleaseId > 0 {
		var rel *entity.AppReleases
		_ = dao.AppReleases.Ctx(ctx).Where(do.AppReleases{Id: appRec.ActiveReleaseId}).Scan(&rel)
		if rel != nil {
			_, _ = s.dispatchReleaseToDeployments(ctx, ws, appRec, rel, nil)
		}
	}
	tunnel.DefaultGatewayHub().ScheduleSnapshotBroadcast()

	audit.Record(ctx, "app.port.create", "app", ws.Slug+"/"+appRec.Slug, map[string]any{
		"protocol":       proto,
		"container_port": req.ContainerPort,
		"public_port":    pubPort,
	})

	return &v1.CreatePortRes{
		Port: v1.AppPortItem{
			Id:            id,
			Protocol:      proto,
			ContainerPort: req.ContainerPort,
			PublicPort:    pubPort,
			Enabled:       true,
			Note:          strings.TrimSpace(req.Note),
		},
	}, nil
}

// DeletePort 移除指定四层端口映射并通知边缘网关即时关闭对应监听端口。
func (s *Service) DeletePort(ctx context.Context, req *v1.DeletePortReq) (*v1.DeletePortRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	var rec *entity.AppPorts
	if err = dao.AppPorts.Ctx(ctx).Where(do.AppPorts{Id: req.PortId, AppId: appRec.Id}).Scan(&rec); err != nil || rec == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标四层端口映射不存在")
	}
	if _, err = dao.AppPorts.Ctx(ctx).Where(do.AppPorts{Id: rec.Id}).Delete(); err != nil {
		return nil, gerror.Wrap(err, "删除四层端口映射失败")
	}
	tunnel.DefaultGatewayHub().ScheduleSnapshotBroadcast()

	audit.Record(ctx, "app.port.delete", "app", ws.Slug+"/"+appRec.Slug, map[string]any{
		"protocol":    rec.Protocol,
		"public_port": rec.PublicPort,
	})
	return &v1.DeletePortRes{Deleted: true}, nil
}

func (s *Service) loadAppPortItems(ctx context.Context, appID int64) []v1.AppPortItem {
	var rows []*entity.AppPorts
	if err := dao.AppPorts.Ctx(ctx).
		Where(do.AppPorts{AppId: appID}).
		OrderAsc(dao.AppPorts.Columns().Id).
		Scan(&rows); err != nil || len(rows) == 0 {
		return nil
	}
	out := make([]v1.AppPortItem, 0, len(rows))
	for _, r := range rows {
		out = append(out, v1.AppPortItem{
			Id:            r.Id,
			Protocol:      r.Protocol,
			ContainerPort: r.ContainerPort,
			PublicPort:    r.PublicPort,
			Enabled:       r.Enabled,
			Note:          r.Note,
		})
	}
	return out
}

func allocateFreeL4PublicPort(ctx context.Context, proto string) (int, error) {
	var rows []*entity.AppPorts
	if err := dao.AppPorts.Ctx(ctx).Where(do.AppPorts{Protocol: proto}).Scan(&rows); err != nil {
		return 0, gerror.Wrap(err, "查询已占用四层端口失败")
	}
	used := make(map[int]struct{}, len(rows))
	for _, r := range rows {
		used[r.PublicPort] = struct{}{}
	}
	for port := consts.DefaultL4PortMin; port <= consts.DefaultL4PortMax; port++ {
		if _, ok := used[port]; !ok {
			return port, nil
		}
	}
	return 0, gerror.NewCode(gcode.CodeOperationFailed, "平台四层端口池已耗尽")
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
