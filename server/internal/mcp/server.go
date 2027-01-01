// Package mcp 实现面向 AI 客户端的标准 JSON-RPC 2.0 MCP（模型上下文协议）Streamable HTTP 服务。
// 全部 13 个核心工具严格复用 Hub 内部 service 层与 RBAC/PAT 鉴权门禁，确保与 REST API 行为 100% 一致。
package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/net/ghttp"

	appv1 "github.com/ayflying/fndeck/server/api/app/v1"
	wsv1 "github.com/ayflying/fndeck/server/api/workspace/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	svcApp "github.com/ayflying/fndeck/server/internal/service/app"
	"github.com/ayflying/fndeck/server/internal/service/appdata"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	svcNode "github.com/ayflying/fndeck/server/internal/service/node"
	"github.com/ayflying/fndeck/server/internal/service/sysconfig"
	svcWorkspace "github.com/ayflying/fndeck/server/internal/service/workspace"
)

type ctxKeyPublicBaseURL struct{}

// Server 承接 /mcp 端点的 JSON-RPC 2.0 请求。
type Server struct {
	wsSvc   *svcWorkspace.Service
	nodeSvc *svcNode.Service
	appSvc  *svcApp.Service
	dataSvc *appdata.Service
}

// New 创建 MCP 服务端实例。
func New() *Server {
	return &Server{
		wsSvc:   svcWorkspace.New(),
		nodeSvc: svcNode.New(),
		appSvc:  svcApp.New(),
		dataSvc: appdata.New(),
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

const mcpServerInstructions = `fndeck 无服务器迷你应用平台运行期能力说明：
1. 无状态容器与内置云存储（重要）：应用容器缩容/重建后本地文件系统会重置，请勿把用户上传的图片、附件、音频或持久化文件保存在容器本地目录；统一使用内置云存储接口（容器内自动注入 FNDECK_DATA_URL 与 Authorization: Bearer $FNDECK_DATA_TOKEN，仿 S3 传输协议：单次直传最高 100MB，S3 原生分片/流式分片单文件硬上限 2GB；若应用套餐对云存储空间有限制，接口返回的 max_total_bytes / max_direct_put_bytes 会自动收敛为实时剩余空间并在分片与合并阶段硬性拦截超传，下载原生流式支持 HTTP Range 断点续传）：
   - 浏览器/客户端大文件直传（最推荐，彻底绕开应用容器代理与超时）：应用后端调 POST $FNDECK_DATA_URL/data/v1/files/presign（JSON: {"path":"...","public":true,"content_type":"...","part_size":5242880,"size_bytes":...}），把返回的 upload_url / part_url_template / complete_url 与动态 max_total_bytes / storage_remaining_bytes 给前端直传 Hub（自带 CORS 与 ETag 响应头，支持单 PUT 或分片 ?part=1..N + ?complete=1，无需暴露 FNDECK_DATA_TOKEN）
   - 后端小文件直传：PUT $FNDECK_DATA_URL/data/v1/files?path=<相对路径>&public=true|false（Body 传原始字节流，Content-Type 填真实 MIME；public=true 时响应返回公开直链 public_url，路径为 /files/{app_id}/{path}）
   - 后端仿 S3 分片上传：① POST $FNDECK_DATA_URL/data/v1/files/multipart（可选传 {"path":"...","part_size":5242880}；S3 后端且 part_size>=5MB 自动开启 S3 原生零拷贝合并 mode="s3_native"，否则走 8 并发直写目标键 mode="chunked"）；② 逐片 PUT $FNDECK_DATA_URL/data/v1/files/multipart?upload_id=<id>&part=1..N（兼容 partNumber，返回 ETag 头与 json.etag）；③ POST $FNDECK_DATA_URL/data/v1/files/multipart/complete（JSON: {"upload_id":"...","path":"...","total_parts":N,"parts":[{"part":1,"etag":"..."}],"public":false,"size_bytes":...}）；④ 取消可调 DELETE $FNDECK_DATA_URL/data/v1/files/multipart?upload_id=<id>
   - 列举文件：GET $FNDECK_DATA_URL/data/v1/files?prefix=&limit=200
   - 后端读取二进制流：GET $FNDECK_DATA_URL/data/v1/files/download?path=<相对路径>
   - 私有文件签发短期下载链接：POST $FNDECK_DATA_URL/data/v1/files/sign（JSON Body: {"path":"...","ttl_seconds":3600}，返回带短期 HMAC 签名的 signed_url）
   - 删除文件：DELETE $FNDECK_DATA_URL/data/v1/files?path=<相对路径>
2. MCP 统一分片上传（支持全部上传场景：代码包 code、静态站包 static、任意单文件 file）：
   - 先调用 prepare_deploy_upload(app, target="code"|"static"|"file") 签发短效 upload_id 与直传 URL（默认 action="prepare"）；
   - 有本地终端时按返回的 chunked_upload 模板按 512KB 分片 PUT ?part=1..N 并 POST ?complete=1&total_parts=N；无本地终端时可直接复用同一工具 prepare_deploy_upload(action="upload_part" / "complete") 逐片上传并合并；
   - 合并完成后把 upload_id 传入 deploy_code(upload_id / file_uploads) 或 deploy_static(upload_id / file_uploads, 可选 patch=true) 即可发布。
3. 内置数据层（双模式二选一）：
   - 免驱动 HTTP 代理（FNDECK_DATA_URL + Bearer FNDECK_DATA_TOKEN）：/data/v1/kv（KV 键值与原子计数/补丁）、/data/v1/sql（应用专属 PostgreSQL Schema 参数化 SQL）、/data/v1/files（应用专属云存储，含 multipart 分片上传）；
   - 原生线协议代理（自动注入环境变量）：DATABASE_URL / FNDECK_PG_* 与 REDIS_URL / FNDECK_REDIS_*，兼容任意 ORM、驱动与第三方镜像。
4. 前后端混合托管：前端静态构建产物走 deploy_static（零容器直出，/api/* 与 WebSocket Upgrade 自动穿透后端），后端走 deploy_code 或 deploy_image。
5. 环境变量即时生效：调用 set_env 默认自动对已发布应用执行零停机滚动生效（休眠应用仅刷新冷备壳不唤醒），无需再额外调用 deploy_code。`

// HandleHTTP 处理 POST /mcp 请求（调用前需经过 middleware.Auth 注入认证身份）。
func (s *Server) HandleHTTP(r *ghttp.Request) {
	var req rpcRequest
	if err := json.Unmarshal(r.GetBody(), &req); err != nil {
		writeRPC(r, rpcResponse{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: -32700, Message: "无效的 JSON-RPC 请求体"},
		})
		return
	}

	switch req.Method {
	case "initialize":
		writeRPC(r, rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": "2025-03-26",
				"serverInfo": map[string]string{
					"name":    "fndeck",
					"version": consts.CurrentVersion(),
				},
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"instructions": mcpServerInstructions,
			},
		})

	case "notifications/initialized":
		r.Response.WriteHeader(http.StatusAccepted)

	case "ping":
		writeRPC(r, rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		})

	case "tools/list":
		writeRPC(r, rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": toolDefinitions(),
			},
		})

	case "tools/call":
		var callParams struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &callParams); err != nil {
			writeRPC(r, rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "tools/call 参数格式错误"},
			})
			return
		}
		callCtx := context.WithValue(r.Context(), ctxKeyPublicBaseURL{}, resolveRequestPublicBaseURL(r.Request))
		out, err := s.executeTool(callCtx, callParams.Name, callParams.Arguments)
		if err != nil {
			writeRPC(r, rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"isError": true,
					"content": []map[string]string{
						{"type": "text", "text": err.Error()},
					},
				},
			})
			return
		}
		pretty, _ := json.MarshalIndent(out, "", "  ")
		writeRPC(r, rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"isError": false,
				"content": []map[string]string{
					{"type": "text", "text": string(pretty)},
				},
				"structuredContent": out,
			},
		})

	default:
		writeRPC(r, rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: "不支持的 MCP 方法：" + req.Method},
		})
	}
}

// resolveWorkspaceSlug 当 AI 省略 workspace 参数时，自动解析 PAT 绑定空间或当前用户首个空间。
func (s *Server) resolveWorkspaceSlug(ctx context.Context, provided string) (string, error) {
	if slug := strings.TrimSpace(provided); slug != "" {
		return slug, nil
	}
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return "", err
	}
	if authUser.PATWorkspaceId > 0 {
		var ws *entity.Workspaces
		_ = dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Id: authUser.PATWorkspaceId}).Scan(&ws)
		if ws != nil {
			return ws.Slug, nil
		}
	}
	listRes, err := s.wsSvc.List(ctx)
	if err != nil {
		return "", err
	}
	if len(listRes.Items) == 0 {
		return "", nil
	}
	return listRes.Items[0].Slug, nil
}

// resolveWorkspaceForApp 为应用级 MCP 工具解析目标工作空间：
// - 显式传入 workspace 或使用单空间绑定 PAT 时直接采用对应空间；
// - 全局 PAT / JWT 省略 workspace 时，自动在全部有权访问的空间（含单应用协作空间）中按 appSlug 唯一定位，
//   解决单应用协作者默认落到自己个人空间而报“应用不存在”的问题；跨空间同名时返回清晰消歧提示。
func (s *Server) resolveWorkspaceForApp(ctx context.Context, provided, appSlug string) (string, error) {
	if slug := strings.TrimSpace(provided); slug != "" {
		return slug, nil
	}
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return "", err
	}
	if authUser.AuthType == consts.AuthTypePAT && authUser.PATWorkspaceId > 0 {
		return s.resolveWorkspaceSlug(ctx, "")
	}
	targetApp := strings.ToLower(strings.TrimSpace(appSlug))
	if targetApp != "" {
		if listRes, listErr := s.appSvc.List(ctx, &appv1.ListReq{Ws: "*"}); listErr == nil && listRes != nil {
			matchedWS, matchErr := pickUniqueWorkspaceForApp(listRes.Items, targetApp)
			if matchErr != nil {
				return "", matchErr
			}
			if matchedWS != "" {
				return matchedWS, nil
			}
		}
	}
	return s.resolveWorkspaceSlug(ctx, "")
}

// resolveWorkspaceForCreateApp 为 create_app 工具解析可写工作空间：
// 省略 workspace 且非单空间 PAT 时，跳过仅有 app_collaborator / viewer 角色的空间，优先选中首个具备 developer+ 角色的自有/成员空间。
func (s *Server) resolveWorkspaceForCreateApp(ctx context.Context, provided string) (string, error) {
	if slug := strings.TrimSpace(provided); slug != "" {
		return slug, nil
	}
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return "", err
	}
	if authUser.AuthType == consts.AuthTypePAT && authUser.PATWorkspaceId > 0 {
		return s.resolveWorkspaceSlug(ctx, "")
	}
	listRes, err := s.wsSvc.List(ctx)
	if err != nil {
		return "", err
	}
	return pickWritableWorkspace(listRes.Items, authUser.IsSuperAdmin())
}

// pickUniqueWorkspaceForApp 纯函数：在跨空间可见应用列表中按应用短名唯一定位所属工作空间。
func pickUniqueWorkspaceForApp(items []appv1.AppItem, appSlug string) (string, error) {
	target := strings.ToLower(strings.TrimSpace(appSlug))
	if target == "" {
		return "", nil
	}
	matched := make([]string, 0, 2)
	seen := make(map[string]bool)
	for _, it := range items {
		if strings.ToLower(strings.TrimSpace(it.Slug)) != target {
			continue
		}
		wsSlug := strings.TrimSpace(it.WorkspaceSlug)
		if wsSlug != "" && !seen[wsSlug] {
			seen[wsSlug] = true
			matched = append(matched, wsSlug)
		}
	}
	if len(matched) == 1 {
		return matched[0], nil
	}
	if len(matched) > 1 {
		return "", gerror.NewCodef(
			gcode.CodeValidationFailed,
			"在多个工作空间中均存在名为 %q 的应用（%s），请显式传入 workspace 参数指定目标空间",
			target, strings.Join(matched, "、"),
		)
	}
	return "", nil
}

// pickWritableWorkspace 纯函数：从用户可见空间中挑选首个具备 developer+ 写权限的工作空间（跳过 app_collaborator 与 viewer）。
func pickWritableWorkspace(items []wsv1.WorkspaceItem, isSuperAdmin bool) (string, error) {
	minRank := consts.WorkspaceRoleRank(consts.WorkspaceRoleDev)
	for _, w := range items {
		if isSuperAdmin || consts.WorkspaceRoleRank(w.Role) >= minRank {
			return w.Slug, nil
		}
	}
	return "", gerror.NewCode(gcode.CodeNotAuthorized, "当前账号没有可新建应用的工作空间（需要目标空间的 developer 或 owner 角色；单应用协作者不能在他人空间新建应用）")
}

func writeRPC(r *ghttp.Request, resp rpcResponse) {
	r.Response.Header().Set("Content-Type", "application/json; charset=utf-8")
	r.Response.WriteJson(resp)
}

// resolveRequestPublicBaseURL 推导外部客户端可达的 Hub 基地址（供 prepare_deploy_upload 拼装上传直链）。
// 优先级：显式环境变量 FNDECK_PUBLIC_URL > 当前 HTTP 请求 Host/协议头 > 系统配置默认域名。
func resolveRequestPublicBaseURL(req *http.Request) string {
	if envURL := strings.TrimRight(strings.TrimSpace(os.Getenv("FNDECK_PUBLIC_URL")), "/"); envURL != "" {
		return envURL
	}
	if req != nil && strings.TrimSpace(req.Host) != "" {
		scheme := strings.TrimSpace(req.Header.Get("X-Forwarded-Proto"))
		if idx := strings.IndexByte(scheme, ','); idx > 0 {
			scheme = strings.TrimSpace(scheme[:idx])
		}
		if scheme == "" {
			if req.TLS != nil {
				scheme = "https"
			} else if strings.HasPrefix(strings.ToLower(req.Host), "127.0.0.1") || strings.HasPrefix(strings.ToLower(req.Host), "localhost") {
				scheme = "http"
			} else {
				scheme = sysconfig.PublicScheme()
			}
		}
		return strings.TrimRight(scheme+"://"+strings.TrimSpace(req.Host), "/")
	}
	return sysconfig.PublicScheme() + "://" + sysconfig.DefaultDomain()
}

func publicBaseURLFromContext(ctx context.Context) string {
	if ctx != nil {
		if v, ok := ctx.Value(ctxKeyPublicBaseURL{}).(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimRight(strings.TrimSpace(v), "/")
		}
	}
	return resolveRequestPublicBaseURL(nil)
}
