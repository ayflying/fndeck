package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
	datav1 "github.com/ayflying/fndeck/server/api/data/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/appdata"
)

const (
	// WebKVListMaxLimit 网页管理台 KV 列表单次预览硬上限（超过强制压回 50 条，防止扫描与渲染卡死）。
	WebKVListMaxLimit = 50
	// WebKVPreviewValueMaxBytes 网页列表单条 KV 值预览上限（2KB），超长值在列表阶段截断，点击编辑时再按需单键拉取。
	WebKVPreviewValueMaxBytes = 2048
	// WebKVListTotalPreviewMaxBytes 网页单次 KV 列表响应中所有值预览的累计字节预算（256KB）。
	WebKVListTotalPreviewMaxBytes = 256 * 1024
	// webKVPreviewSnippetRunes 大值截断后在列表中展示的字符前缀长度。
	webKVPreviewSnippetRunes = 240
)

// ClampWebKVLimit 统一约束网页端 KV 列表查询条数：未传、<=0 或超过 50 均强制收口到 50。
func ClampWebKVLimit(limit int) int {
	if limit <= 0 || limit > WebKVListMaxLimit {
		return WebKVListMaxLimit
	}
	return limit
}

// TrimKVPreviewItems 对 KV 列表执行条目上限截断（limit+1 探测法）与大值内存保护，
// 返回可安全下发给管理台前端的预览切片、是否还有更多键以及被截断过值的键名集合。
func TrimKVPreviewItems(items []datav1.KVItem, limit int) (out []datav1.KVItem, truncated bool, truncatedKeys []string) {
	limit = ClampWebKVLimit(limit)
	if len(items) > limit {
		truncated = true
		items = items[:limit]
	}
	out = make([]datav1.KVItem, 0, len(items))
	totalBytes := 0
	for _, item := range items {
		valLen := len(item.Value)
		if valLen > WebKVPreviewValueMaxBytes || totalBytes+valLen > WebKVListTotalPreviewMaxBytes {
			preview := buildKVPreviewPlaceholder(item.Value, valLen)
			item.Value = preview
			truncatedKeys = append(truncatedKeys, item.Key)
			totalBytes += len(preview)
		} else {
			totalBytes += valLen
		}
		out = append(out, item)
	}
	return out, truncated, truncatedKeys
}

func buildKVPreviewPlaceholder(raw json.RawMessage, origBytes int) json.RawMessage {
	snippet := strings.TrimSpace(string(raw))
	runes := []rune(snippet)
	if len(runes) > webKVPreviewSnippetRunes {
		snippet = string(runes[:webKVPreviewSnippetRunes])
	}
	kb := float64(origBytes) / 1024.0
	msg := fmt.Sprintf("%s…（共 %.1f KB，列表预览已截断，请点击编辑查看完整值）", snippet, kb)
	encoded, err := json.Marshal(msg)
	if err != nil {
		return json.RawMessage(`"（值过大已截断预览，请点击编辑查看完整内容）"`)
	}
	return encoded
}

// AppKVList 管理台按前缀查看指定应用的内置 KV 键值列表（走 Workspace RBAC 鉴权；强制限制 50 条与大值截断）。
func (s *Service) AppKVList(ctx context.Context, req *v1.AppKVListReq) (*v1.AppKVListRes, error) {
	_, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeKVRead)
	if err != nil {
		return nil, err
	}
	limit := ClampWebKVLimit(req.Limit)
	dataSvc := appdata.New()
	// 多拉取 1 条用于精确判断当前前缀下是否还有更多未展示的键
	items, err := dataSvc.KVListByApp(ctx, appRec.Id, req.Prefix, limit+1)
	if err != nil {
		return nil, err
	}
	trimmed, truncated, truncatedKeys := TrimKVPreviewItems(items, limit)
	return &v1.AppKVListRes{
		Backend:       dataSvc.KVBackend(),
		Limit:         limit,
		Truncated:     truncated,
		TruncatedKeys: truncatedKeys,
		Items:         trimmed,
	}, nil
}

// AppKVGet 管理台按需读取单个 KV 键的完整 JSON 值（供大值编辑时加载，避免覆盖截断预览）。
func (s *Service) AppKVGet(ctx context.Context, req *v1.AppKVGetReq) (*v1.AppKVGetRes, error) {
	_, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeKVRead)
	if err != nil {
		return nil, err
	}
	item, err := appdata.New().KVGetByApp(ctx, appRec.Id, req.Key)
	if err != nil {
		return nil, err
	}
	if item == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "KV 键不存在或已过期")
	}
	return &v1.AppKVGetRes{Item: *item}, nil
}

// AppKVPut 管理台写入或覆盖指定应用的内置 KV 键。
func (s *Service) AppKVPut(ctx context.Context, req *v1.AppKVPutReq) (*v1.AppKVPutRes, error) {
	_, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeKVWrite)
	if err != nil {
		return nil, err
	}
	item, err := appdata.New().KVPutByApp(ctx, appRec.Id, req.Key, req.Value, req.TTLSeconds)
	if err != nil {
		return nil, err
	}
	return &v1.AppKVPutRes{Item: *item}, nil
}

// AppKVDelete 管理台删除指定应用的内置 KV 键。
func (s *Service) AppKVDelete(ctx context.Context, req *v1.AppKVDeleteReq) (*v1.AppKVDeleteRes, error) {
	_, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeKVWrite)
	if err != nil {
		return nil, err
	}
	if err = appdata.New().KVDeleteByApp(ctx, appRec.Id, req.Key); err != nil {
		return nil, err
	}
	return &v1.AppKVDeleteRes{Deleted: true}, nil
}

// AppSQLQuery 管理台在应用独立 PG Schema 中执行参数化 SQL 预览（强制限制最多返回 LIMIT 50 行）。
func (s *Service) AppSQLQuery(ctx context.Context, req *v1.AppSQLQueryReq) (*v1.AppSQLQueryRes, error) {
	_, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeSQLWrite)
	if err != nil {
		return nil, err
	}
	return appdata.New().SQLQueryPreviewByApp(ctx, appRec, req.Sql, req.Params, appdata.WebSQLPreviewMaxRows)
}
