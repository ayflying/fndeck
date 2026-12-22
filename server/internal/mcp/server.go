// Package mcp 实现面向 AI 客户端的标准 JSON-RPC 2.0 MCP（模型上下文协议）Streamable HTTP 服务。
// 全部 12 个核心工具严格复用 Hub 内部 service 层与 RBAC/PAT 鉴权门禁，确保与 REST API 行为 100% 一致。
package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"

	"github.com/gogf/gf/v2/net/ghttp"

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
					"version": "0.1.0",
				},
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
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
