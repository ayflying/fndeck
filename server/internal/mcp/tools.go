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
)

func toolDefinitions() []map[string]any {
	return []map[string]any{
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
			"name":        "create_app",
			"description": "在指定工作空间和节点池创建迷你应用，自动分配泛域名与内置轻量数据层",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"name", "mode", "pool"},
				"properties": map[string]any{
					"workspace":       map[string]any{"type": "string", "description": "可选工作空间 slug（默认使用个人或 PAT 绑定空间）"},
					"name":            map[string]any{"type": "string", "description": "应用短名（小写字母数字连字符）"},
					"mode":            map[string]any{"type": "string", "enum": []string{"code", "image"}},
					"pool":            map[string]any{"type": "string", "description": "目标节点池 slug"},
					"runtime":         map[string]any{"type": "string", "enum": []string{"node", "python"}},
					"auth_mode":       map[string]any{"type": "string", "enum": []string{"public", "token"}},
					"enable_postgres": map[string]any{"type": "boolean"},
					"min_scale":       map[string]any{"type": "integer"},
					"max_scale":       map[string]any{"type": "integer"},
				},
			},
		},
		{
			"name":        "list_apps",
			"description": "列出工作空间内已有应用、公网地址、当前状态与运行副本数",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"workspace": map[string]any{"type": "string"},
				},
			},
		},
		{
			"name":        "delete_app",
			"description": "销毁指定应用（可指定是否保留内置 KV 与 PG Schema 数据）",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"app"},
				"properties": map[string]any{
					"workspace": map[string]any{"type": "string"},
					"app":       map[string]any{"type": "string"},
					"keep_data": map[string]any{"type": "boolean"},
				},
			},
		},
		{
			"name":        "deploy_code",
			"description": "上传热加载源码文件与可选依赖清单，生成新版本并秒级上线。直接兼容主流云函数标准写法（Node：Cloudflare Workers {fetch} / Vercel (req,res) / AWS Lambda handler / 腾讯云 SCF main_handler；Python：FastAPI / Flask app / AWS Lambda handler / 腾讯云 SCF main_handler / GCF main），无需私有框架封装。",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"app", "files"},
				"properties": map[string]any{
					"workspace":    map[string]any{"type": "string"},
					"app":          map[string]any{"type": "string"},
					"files":        map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
					"dependencies": map[string]any{"type": "string"},
					"entry":        map[string]any{"type": "string"},
					"note":         map[string]any{"type": "string"},
				},
			},
		},
		{
			"name":        "deploy_image",
			"description": "提交自定义 OCI 容器镜像发布",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"app", "image"},
				"properties": map[string]any{
					"workspace": map[string]any{"type": "string"},
					"app":       map[string]any{"type": "string"},
					"image":     map[string]any{"type": "string"},
					"port":      map[string]any{"type": "integer"},
					"command":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"note":      map[string]any{"type": "string"},
				},
			},
		},
		{
			"name":        "rollback_app",
			"description": "一键回滚应用到指定或上一个稳定版本",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"app"},
				"properties": map[string]any{
					"workspace":  map[string]any{"type": "string"},
					"app":        map[string]any{"type": "string"},
					"release_id": map[string]any{"type": "integer"},
				},
			},
		},
		{
			"name":        "set_env",
			"description": "批量新增、更新或删除应用加密环境变量（值为 null 表示删除，不回显密文）",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"app", "vars"},
				"properties": map[string]any{
					"workspace": map[string]any{"type": "string"},
					"app":       map[string]any{"type": "string"},
					"vars":      map[string]any{"type": "object"},
				},
			},
		},
		{
			"name":        "query_kv",
			"description": "查看、写入或删除应用内置 KV 数据（自动适配 Redis/PG 后端，方便 AI 联调验证持久化结果）",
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
			"description": "在应用专属 PostgreSQL 独立 Schema 内执行参数化 SQL（建表、迁移、查询或单事务批处理），走共享连接池与租户角色强隔离",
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
			"name":        "manage_domain",
			"description": "管理应用绑定的自定义独立域名（支持 list / add / delete）",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"app", "action"},
				"properties": map[string]any{
					"workspace": map[string]any{"type": "string"},
					"app":       map[string]any{"type": "string"},
					"action":    map[string]any{"type": "string", "enum": []string{"list", "add", "delete"}},
					"domain":    map[string]any{"type": "string", "description": "action=add 时必填，如 api.example.com"},
					"note":      map[string]any{"type": "string"},
					"domain_id": map[string]any{"type": "integer", "description": "action=delete 时必填"},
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
			"name":        "manage_files",
			"description": "管理应用级云存储文件（列举、上传文本或 base64 二进制、签发短期直链、删除）",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"app", "action"},
				"properties": map[string]any{
					"workspace":      map[string]any{"type": "string"},
					"app":            map[string]any{"type": "string"},
					"action":         map[string]any{"type": "string", "enum": []string{"list", "upload", "sign", "delete"}},
					"file_path":      map[string]any{"type": "string", "description": "应用内相对文件路径（如 images/a.png）"},
					"prefix":         map[string]any{"type": "string"},
					"content_text":   map[string]any{"type": "string"},
					"content_base64": map[string]any{"type": "string"},
					"content_type":   map[string]any{"type": "string"},
					"is_public":      map[string]any{"type": "boolean"},
					"ttl_seconds":    map[string]any{"type": "integer"},
				},
			},
		},
		{
			"name":        "deploy_static",
			"description": "部署前端静态网页站点（任意 code/image 应用均可直接零容器托管前端；发布后端版本后自动形成同域混合模式，/api/* 透传云函数，非 /api/* 优先直出静态文件并支持 SPA 回退）",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"app", "files"},
				"properties": map[string]any{
					"workspace":    map[string]any{"type": "string"},
					"app":          map[string]any{"type": "string"},
					"files":        map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": "相对路径到文本或 base64: 前缀二进制映射"},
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

	case "create_app":
		var args struct {
			Workspace      string `json:"workspace"`
			Name           string `json:"name"`
			Mode           string `json:"mode"`
			Pool           string `json:"pool"`
			Runtime        string `json:"runtime"`
			AuthMode       string `json:"auth_mode"`
			EnablePostgres bool   `json:"enable_postgres"`
			MinScale       *int   `json:"min_scale"`
			MaxScale       *int   `json:"max_scale"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, gerror.Wrap(err, "解析 create_app 参数失败")
		}
		ws, err := s.resolveWorkspaceSlug(ctx, args.Workspace)
		if err != nil {
			return nil, err
		}
		var sc *appv1.ScaleConfig
		if args.MinScale != nil || args.MaxScale != nil {
			sc = &appv1.ScaleConfig{}
			if args.MinScale != nil {
				sc.MinScale = *args.MinScale
			}
			if args.MaxScale != nil {
				sc.MaxScale = *args.MaxScale
			}
		}
		return s.appSvc.Create(ctx, &appv1.CreateReq{
			Ws:             ws,
			Slug:           args.Name,
			PoolSlug:       args.Pool,
			Mode:           args.Mode,
			Runtime:        args.Runtime,
			AuthMode:       args.AuthMode,
			EnablePostgres: args.EnablePostgres,
			ScaleConfig:    sc,
		})

	case "list_apps":
		var args struct {
			Workspace string `json:"workspace"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		ws, err := s.resolveWorkspaceSlug(ctx, args.Workspace)
		if err != nil {
			return nil, err
		}
		return s.appSvc.List(ctx, &appv1.ListReq{Ws: ws})

	case "delete_app":
		var args struct {
			Workspace string `json:"workspace"`
			App       string `json:"app"`
			KeepData  bool   `json:"keep_data"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, gerror.Wrap(err, "解析 delete_app 参数失败")
		}
		ws, err := s.resolveWorkspaceSlug(ctx, args.Workspace)
		if err != nil {
			return nil, err
		}
		return s.appSvc.Delete(ctx, &appv1.DeleteReq{Ws: ws, App: args.App, KeepData: args.KeepData})

	case "deploy_code":
		var args struct {
			Workspace    string            `json:"workspace"`
			App          string            `json:"app"`
			Files        map[string]string `json:"files"`
			Dependencies string            `json:"dependencies"`
			Entry        string            `json:"entry"`
			Note         string            `json:"note"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, gerror.Wrap(err, "解析 deploy_code 参数失败")
		}
		ws, err := s.resolveWorkspaceSlug(ctx, args.Workspace)
		if err != nil {
			return nil, err
		}
		return s.appSvc.DeployCode(ctx, &appv1.DeployCodeReq{
			Ws:           ws,
			App:          args.App,
			Files:        args.Files,
			Dependencies: args.Dependencies,
			Entry:        args.Entry,
			Note:         args.Note,
		})

	case "deploy_image":
		var args struct {
			Workspace string   `json:"workspace"`
			App       string   `json:"app"`
			Image     string   `json:"image"`
			Port      int      `json:"port"`
			Command   []string `json:"command"`
			Note      string   `json:"note"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, gerror.Wrap(err, "解析 deploy_image 参数失败")
		}
		ws, err := s.resolveWorkspaceSlug(ctx, args.Workspace)
		if err != nil {
			return nil, err
		}
		return s.appSvc.DeployImage(ctx, &appv1.DeployImageReq{
			Ws:      ws,
			App:     args.App,
			Image:   args.Image,
			Port:    args.Port,
			Command: args.Command,
			Note:    args.Note,
		})

	case "rollback_app":
		var args struct {
			Workspace string `json:"workspace"`
			App       string `json:"app"`
			ReleaseId int64  `json:"release_id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, gerror.Wrap(err, "解析 rollback_app 参数失败")
		}
		ws, err := s.resolveWorkspaceSlug(ctx, args.Workspace)
		if err != nil {
			return nil, err
		}
		return s.appSvc.Rollback(ctx, &appv1.RollbackReq{Ws: ws, App: args.App, ReleaseId: args.ReleaseId})

	case "set_env":
		var args struct {
			Workspace string             `json:"workspace"`
			App       string             `json:"app"`
			Vars      map[string]*string `json:"vars"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, gerror.Wrap(err, "解析 set_env 参数失败")
		}
		ws, err := s.resolveWorkspaceSlug(ctx, args.Workspace)
		if err != nil {
			return nil, err
		}
		return s.appSvc.SetEnv(ctx, &appv1.SetEnvReq{Ws: ws, App: args.App, Vars: args.Vars})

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
		ws, err := s.resolveWorkspaceSlug(ctx, args.Workspace)
		if err != nil {
			return nil, err
		}
		return s.appSvc.Logs(ctx, &appv1.LogsReq{Ws: ws, App: args.App, Lines: args.Lines, Type: args.Type})

	case "manage_domain":
		return s.handleManageDomain(ctx, rawArgs)

	case "manage_cron":
		return s.handleManageCron(ctx, rawArgs)

	case "manage_files":
		return s.handleManageFiles(ctx, rawArgs)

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
	ws, err := s.resolveWorkspaceSlug(ctx, args.Workspace)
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
	wsSlug, err := s.resolveWorkspaceSlug(ctx, args.Workspace)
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

func (s *Server) handleManageDomain(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Workspace string `json:"workspace"`
		App       string `json:"app"`
		Action    string `json:"action"`
		Domain    string `json:"domain"`
		Note      string `json:"note"`
		DomainId  int64  `json:"domain_id"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, gerror.Wrap(err, "解析 manage_domain 参数失败")
	}
	ws, err := s.resolveWorkspaceSlug(ctx, args.Workspace)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(args.Action)) {
	case "list":
		return s.appSvc.ListDomains(ctx, &appv1.ListDomainsReq{Ws: ws, App: args.App})
	case "add":
		return s.appSvc.CreateDomain(ctx, &appv1.CreateDomainReq{Ws: ws, App: args.App, Domain: args.Domain, Note: args.Note})
	case "delete":
		return s.appSvc.DeleteDomain(ctx, &appv1.DeleteDomainReq{Ws: ws, App: args.App, DomainId: args.DomainId})
	default:
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "manage_domain 仅支持 list / add / delete")
	}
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
	ws, err := s.resolveWorkspaceSlug(ctx, args.Workspace)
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
