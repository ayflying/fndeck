package agentdata

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/data/v1"
	"github.com/ayflying/fndeck/server/internal/service/appdata"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/errfmt"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const maxRequestBodyBytes = 4 * 1024 * 1024

// ServeHTTP 实现 Agent 本地数据面 HTTP 路由：
//   - /health：返回本地数据代理健康状态与快照版本；
//   - /data/v1/sql、/data/v1/sql/batch：若本 Agent 持有该应用 PG 连接快照则就近直连执行，否则透明透传回 Hub；
//   - /data/v1/kv、/data/v1/kv/{key}[/incr]：若本 Agent 持有该应用 Redis 连接快照则就近直连执行，否则透明透传回 Hub；
//   - /data/v1/files*、/data/v1/collections*、/data/v1/endpoints 等其余接口：直接透明透传至 Hub。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if path == "/health" {
		s.mu.RLock()
		ver := s.snapVersion
		appCnt := len(s.appsByToken)
		httpPort := s.port
		pgPort := s.pgPort
		redisPort := s.redisPort
		s.mu.RUnlock()
		_ = writeAPIJSON(w, http.StatusOK, apiEnvelope{
			Code: 0,
			Data: map[string]any{
				"status":           "ok",
				"snapshot_version": ver,
				"apps":             appCnt,
				"http_port":        httpPort,
				"pg_port":          pgPort,
				"redis_port":       redisPort,
			},
		})
		return
	}

	if !strings.HasPrefix(path, "/data/v1/") {
		writeAPIError(w, http.StatusNotFound, gcode.CodeNotFound.Code(), "请求的接口不存在")
		return
	}

	sub := strings.TrimPrefix(path, "/data/v1")
	isSQL := sub == "/sql" || sub == "/sql/batch"
	isKV := sub == "/kv" || strings.HasPrefix(sub, "/kv/")

	// 非 SQL/KV 路由（如 /files、/collections、/endpoints）直接透明透传给 Hub
	if !isSQL && !isKV {
		s.proxyToHub(w, r)
		return
	}

	// 先查本 Agent 快照是否托管该应用；若未命中则透明回退 Hub（兼容快照尚未到达、外部自建库或新创建应用首包）
	entry, ok := s.lookupAppByAuthHeader(r.Header.Get("Authorization"))
	if !ok {
		if strings.TrimSpace(r.Header.Get("Authorization")) == "" {
			writeAPIError(w, http.StatusUnauthorized, gcode.CodeNotAuthorized.Code(), "缺少有效的应用数据令牌 FNDECK_DATA_TOKEN")
			return
		}
		s.proxyToHub(w, r)
		return
	}

	// 迁移冻结窗口拦截（503）
	if entry.DataFrozen {
		writeAPIError(w, http.StatusServiceUnavailable, http.StatusServiceUnavailable, migrationguard.MsgDataFrozen)
		return
	}
	// 欠费 / 冻结 / 额度耗尽拦截（402 / 429）
	if entry.BlockedStatus > 0 {
		msg := strings.TrimSpace(entry.BlockedMessage)
		if msg == "" {
			msg = "账户欠费或已达到数据库配额上限，请检查计费状态"
		}
		writeAPIError(w, entry.BlockedStatus, entry.BlockedStatus, msg)
		return
	}

	if isSQL {
		if !entry.EnablePostgres || strings.TrimSpace(entry.PgWriteDSN) == "" {
			s.proxyToHub(w, r)
			return
		}
		s.handleSQL(w, r, entry, sub)
		return
	}

	if strings.TrimSpace(entry.RedisDSN) == "" {
		s.proxyToHub(w, r)
		return
	}
	s.handleKV(w, r, entry, sub)
}

func (s *Server) handleSQL(w http.ResponseWriter, r *http.Request, entry *tunnel.DataProxyAppEntry, sub string) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, gcode.CodeInvalidOperation.Code(), "仅支持 POST 方法")
		return
	}
	rawBody, err := readBoundedBody(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, gcode.CodeValidationFailed.Code(), "读取请求体失败: "+err.Error())
		return
	}

	primaryDB, err := s.pools.getPG(entry.PgWriteDSN)
	if err != nil || primaryDB == nil {
		writeAPIError(w, http.StatusInternalServerError, gcode.CodeInternalError.Code(), "初始化本地 PG 连接池失败")
		return
	}
	var replicaDB = primaryDB
	if strings.TrimSpace(entry.PgReadDSN) != "" {
		if rep, rErr := s.pools.getPG(entry.PgReadDSN); rErr == nil && rep != nil {
			replicaDB = rep
		}
	}
	if replicaDB == primaryDB {
		replicaDB = nil
	}

	if sub == "/sql/batch" {
		var req v1.SQLBatchReq
		if err = json.Unmarshal(rawBody, &req); err != nil {
			writeAPIError(w, http.StatusBadRequest, gcode.CodeValidationFailed.Code(), "解析 JSON 请求体失败")
			return
		}
		results, execErr := appdata.ExecDirectSQL(r.Context(), primaryDB, nil, entry.AppID, req.Statements, 0)
		if execErr != nil {
			writeBizError(w, execErr)
			return
		}
		_ = writeAPIJSON(w, http.StatusOK, apiEnvelope{
			Code: 0,
			Data: &v1.SQLBatchRes{Results: results},
		})
		s.recordUsage(entry.AppID, 0, billing.CalcWriteUnits(int64(len(rawBody))))
		return
	}

	var req v1.SQLQueryReq
	if err = json.Unmarshal(rawBody, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, gcode.CodeValidationFailed.Code(), "解析 JSON 请求体失败")
		return
	}
	results, execErr := appdata.ExecDirectSQL(r.Context(), primaryDB, replicaDB, entry.AppID, []v1.SQLBatchStatement{{
		Sql:    req.Sql,
		Params: req.Params,
	}}, 0)
	if execErr != nil {
		writeBizError(w, execErr)
		return
	}
	respBytes := writeAPIJSON(w, http.StatusOK, apiEnvelope{
		Code: 0,
		Data: &results[0],
	})
	if isReadSQL(req.Sql) {
		s.recordUsage(entry.AppID, billing.CalcReadUnits(int64(respBytes)), 0)
	} else {
		s.recordUsage(entry.AppID, 0, billing.CalcWriteUnits(int64(len(rawBody))))
	}
}

func (s *Server) handleKV(w http.ResponseWriter, r *http.Request, entry *tunnel.DataProxyAppEntry, sub string) {
	rc, err := s.pools.getRedis(entry.RedisDSN, entry.RedisMaster)
	if err != nil || rc == nil {
		writeAPIError(w, http.StatusInternalServerError, gcode.CodeInternalError.Code(), "初始化本地 Redis 连接池失败")
		return
	}
	store := appdata.NewDirectRedisKVStore(rc)

	// GET /data/v1/kv -> 按前缀列举
	if sub == "/kv" {
		if r.Method != http.MethodGet {
			writeAPIError(w, http.StatusMethodNotAllowed, gcode.CodeInvalidOperation.Code(), "仅支持 GET 方法")
			return
		}
		prefix := r.URL.Query().Get("prefix")
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 50
		}
		if limit > 500 {
			limit = 500
		}
		items, lErr := store.List(r.Context(), entry.AppID, prefix, limit)
		if lErr != nil {
			writeBizError(w, lErr)
			return
		}
		respBytes := writeAPIJSON(w, http.StatusOK, apiEnvelope{
			Code: 0,
			Data: &v1.KVListRes{Items: items},
		})
		s.recordUsage(entry.AppID, billing.CalcReadUnits(int64(respBytes)), 0)
		return
	}

	rest := strings.TrimPrefix(sub, "/kv/")
	if rest == "" {
		writeAPIError(w, http.StatusBadRequest, gcode.CodeValidationFailed.Code(), "KV 键名不能为空")
		return
	}

	// POST /data/v1/kv/{key}/incr -> 原子增减
	if r.Method == http.MethodPost && strings.HasSuffix(rest, "/incr") {
		rawKey := strings.TrimSuffix(rest, "/incr")
		key, kErr := decodeKVKey(rawKey)
		if kErr != nil {
			writeAPIError(w, http.StatusBadRequest, gcode.CodeValidationFailed.Code(), kErr.Error())
			return
		}
		rawBody, bErr := readBoundedBody(r)
		if bErr != nil {
			writeAPIError(w, http.StatusBadRequest, gcode.CodeValidationFailed.Code(), "读取请求体失败")
			return
		}
		var req v1.KVIncrReq
		if len(bytes.TrimSpace(rawBody)) > 0 {
			if err = json.Unmarshal(rawBody, &req); err != nil {
				writeAPIError(w, http.StatusBadRequest, gcode.CodeValidationFailed.Code(), "解析 JSON 请求体失败")
				return
			}
		}
		item, val, iErr := store.Incr(r.Context(), entry.AppID, key, appdata.KVIncrOptions{
			Delta:      req.Delta,
			TTLSeconds: req.TTLSeconds,
		})
		if iErr != nil {
			writeBizError(w, iErr)
			return
		}
		_ = writeAPIJSON(w, http.StatusOK, apiEnvelope{
			Code: 0,
			Data: &v1.KVIncrRes{Item: *item, Value: val},
		})
		s.recordUsage(entry.AppID, 0, billing.CalcWriteUnits(int64(len(rawBody))))
		return
	}

	key, kErr := decodeKVKey(rest)
	if kErr != nil {
		writeAPIError(w, http.StatusBadRequest, gcode.CodeValidationFailed.Code(), kErr.Error())
		return
	}

	switch r.Method {
	case http.MethodGet:
		item, gErr := store.Get(r.Context(), entry.AppID, key)
		if gErr != nil {
			writeBizError(w, gErr)
			return
		}
		respBytes := writeAPIJSON(w, http.StatusOK, apiEnvelope{
			Code: 0,
			Data: &v1.KVGetRes{Item: *item},
		})
		s.recordUsage(entry.AppID, billing.CalcReadUnits(int64(respBytes)), 0)

	case http.MethodPut:
		rawBody, bErr := readBoundedBody(r)
		if bErr != nil {
			writeAPIError(w, http.StatusBadRequest, gcode.CodeValidationFailed.Code(), "读取请求体失败")
			return
		}
		var req v1.KVPutReq
		if err = json.Unmarshal(rawBody, &req); err != nil {
			writeAPIError(w, http.StatusBadRequest, gcode.CodeValidationFailed.Code(), "解析 JSON 请求体失败")
			return
		}
		if len(bytes.TrimSpace(req.Value)) == 0 {
			writeAPIError(w, http.StatusBadRequest, gcode.CodeValidationFailed.Code(), "value 不能为空")
			return
		}
		item, pErr := store.PutWithOpts(r.Context(), entry.AppID, key, req.Value, appdata.KVPutOptions{
			TTLSeconds:      req.TTLSeconds,
			Nx:              req.Nx,
			ExpectedVersion: req.ExpectedVersion,
		})
		if pErr != nil {
			writeBizError(w, pErr)
			return
		}
		_ = writeAPIJSON(w, http.StatusOK, apiEnvelope{
			Code: 0,
			Data: &v1.KVPutRes{Item: *item},
		})
		s.recordUsage(entry.AppID, 0, billing.CalcWriteUnits(int64(len(rawBody))))

	case http.MethodPatch:
		rawBody, bErr := readBoundedBody(r)
		if bErr != nil {
			writeAPIError(w, http.StatusBadRequest, gcode.CodeValidationFailed.Code(), "读取请求体失败")
			return
		}
		var req v1.KVPatchReq
		if err = json.Unmarshal(rawBody, &req); err != nil {
			writeAPIError(w, http.StatusBadRequest, gcode.CodeValidationFailed.Code(), "解析 JSON 请求体失败")
			return
		}
		item, pErr := store.Patch(r.Context(), entry.AppID, key, appdata.KVPatchOptions{
			Fields:          req.Fields,
			RemoveFields:    req.RemoveFields,
			TTLSeconds:      req.TTLSeconds,
			ExpectedVersion: req.ExpectedVersion,
		})
		if pErr != nil {
			writeBizError(w, pErr)
			return
		}
		_ = writeAPIJSON(w, http.StatusOK, apiEnvelope{
			Code: 0,
			Data: &v1.KVPatchRes{Item: *item},
		})
		s.recordUsage(entry.AppID, 0, billing.CalcWriteUnits(int64(len(rawBody))))

	case http.MethodDelete:
		expVer, _ := strconv.ParseInt(r.URL.Query().Get("expected_version"), 10, 64)
		deleted, dErr := store.DeleteWithOpts(r.Context(), entry.AppID, key, appdata.KVDeleteOptions{
			ExpectedVersion: expVer,
		})
		if dErr != nil {
			writeBizError(w, dErr)
			return
		}
		_ = writeAPIJSON(w, http.StatusOK, apiEnvelope{
			Code: 0,
			Data: &v1.KVDeleteRes{Deleted: deleted},
		})
		s.recordUsage(entry.AppID, 0, billing.CalcWriteUnits(int64(len(key))))

	default:
		writeAPIError(w, http.StatusMethodNotAllowed, gcode.CodeInvalidOperation.Code(), "不支持的请求方法")
	}
}

func decodeKVKey(raw string) (string, error) {
	decoded, err := url.PathUnescape(raw)
	if err != nil {
		return "", gerror.New("KV 键名编码非法")
	}
	decoded = strings.TrimSpace(decoded)
	if decoded == "" || len(decoded) > 255 {
		return "", gerror.New("KV 键名长度需在 1~255 之间")
	}
	return decoded, nil
}

func readBoundedBody(r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	defer r.Body.Close()
	return io.ReadAll(io.LimitReader(r.Body, maxRequestBodyBytes+1))
}

func writeBizError(w http.ResponseWriter, err error) {
	code := gerror.Code(err)
	if code == gcode.CodeNil {
		code = gcode.CodeInternalError
	}
	httpStatus := http.StatusOK
	if code.Code() == http.StatusConflict {
		httpStatus = http.StatusConflict
	}
	_ = writeAPIJSON(w, httpStatus, apiEnvelope{
		Code:    code.Code(),
		Message: errfmt.Friendly(err),
	})
}

func isReadSQL(rawSQL string) bool {
	s := strings.TrimSpace(rawSQL)
	for strings.HasPrefix(s, "--") || strings.HasPrefix(s, "/*") {
		if strings.HasPrefix(s, "--") {
			if idx := strings.IndexByte(s, '\n'); idx >= 0 {
				s = strings.TrimSpace(s[idx+1:])
				continue
			}
			break
		}
		if idx := strings.Index(s, "*/"); idx >= 0 {
			s = strings.TrimSpace(s[idx+2:])
			continue
		}
		break
	}
	up := strings.ToUpper(s)
	return strings.HasPrefix(up, "SELECT") || strings.HasPrefix(up, "WITH") || strings.HasPrefix(up, "SHOW") || strings.HasPrefix(up, "EXPLAIN")
}
