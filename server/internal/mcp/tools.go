package mcp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	appv1 "github.com/ayflying/fndeck/server/api/app/v1"
	datav1 "github.com/ayflying/fndeck/server/api/data/v1"
	nodev1 "github.com/ayflying/fndeck/server/api/node/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func toolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "list_workspaces",
			"description": "列出当前令牌有权访问的全部工作空间（含空间成员与应用级协作空间），并提示当前令牌是否被限定于单个空间",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			"name":        "list_nodes",
			"description": "查看当前空间有权调度的在线节点池（k3s-knative / docker）与节点健康状态",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"workspace": map[string]any{"type": "string", "description": "可选工作空间 slug"},
				},
			},
		},
		{
			"name":        "list_apps",
			"description": "列出工作空间内已有应用、公网地址、当前状态与运行副本数；全局令牌省略 workspace 或传 \"*\" 时可跨全部有权访问的工作空间（含单应用协作）汇总列出",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"workspace": map[string]any{"type": "string", "description": "可选工作空间 slug；传 \"*\" 或全局令牌留空时聚合列出全部有权访问的应用"},
				},
			},
		},
		{
			"name":        "create_app",
			"description": "在指定工作空间新建免费版迷你应用（仅支持绑定平台免费套餐且强制关闭超额按量，零扣费；受用户组免费应用数量上限约束，付费套餐请在控制台创建）。创建后直接返回公网地址与可选访问令牌，可紧接着调用 deploy_code / deploy_image / deploy_static 发布上线。运行期内置数据与存储能力：① HTTP 代理（免驱动零依赖，FNDECK_DATA_URL + Bearer FNDECK_DATA_TOKEN 调 /data/v1/sql、/data/v1/kv 与内置云存储 /data/v1/files，支持 PUT 上传/GET 列表与下载/POST /sign 签发私有直链/DELETE 删除及 /files/{app_id}/{path} 公开直链，避免把文件存进易失容器本地磁盘）；② 原生 PG/Redis 线协议代理（自动注入 DATABASE_URL + FNDECK_PG_* 与 REDIS_URL + FNDECK_REDIS_*，兼容任意 ORM、驱动与第三方镜像）。",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"slug"},
				"properties": map[string]any{
					"workspace":       map[string]any{"type": "string", "description": "可选工作空间 slug（留空默认选择首个具备开发权限的工作空间；单应用协作者不可在他人空间建应用）"},
					"slug":            map[string]any{"type": "string", "description": "应用短名（2~32 位小写字母、数字或中划线，首尾须为字母或数字，如 score-board）"},
					"pool_slug":       map[string]any{"type": "string", "description": "可选目标节点池 slug（留空自动选择当前空间有权调度的首个在线节点池，可先调 list_nodes 查看）"},
					"mode":            map[string]any{"type": "string", "enum": []string{"code", "image"}, "description": "运行轨道：code（热加载云函数，默认）或 image（自定义 OCI 容器镜像，需具备对应权限）"},
					"runtime":         map[string]any{"type": "string", "enum": []string{"node", "bun", "python"}, "description": "代码运行时（mode=code 时生效，默认 node）"},
					"auth_mode":       map[string]any{"type": "string", "enum": []string{"public", "token"}, "description": "公网访问模式：public（公开，默认）或 token（一次性返回访问令牌）"},
					"enable_postgres": map[string]any{"type": "boolean", "description": "是否同时分配独立 PostgreSQL Schema（默认 false，需所属用户组开通 PG 权限）"},
				},
			},
		},
		{
			"name":        "prepare_deploy_upload",
			"description": "统一分片上传入口，覆盖大体积代码目录（target=code）、前端静态构建产物（target=static）与任意单个大文件/二进制资源（target=file），最大 64MB、有效期 10 分钟、用完即焚、不暴露长期 PAT。通过 action 控制三步流程（默认 prepare，兼容旧调用）：① action=prepare（默认）签发 upload_id 与 HTTP 分片直传 URL（默认推荐 512KB/片，单片最大 8MB、最多 256 片）；② 有终端可直接 HTTP PUT ?part=1..N + POST ?complete=1&total_parts=N，无终端可直接在本工具传 action=upload_part（带 upload_id、part 与 data_base64/data_text）逐片上传（支持乱序与幂等重传）；③ 无终端模式下传 action=complete（带 upload_id、total_parts、可选 sha256）完成服务端校验合并。完成后将 upload_id 传给 deploy_code（upload_id 或 file_uploads）或 deploy_static（upload_id 或 file_uploads）。",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"app", "target"},
				"properties": map[string]any{
					"workspace":   map[string]any{"type": "string", "description": "可选工作空间 slug"},
					"app":         map[string]any{"type": "string", "description": "目标应用 slug"},
					"target":      map[string]any{"type": "string", "enum": []string{"code", "static", "file"}, "description": "上传用途：code（后端代码 .tar.gz/.zip 压缩包）、static（前端静态站点 .tar.gz/.zip 压缩包）或 file（任意单个大文件/二进制资源，供 file_uploads 使用）"},
					"action":      map[string]any{"type": "string", "enum": []string{"prepare", "upload_part", "complete"}, "description": "操作步骤：prepare（默认，签发 upload_id 与分片直传 URL）、upload_part（通过 MCP 直接上传单个分片）、complete（触发服务端分片校验合并并清理临时碎片）"},
					"upload_id":   map[string]any{"type": "string", "description": "action=upload_part / complete 时必填，由 action=prepare 返回的短效上传凭证 ID"},
					"part":        map[string]any{"type": "integer", "description": "action=upload_part 时必填，分片序号（从 1 开始，最大 256）"},
					"data_base64": map[string]any{"type": "string", "description": "action=upload_part 时与 data_text 二选一：该分片原始字节的标准 Base64 编码（推荐原始分片 ≤ 512KB）"},
					"data_text":   map[string]any{"type": "string", "description": "action=upload_part 时与 data_base64 二选一：该分片的 UTF-8 文本内容"},
					"total_parts": map[string]any{"type": "integer", "description": "action=complete 时必填，总分片数量（1..256）"},
					"sha256":      map[string]any{"type": "string", "description": "action=complete 时可选，合并后整包/整文件的 SHA-256 十六进制摘要校验值"},
				},
			},
		},
		{
			"name":        "deploy_code",
			"description": "发布热加载后端代码并秒级上线。支持三种提交方式（可组合）：① 小体量源码（<20KB）直接传 files；② 大体量目录/打包产物请先调 prepare_deploy_upload(target=\"code\") 通过 HTTP 分片直传或同工具 action=upload_part/complete 分片上传 .tar.gz/.zip 后传 upload_id（归档内含 package.json/requirements.txt 时自动识别依赖）；③ 单个大文件/二进制资源可先调 prepare_deploy_upload(target=\"file\") 分片上传后通过 file_uploads 映射合入。前后端混合项目建议前端构建产物走 deploy_static（零容器直出，/api/* 与 WebSocket Upgrade 自动穿透后端）、后端逻辑走 deploy_code。运行期数据与云存储能力：① 免驱动 HTTP 代理（FNDECK_DATA_URL + Bearer FNDECK_DATA_TOKEN）：/data/v1/sql（PG Schema）、/data/v1/kv（KV）、以及应用专属云存储 /data/v1/files（小文件 PUT ?path=&public=true|false，大文件分片走 POST /multipart → PUT /multipart?upload_id=&part= → POST /multipart/complete，GET 列表、GET /download?path= 读取、POST /sign 签发私有直链、DELETE ?path= 删除；容器本地磁盘无状态，图片/附件请存云存储）；② 原生 PG/Redis 协议代理（自动注入 DATABASE_URL / FNDECK_PG_* 与 REDIS_URL / FNDECK_REDIS_*）。源码兼容 Bun/Node 标准 export default { fetch(req, envOrServer, ctx), websocket?: { open, message, close } }（支持 ctx.upgrade(req, { data }) 或 server.upgrade(req, { data })）、Vercel (req,res)、AWS Lambda / SCF 与 Python FastAPI / Flask。",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"app"},
				"properties": map[string]any{
					"workspace":    map[string]any{"type": "string"},
					"app":          map[string]any{"type": "string"},
					"files":        map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": "小体量源码相对路径到内容映射（文本代码直接传原文，二进制资源可传 base64: 前缀并禁止传空 base64:）"},
					"file_uploads": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": "可选：通过 prepare_deploy_upload(target=\"file\") 分片上传并合并完成的单文件映射（相对路径 -> upload_id），可单独使用或与 files/upload_id 合并"},
					"upload_id":    map[string]any{"type": "string", "description": "通过 prepare_deploy_upload(target=\"code\") 分片或直传归档后获得的短效上传 ID（大体积推荐）"},
					"dependencies": map[string]any{"type": "string"},
					"entry":        map[string]any{"type": "string"},
					"note":         map[string]any{"type": "string"},
				},
			},
		},
		{
			"name":        "deploy_image",
			"description": "提交自定义 OCI 容器镜像发布。容器运行期会自动注入平台数据与云存储能力：既可通过原生 PG/Redis 线协议变量（DATABASE_URL、FNDECK_PG_HOST/PORT/USER/PASS/DATABASE/SCHEMA、REDIS_URL、FNDECK_REDIS_HOST/PORT/PASS/DB，兼容任意标准数据库驱动与第三方镜像），也可通过免驱动 HTTP 代理（FNDECK_DATA_URL + Bearer FNDECK_DATA_TOKEN）调用 /data/v1/sql、/data/v1/kv 及应用专属云存储 /data/v1/files（PUT 上传、GET 列举/download、POST /sign 签发私有直链、DELETE 删除，替代易失本地磁盘）。",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"app", "image"},
				"properties": map[string]any{
					"workspace": map[string]any{"type": "string"},
					"app":       map[string]any{"type": "string"},
					"image":       map[string]any{"type": "string"},
					"port":        map[string]any{"type": "integer", "description": "容器主监听端口（默认 8080，未命中路径映射的流量走主端口）"},
					"port_routes": map[string]any{"type": "array", "description": "可选：单容器多端口路径前缀映射（仅纯 Docker 节点生效；静态页面命中优先，未命中则按最长路径前缀转发至对应容器端口）", "items": map[string]any{"type": "object", "required": []string{"path", "port"}, "properties": map[string]any{"path": map[string]any{"type": "string"}, "port": map[string]any{"type": "integer"}}}},
					"command":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"note":        map[string]any{"type": "string"},
				},
			},
		},
		{
			"name":        "set_env",
			"description": "批量新增、更新或删除应用环境变量（值为 null 表示删除；支持 ${FNDECK_PG_HOST}、${FNDECK_PG_PASS}、${FNDECK_REDIS_HOST}、${DATABASE_URL} 等占位符设置别名或拼接格式，系统保留键 PORT、FNDECK_*、DATABASE_URL、REDIS_URL 不可直接覆盖）。默认 apply=true，保存后自动对已发布应用执行零停机滚动生效，无需额外重新 deploy_code。",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"app", "vars"},
				"properties": map[string]any{
					"workspace": map[string]any{"type": "string"},
					"app":       map[string]any{"type": "string"},
					"vars":      map[string]any{"type": "object"},
					"apply":     map[string]any{"type": "boolean", "description": "保存后是否立即对已发布应用零停机滚动生效（默认 true；传 false 仅写库暂不重启）"},
				},
			},
		},
		{
			"name":        "query_kv",
			"description": "查看、写入或删除应用内置 HTTP KV 数据（对应容器内 /data/v1/kv 接口，自动适配 Redis/PG 后端；注：与原生 Redis 线协议代理 REDIS_URL 的独立键空间隔离互不干扰，方便 AI 联调验证持久化结果）",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"app", "action"},
				"properties": map[string]any{
					"workspace":   map[string]any{"type": "string"},
					"app":         map[string]any{"type": "string"},
					"action":      map[string]any{"type": "string", "enum": []string{"list", "get", "set", "delete"}},
					"key":         map[string]any{"type": "string"},
					"prefix":      map[string]any{"type": "string"},
					"value":       map[string]any{"description": "set 操作时的任意 JSON 值"},
					"ttl_seconds": map[string]any{"type": "integer"},
				},
			},
		},
		{
			"name":        "query_app_sql",
			"description": "在应用专属 PostgreSQL 独立 Schema 内执行参数化 SQL（建表、迁移、查询或单事务批处理），走低权限租户角色强隔离；与运行期 HTTP SQL 代理（/data/v1/sql）及原生 PG 线协议代理（DATABASE_URL / FNDECK_PG_*）共享同一独立 Schema 数据",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"app"},
				"properties": map[string]any{
					"workspace":       map[string]any{"type": "string"},
					"app":             map[string]any{"type": "string"},
					"sql":             map[string]any{"type": "string", "description": "单条参数化 PostgreSQL SQL（使用 $1, $2... 占位符）"},
					"params":          map[string]any{"type": "array", "description": "单条 SQL 的位置参数数组"},
					"statements":      map[string]any{"type": "array", "description": "单事务原子执行的语句数组：[{sql, params}]"},
					"enable_postgres": map[string]any{"type": "boolean", "description": "若应用尚未开启独立 PG Schema，设为 true 自动补开"},
				},
			},
		},
		{
			"name":        "get_logs",
			"description": "拉取应用最近运行日志或发版装包日志（自动脱敏密钥，供 AI 自主排障）",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"app"},
				"properties": map[string]any{
					"workspace": map[string]any{"type": "string"},
					"app":       map[string]any{"type": "string"},
					"lines":     map[string]any{"type": "integer"},
					"type":      map[string]any{"type": "string", "enum": []string{"runtime", "build"}},
				},
			},
		},
		{
			"name":        "manage_cron",
			"description": "管理应用定时任务触发器（支持 list / create / update / delete / run，支持标准 5 段 Cron 表达式如 */5 * * * *）",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"app", "action"},
				"properties": map[string]any{
					"workspace":    map[string]any{"type": "string"},
					"app":          map[string]any{"type": "string"},
					"action":       map[string]any{"type": "string", "enum": []string{"list", "create", "update", "delete", "run"}},
					"cron_id":      map[string]any{"type": "integer", "description": "update/delete/run 时必填"},
					"name":         map[string]any{"type": "string"},
					"schedule":     map[string]any{"type": "string", "description": "标准 5 段 Cron，如 */5 * * * * 或 @hourly"},
					"timezone":     map[string]any{"type": "string", "description": "默认 Asia/Shanghai"},
					"http_method":  map[string]any{"type": "string", "enum": []string{"GET", "POST", "PUT", "DELETE"}},
					"target_path":  map[string]any{"type": "string", "description": "触发相对路径，如 /cron/sync"},
					"payload_json": map[string]any{"type": "string"},
					"enabled":      map[string]any{"type": "boolean"},
				},
			},
		},
		{
			"name":        "deploy_static",
			"description": "部署前端静态网页站点（任意 code/image 应用均可零容器托管前端；与后端云函数同域混合部署时，/api/* 与 WebSocket Upgrade 握手自动透传后端，其余路径优先直出静态文件并支持 SPA 回退）。支持三种方式（可组合）：① 少量文本静态页直接传 files；② 前端构建产物目录（如 dist/、含压缩 JS/CSS 或图片/WASM 二进制）请先调 prepare_deploy_upload(target=\"static\") 通过 HTTP 分片直传或同工具 action=upload_part/complete 分片上传 .tar.gz/.zip 后传 upload_id；③ 单个大静态文件可先调 prepare_deploy_upload(target=\"file\") 分片上传后通过 file_uploads 提交（配合 patch=true 可增量替换单个大文件，保留其余已有文件）。",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"app"},
				"properties": map[string]any{
					"workspace":    map[string]any{"type": "string"},
					"app":          map[string]any{"type": "string"},
					"files":        map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": "相对路径到文本或 base64: 前缀二进制映射"},
					"file_uploads": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": "可选：通过 prepare_deploy_upload(target=\"file\") 分片上传并合并完成的单文件映射（相对路径 -> upload_id），可与 files/upload_id 合并或配合 patch=true 增量更新"},
					"upload_id":    map[string]any{"type": "string", "description": "通过 prepare_deploy_upload(target=\"static\") 分片或直传归档后获得的短效上传 ID（构建产物推荐）"},
					"patch":        map[string]any{"type": "boolean", "description": "是否基于当前已生效静态站点增量更新（默认 false 全量发布；true 时仅新增/覆盖 files 与 file_uploads 指定路径，保留其余文件）"},
					"spa_fallback": map[string]any{"type": "boolean", "description": "未命中路径是否回退至 index.html（默认 true）"},
					"note":         map[string]any{"type": "string"},
				},
			},
		},
	}
}

func (s *Server) executeTool(ctx context.Context, name string, rawArgs json.RawMessage) (any, error) {
	if len(rawArgs) == 0 {
		rawArgs = []byte(`{}`)
	}

	switch name {
	case "list_workspaces":
		listRes, err := s.wsSvc.List(ctx)
		if err != nil {
			return nil, err
		}
		out := map[string]any{
			"items": listRes.Items,
		}
		if authUser := bizctx.GetAuthUser(ctx); authUser != nil && authUser.AuthType == consts.AuthTypePAT && authUser.PATWorkspaceId > 0 {
			var boundWS *entity.Workspaces
			_ = dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Id: authUser.PATWorkspaceId}).Scan(&boundWS)
			boundSlug := ""
			if boundWS != nil {
				boundSlug = boundWS.Slug
			}
			out["pat_bound_workspace"] = boundSlug
			out["note"] = "当前 MCP 令牌仅限定作用于工作空间「" + boundSlug + "」；若需操作新建空间或其他空间，请在控制台「空间与访问令牌」中将令牌作用范围切换为「全部空间」或新建跨空间令牌"
		}
		return out, nil

	case "list_nodes":
		var args struct {
			Workspace string `json:"workspace"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		ws, err := s.resolveWorkspaceSlug(ctx, args.Workspace)
		if err != nil {
			return nil, err
		}
		return s.nodeSvc.List(ctx, &nodev1.ListReq{WorkspaceSlug: ws})

	case "list_apps":
		var args struct {
			Workspace string `json:"workspace"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		wsArg := strings.TrimSpace(args.Workspace)
		if wsArg == "" {
			if authUser := bizctx.GetAuthUser(ctx); authUser != nil && (authUser.AuthType != consts.AuthTypePAT || authUser.PATWorkspaceId <= 0) {
				return s.appSvc.List(ctx, &appv1.ListReq{Ws: "*"})
			}
		}
		ws, err := s.resolveWorkspaceSlug(ctx, wsArg)
		if err != nil {
			return nil, err
		}
		return s.appSvc.List(ctx, &appv1.ListReq{Ws: ws})

	case "create_app":
		return s.handleCreateApp(ctx, rawArgs)

	case "prepare_deploy_upload":
		return s.handlePrepareDeployUpload(ctx, rawArgs)

	case "deploy_code":
		var args struct {
			Workspace    string            `json:"workspace"`
			App          string            `json:"app"`
			Files        map[string]string `json:"files"`
			FileUploads  map[string]string `json:"file_uploads"`
			UploadId     string            `json:"upload_id"`
			Dependencies string            `json:"dependencies"`
			Entry        string            `json:"entry"`
			Note         string            `json:"note"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, gerror.Wrap(err, "解析 deploy_code 参数失败")
		}
		ws, err := s.resolveWorkspaceForApp(ctx, args.Workspace, args.App)
		if err != nil {
			return nil, err
		}
		return s.appSvc.DeployCode(ctx, &appv1.DeployCodeReq{
			Ws:           ws,
			App:          args.App,
			Files:        args.Files,
			FileUploads:  args.FileUploads,
			UploadId:     args.UploadId,
			Dependencies: args.Dependencies,
			Entry:        args.Entry,
			Note:         args.Note,
		})

	case "deploy_image":
		var args struct {
			Workspace  string             `json:"workspace"`
			App        string             `json:"app"`
			Image      string             `json:"image"`
			Port       int                `json:"port"`
			PortRoutes []appv1.PortRoute  `json:"port_routes"`
			Command    []string           `json:"command"`
			Note       string             `json:"note"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, gerror.Wrap(err, "解析 deploy_image 参数失败")
		}
		ws, err := s.resolveWorkspaceForApp(ctx, args.Workspace, args.App)
		if err != nil {
			return nil, err
		}
		return s.appSvc.DeployImage(ctx, &appv1.DeployImageReq{
			Ws:         ws,
			App:        args.App,
			Image:      args.Image,
			Port:       args.Port,
			PortRoutes: args.PortRoutes,
			Command:    args.Command,
			Note:       args.Note,
		})

	case "set_env":
		var args struct {
			Workspace string             `json:"workspace"`
			App       string             `json:"app"`
			Vars      map[string]*string `json:"vars"`
			Apply     *bool              `json:"apply"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, gerror.Wrap(err, "解析 set_env 参数失败")
		}
		ws, err := s.resolveWorkspaceForApp(ctx, args.Workspace, args.App)
		if err != nil {
			return nil, err
		}
		return s.appSvc.SetEnv(ctx, &appv1.SetEnvReq{Ws: ws, App: args.App, Vars: args.Vars, Apply: args.Apply})

	case "query_kv":
		return s.handleQueryKV(ctx, rawArgs)

	case "query_app_sql":
		return s.handleQueryAppSQL(ctx, rawArgs)

	case "get_logs":
		var args struct {
			Workspace string `json:"workspace"`
			App       string `json:"app"`
			Lines     int    `json:"lines"`
			Type      string `json:"type"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, gerror.Wrap(err, "解析 get_logs 参数失败")
		}
		ws, err := s.resolveWorkspaceForApp(ctx, args.Workspace, args.App)
		if err != nil {
			return nil, err
		}
		return s.appSvc.Logs(ctx, &appv1.LogsReq{Ws: ws, App: args.App, Lines: args.Lines, Type: args.Type})

	case "manage_cron":
		return s.handleManageCron(ctx, rawArgs)

	case "deploy_static":
		return s.handleDeployStatic(ctx, rawArgs)

	default:
		return nil, gerror.NewCode(gcode.CodeInvalidParameter, "未知 MCP 工具："+name)
	}
}

func (s *Server) handleQueryKV(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Workspace  string          `json:"workspace"`
		App        string          `json:"app"`
		Action     string          `json:"action"`
		Key        string          `json:"key"`
		Prefix     string          `json:"prefix"`
		Value      json.RawMessage `json:"value"`
		TTLSeconds int             `json:"ttl_seconds"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, gerror.Wrap(err, "解析 query_kv 参数失败")
	}
	ws, err := s.resolveWorkspaceForApp(ctx, args.Workspace, args.App)
	if err != nil {
		return nil, err
	}

	action := strings.ToLower(strings.TrimSpace(args.Action))
	minRole := consts.WorkspaceRoleViewer
	scope := consts.ScopeKVRead
	if action == "set" || action == "delete" {
		minRole = consts.WorkspaceRoleDev
		scope = consts.ScopeKVWrite
	}

	_, appRec, _, err := s.appSvc.ResolveAppForInternal(ctx, ws, args.App, minRole, scope)
	if err != nil {
		return nil, err
	}

	switch action {
	case "list":
		items, listErr := s.dataSvc.KVListByApp(ctx, appRec.Id, args.Prefix, 50)
		if listErr != nil {
			return nil, listErr
		}
		return map[string]any{"items": items}, nil
	case "get":
		return s.dataSvc.KVGetByApp(ctx, appRec.Id, args.Key)
	case "set":
		return s.dataSvc.KVPutByApp(ctx, appRec.Id, args.Key, args.Value, args.TTLSeconds)
	case "delete":
		if delErr := s.dataSvc.KVDeleteByApp(ctx, appRec.Id, args.Key); delErr != nil {
			return nil, delErr
		}
		return map[string]any{"deleted": true}, nil
	default:
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "query_kv 仅支持 list / get / set / delete")
	}
}

func (s *Server) handleQueryAppSQL(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Workspace      string                     `json:"workspace"`
		App            string                     `json:"app"`
		Sql            string                     `json:"sql"`
		Params         []any                      `json:"params"`
		Statements     []datav1.SQLBatchStatement `json:"statements"`
		EnablePostgres bool                       `json:"enable_postgres"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, gerror.Wrap(err, "解析 query_app_sql 参数失败")
	}
	wsSlug, err := s.resolveWorkspaceForApp(ctx, args.Workspace, args.App)
	if err != nil {
		return nil, err
	}

	ws, appRec, _, err := s.appSvc.ResolveAppForInternal(ctx, wsSlug, args.App, consts.WorkspaceRoleDev, consts.ScopeSQLWrite)
	if err != nil {
		return nil, err
	}
	if args.EnablePostgres && !appRec.EnablePostgres {
		appRec, err = s.appSvc.EnsurePostgres(ctx, ws.Id, appRec)
		if err != nil {
			return nil, err
		}
	}

	if len(args.Statements) > 0 {
		results, execErr := s.dataSvc.SQLBatchByApp(ctx, appRec, args.Statements)
		if execErr != nil {
			return nil, execErr
		}
		return &datav1.SQLBatchRes{Results: results}, nil
	}
	return s.dataSvc.SQLQueryByApp(ctx, appRec, args.Sql, args.Params)
}

func (s *Server) handleManageCron(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Workspace   string  `json:"workspace"`
		App         string  `json:"app"`
		Action      string  `json:"action"`
		CronId      int64   `json:"cron_id"`
		Name        string  `json:"name"`
		Schedule    string  `json:"schedule"`
		Timezone    string  `json:"timezone"`
		HttpMethod  string  `json:"http_method"`
		TargetPath  string  `json:"target_path"`
		PayloadJson string  `json:"payload_json"`
		Enabled     *bool   `json:"enabled"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, gerror.Wrap(err, "解析 manage_cron 参数失败")
	}
	ws, err := s.resolveWorkspaceForApp(ctx, args.Workspace, args.App)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(args.Action)) {
	case "list":
		return s.appSvc.ListCrons(ctx, &appv1.ListCronsReq{Ws: ws, App: args.App})
	case "create":
		return s.appSvc.CreateCron(ctx, &appv1.CreateCronReq{
			Ws:          ws,
			App:         args.App,
			Name:        args.Name,
			Schedule:    args.Schedule,
			Timezone:    args.Timezone,
			HttpMethod:  args.HttpMethod,
			TargetPath:  args.TargetPath,
			PayloadJson: args.PayloadJson,
			Enabled:     args.Enabled,
		})
	case "update":
		upd := &appv1.UpdateCronReq{Ws: ws, App: args.App, CronId: args.CronId, Enabled: args.Enabled}
		if args.Name != "" {
			upd.Name = &args.Name
		}
		if args.Schedule != "" {
			upd.Schedule = &args.Schedule
		}
		if args.Timezone != "" {
			upd.Timezone = &args.Timezone
		}
		if args.HttpMethod != "" {
			upd.HttpMethod = &args.HttpMethod
		}
		if args.TargetPath != "" {
			upd.TargetPath = &args.TargetPath
		}
		if args.PayloadJson != "" {
			upd.PayloadJson = &args.PayloadJson
		}
		return s.appSvc.UpdateCron(ctx, upd)
	case "delete":
		return s.appSvc.DeleteCron(ctx, &appv1.DeleteCronReq{Ws: ws, App: args.App, CronId: args.CronId})
	case "run":
		return s.appSvc.RunCron(ctx, &appv1.RunCronReq{Ws: ws, App: args.App, CronId: args.CronId})
	default:
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "manage_cron 仅支持 list / create / update / delete / run")
	}
}
